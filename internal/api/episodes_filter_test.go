package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The log's route takes a window, an actor, a text and the waiting flag, on
// /api/admin and /api/v1 alike, and answers the total over every match:
// the console's bar is the server's. The mark's concept is on the row; a
// restricted token's foreign bundle is not found through the parameters,
// and a write alone reads nothing.
func TestEpisodesLogFilterOnBothDoors(t *testing.T) {
	const pathFromFive = "notes/from-five"
	f := newV1Fix(t)
	tok, err := f.svc.Authenticate(t.Context(), f.writer)
	require.NoError(t, err)
	five, err := f.svc.Remember(t.Context(), tok, slugOps, "the second note, about the Deploy")
	require.NoError(t, err)
	six, err := f.svc.Remember(t.Context(), tok, slugOps, "the third note")
	require.NoError(t, err)
	_, err = f.svc.Remember(t.Context(), tok, "else", "a deploy in another bundle")
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), tok, slugOps, pathFromFive, "---\ntype: Note\n---\nfrom the second\n", service.DerivedFrom([]int64{five}))
	require.NoError(t, err)
	_, err = f.svc.Consolidate(t.Context(), tok, slugOps, []int64{five}, service.OutcomeApplied, []string{pathFromFive}, "")
	require.NoError(t, err)

	since := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	past := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	every := []int64{six, five, f.episode}
	cases := []struct {
		name, query string
		want        []int64
		total       int
	}{
		{"no parameter: what it answered", "", every, 3},
		{"a window", "?since=" + since, every, 3},
		{"a window nothing happened in", "?since=" + future, []int64{}, 0},
		{"a window that is no time is no window", "?since=yesterday", every, 3},
		{"an actor", "?actor=" + tok.Name, every, 3},
		{"an actor unknown", "?actor=nobody", []int64{}, 0},
		{"a text", "?q=DEPLOY", []int64{five}, 1},
		{"the waiting alone", "?waiting=true", []int64{six, f.episode}, 2},
		{"all together", "?since=" + since + "&actor=" + tok.Name + "&q=note&waiting=true", []int64{six, f.episode}, 2},
		{"the page cut, the total not", "?limit=1", []int64{six}, 3},
		{"an end in the future: the log's page", "?until=" + future, every, 3},
		{"an end before every note", "?until=" + past, []int64{}, 0},
		{"an end that is no time is no bound", "?until=yesterday", every, 3},
		{"both bounds around every note", "?since=" + past + "&until=" + future, every, 3},
		{"an end with the waiting alone", "?until=" + future + "&waiting=true", []int64{six, f.episode}, 2},
		{"a start after the end matches nothing", "?since=" + since + "&until=" + past, []int64{}, 0},
	}
	doors := map[string]string{"/api/admin": f.admin, "/api/v1": f.full}
	for door, bearer := range doors {
		for _, tc := range cases {
			t.Run(door+" "+tc.name, func(t *testing.T) {
				r := call(t, f.h, methodGET, door+"/bundles/"+slugOps+"/episodes"+tc.query, bearer, "")
				require.Equal(t, http.StatusOK, r.status, r.raw)
				body := r.obj()
				assert.EqualValues(t, tc.total, body["total"], "every match, not the page")
				episodes, _ := body["episodes"].([]any)
				ids := make([]int64, 0, len(episodes))
				for _, e := range episodes {
					ids = append(ids, int64(e.(map[string]any)["id"].(float64)))
				}
				assert.Equal(t, tc.want, ids, "newest first")
			})
		}
	}

	// The page behind an `until` is the page without one: the same keys on
	// the answer and on every row, the same total, the same queue.
	plain := call(t, f.h, methodGET, "/api/admin/bundles/"+slugOps+"/episodes", f.admin, "")
	bounded := call(t, f.h, methodGET, "/api/admin/bundles/"+slugOps+"/episodes?until="+future, f.admin, "")
	require.Equal(t, http.StatusOK, bounded.status, bounded.raw)
	assert.Equal(t, plain.obj(), bounded.obj())

	// The concept the mark says the note became is on the row — behind a
	// text too — beside the concepts that cite it.
	for door, bearer := range doors {
		r := call(t, f.h, methodGET, door+"/bundles/"+slugOps+"/episodes?q=deploy", bearer, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		episodes, _ := r.obj()["episodes"].([]any)
		require.Len(t, episodes, 1)
		first, _ := episodes[0].(map[string]any)
		assert.Equal(t, []any{pathFromFive}, first["paths"])
		assert.Equal(t, []any{pathFromFive}, first["cited_by"])
		assert.Equal(t, "applied", first["outcome"])
		assert.NotContains(t, first, "task")
	}

	// The restriction holds through the parameters: a foreign bundle is not
	// found, on either API; a token that writes alone reads nothing.
	restricted, _, err := f.svc.CreateToken(t.Context(), "test", "restricted-admin", []string{store.ScopeAdmin, store.ScopeRead}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, "/api/admin/bundles/else/episodes?waiting=true&actor=x&q=deploy", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, "/api/v1/bundles/else/episodes?waiting=true&actor=x&q=deploy", f.other, "").status)
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodGET, "/api/v1/bundles/"+slugOps+"/episodes?waiting=true", f.writer, "").status)
}

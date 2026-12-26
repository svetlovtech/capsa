package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// v1HitKeys is the stored answer's: the keys of a hit of /api/v1's search for a concept with no heading — the
// route's answer changes by nothing, and `reads` is the admin route's alone.
var v1HitKeys = []string{"bundle", "description", "links", "path", "score", "snippet", "stale", "status", "tags",
	"text", "title", "trust_tier", "type", "updated", "version"}

// The admin search's hit carries `reads` after a search that showed it — the concept's counters as its route
// answers them — and the key is absent where no row stands. /api/v1's answer and the agent's copy hold none:
// a hit of either is the stored answer's keys, and `reads` is never among them.
func TestAdminSearchHitCarriesItsReadsAndV1AndTheAgentCarryNone(t *testing.T) {
	svc, _, _ := adminAPI(t)
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "hit-reads", []string{store.ScopeAdmin, store.ScopeRead}, nil)
	require.NoError(t, err)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":"ops"}`, slugOps)).status)
	for _, p := range []string{"a", "b"} {
		require.Equal(t, http.StatusCreated, call(t, h, "PUT", "/api/admin/bundles/ops/concepts/notes/"+p, admin,
			fmt.Sprintf(`{"content":"---\ntype: Note\n---\nLighthouse %s.\n"}`, p)).status)
	}
	const query = "/search?q=lighthouse&bundle=ops&mode=word"

	// The agent's door first: /api/v1's answer is the stored one, hit by hit.
	v1 := call(t, h, methodGET, "/api/v1"+query, admin, "")
	require.Equal(t, http.StatusOK, v1.status, v1.raw)
	var plain struct {
		Hits []json.RawMessage `json:"hits"`
	}
	require.NoError(t, json.Unmarshal([]byte(v1.raw), &plain))
	require.Len(t, plain.Hits, 2)
	v1Keys := func(raw string) []string {
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &m), "an object: %s", raw)
		return keysOf(m)
	}
	for _, hit := range plain.Hits {
		assert.Equal(t, v1HitKeys, v1Keys(string(hit)), "a hit of /api/v1 is the stored answer's: %s", hit)
	}

	// The console's door: the search showed both a second time, and each hit carries its counters — two shows
	// by the words, the place's weight, no opening.
	r := call(t, h, methodGET, "/api/admin"+query, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var view struct {
		Hits        []map[string]json.RawMessage `json:"hits"`
		AgentAnswer string                       `json:"agent_answer"`
	}
	require.NoError(t, json.Unmarshal([]byte(r.raw), &view))
	require.Len(t, view.Hits, 2)
	for _, hit := range view.Hits {
		var reads map[string]any
		raw, ok := hit["reads"]
		require.True(t, ok, "the hit carries reads: %v", hit)
		require.NoError(t, json.Unmarshal(raw, &reads))
		// The three the page shows, and no more: the stamps and the rank weight stay on the concept's route.
		assert.Equal(t, []string{"opened", "shown", "use"}, keysOf(reads), "the counters the page shows, no more")
		assert.Equal(t, float64(2), reads["shown"], "two shows by the words: the agent's door's and this one's")
		assert.Equal(t, float64(0), reads["opened"], "a search opens nothing")
		assert.Positive(t, reads["use"], "the places' weight, a first place one")
		assert.Contains(t, hit, "ord", "the explanation stays on the hit")
	}
	// The agent's copy was made before the counters were read: none of its hits carries them.
	var agent struct {
		Hits []map[string]json.RawMessage `json:"hits"`
	}
	require.NoError(t, json.Unmarshal([]byte(view.AgentAnswer), &agent))
	require.Len(t, agent.Hits, 2)
	for _, hit := range agent.Hits {
		assert.NotContains(t, hit, "reads", "the agent's answer holds no reads")
	}
	// And /api/v1 is the stored answer still, after a search showed the concepts.
	again := call(t, h, methodGET, "/api/v1"+query, admin, "")
	require.Equal(t, http.StatusOK, again.status, again.raw)
	require.NoError(t, json.Unmarshal([]byte(again.raw), &plain))
	for _, hit := range plain.Hits {
		assert.Equal(t, v1HitKeys, v1Keys(string(hit)), "a hit of /api/v1 is the stored answer's: %s", hit)
	}
}

// errStatement is a read of the counters that failed, as the store answers it.
var errStatement = errors.New("the statement failed")

// noPathReads is the store with one statement that fails: the read of a path's counters.
type noPathReads struct{ store.Store }

func (noPathReads) PathReads(context.Context, string, []string) (map[string]store.Reads, error) {
	return nil, errStatement
}

// A read of the counters that fails loses no hit: the search is answered with `reads_unavailable` and no hit
// carries `reads` — the console says «Counters unavailable», never «never opened» of a document it could not ask.
func TestAdminSearchAnswersReadsUnavailableWhenTheReadFails(t *testing.T) {
	_, mux, admin := adminOver(t, &noPathReads{Store: teststore.Store(t)})
	require.Equal(t, http.StatusCreated, call(t, mux, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":"ops"}`, slugOps)).status)
	for _, p := range []string{"a", "b"} {
		require.Equal(t, http.StatusCreated, call(t, mux, "PUT", "/api/admin/bundles/ops/concepts/notes/"+p, admin,
			fmt.Sprintf(`{"content":"---\ntype: Note\n---\nLighthouse %s.\n"}`, p)).status)
	}
	r := call(t, mux, methodGET, "/api/admin/search?q=lighthouse&bundle=ops&mode=word", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var view struct {
		ReadsUnavailable bool                         `json:"reads_unavailable"`
		Hits             []map[string]json.RawMessage `json:"hits"`
	}
	require.NoError(t, json.Unmarshal([]byte(r.raw), &view))
	assert.True(t, view.ReadsUnavailable, "the answer says the counters could not be read")
	require.Len(t, view.Hits, 2, "the search is answered whole")
	for _, hit := range view.Hits {
		assert.NotContains(t, hit, "reads", "no hit carries the counters it could not read")
	}
}

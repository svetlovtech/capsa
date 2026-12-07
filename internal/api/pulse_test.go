package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// pulsePart is one of the route's two counts, read as JSON.
func pulsePart(t *testing.T, r resp, name string) map[string]any {
	t.Helper()
	m, ok := r.obj()[name].(map[string]any)
	require.True(t, ok, "%s is missing from %s", name, r.raw)
	return m
}

// The pulse's route answers both counts — the change feed by day, the query
// log by weekday and hour — as identifiers and counters: no body, no query's
// text. A bundle outside the token's list is in no count, and a restricted
// token is answered, not refused: the listings it cannot read are whole
// installation, these counts are its bundles'.
func TestAdminPulse(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	searcher := &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead}}
	for _, c := range []struct{ slug, path string }{{slugOps, "notes/a"}, {slugOps, "notes/b"}, {slugBeta, "notes/c"}} {
		_, _, err := svc.PutConcept(t.Context(), writer, c.slug, c.path, "---\ntype: Note\n---\n# Title\n\nThe body of the note.\n")
		require.NoError(t, err, c.path)
	}
	for _, q := range []struct{ text, bundle string }{{"body", slugOps}, {"body", slugBeta}, {"zzzquux", slugOps}} {
		_, err := svc.Search(t.Context(), searcher, &service.Query{Text: q.text, Bundle: q.bundle})
		require.NoError(t, err, q.text)
	}

	r := call(t, h, methodGET, "/api/admin/pulse", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	changes, queries := pulsePart(t, r, "changes"), pulsePart(t, r, "queries")
	assert.InDelta(t, float64(3), changes["rows"], 0, "three concept.put in the window")
	today := changes["days"].([]any)
	assert.InDelta(t, float64(3), today[len(today)-1].(map[string]any)["total"], 0, "every one today")
	assert.Equal(t, []any{"concept.put"}, changes["kinds"], "the feed's kinds, and nothing else")
	assert.Len(t, changes["days"], service.DefaultPulseDays, "the empty days are among them")
	assert.Equal(t, false, changes["cut"])
	assert.Len(t, queries["cells"], 7*24)
	assert.Len(t, queries["hours"], 24)
	assert.InDelta(t, float64(3), queries["rows"], 0)
	assert.NotContains(t, r.raw, "The body of the note", "no body in the counts")
	assert.NotContains(t, r.raw, "zzzquux", "no query's text in the counts")
	for _, part := range []map[string]any{changes, queries} {
		assert.Len(t, strings.Split(part["from"].(string), "-"), 3)
	}

	r = call(t, h, methodGET, "/api/admin/pulse?days=7", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Len(t, pulsePart(t, r, "changes")["days"].([]any), 7)
	r = call(t, h, methodGET, "/api/admin/pulse?days=-5", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Len(t, pulsePart(t, r, "changes")["days"].([]any), 1, "a window is at least today")
	r = call(t, h, methodGET, "/api/admin/pulse?days=999999", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Len(t, pulsePart(t, r, "changes")["days"].([]any), service.MaxPulseDays, "and at most a year")

	// A bundle outside the token's list is in no count.
	restricted, _, err := svc.CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	r = call(t, h, methodGET, "/api/admin/pulse", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	changes, queries = pulsePart(t, r, "changes"), pulsePart(t, r, "queries")
	assert.InDelta(t, float64(2), changes["rows"], 0, "only its own bundle's writes")
	assert.InDelta(t, float64(2), queries["rows"], 0, "only its own bundle's searches: the one of every bundle would not be")

	reader, _, err := svc.CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/pulse", reader, "").status, "the admin scope")
	assert.Equal(t, http.StatusUnauthorized, call(t, h, methodGET, "/api/admin/pulse", "", "").status)
}

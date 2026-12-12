package api

import (
	"math"
	"net/http"
	"slices"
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

// rankOf is a sorted sample's percentile by the nearest rank, as the pulse
// takes it — for reading the listing's own rows against the pulse's figure.
func rankOf(sorted []float64, p float64) float64 {
	i := min(max(int(math.Ceil(p*float64(len(sorted))))-1, 0), len(sorted)-1)
	return sorted[i]
}

// The pulse's route answers both counts — the change feed by day, the query
// log by weekday and hour, with the latency of the window whole — as
// identifiers and counters: no body, no query's text. A bundle outside the
// token's list is in no count, and a restricted token is answered, not
// refused: the listings it cannot read are whole installation, these counts
// are its bundles'.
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

	// The window's p50 and p95 are the nearest rank over the listing's own
	// rows — every search of the window, read as the console reads them.
	r = call(t, h, methodGET, "/api/admin/queries?limit=1000", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	listed := r.obj()["queries"].([]any)
	sample := make([]float64, 0, len(listed))
	for _, row := range listed {
		latency, ok := row.(map[string]any)["latency_ms"].(float64)
		require.True(t, ok, "a row of the listing carries its latency")
		sample = append(sample, latency)
	}
	require.Len(t, sample, 3)
	slices.Sort(sample)
	pulse := call(t, h, methodGET, "/api/admin/pulse", admin, "")
	require.Equal(t, http.StatusOK, pulse.status, pulse.raw)
	queries = pulsePart(t, pulse, "queries")
	assert.InDelta(t, rankOf(sample, 0.50), queries["p50_ms"], 0, "the second of three")
	assert.InDelta(t, rankOf(sample, 0.95), queries["p95_ms"], 0, "the third of three: the slowest")
	assert.LessOrEqual(t, queries["p50_ms"].(float64), queries["p95_ms"].(float64))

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
	// The pulse is the console's, behind read: a read token is answered; a write token is refused naming the scope.
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/pulse", reader, "").status)
	writeOnly, _, err := svc.CreateToken(t.Context(), nameTest, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/pulse", writeOnly, "").status, "write is not read")
	assert.Equal(t, http.StatusUnauthorized, call(t, h, methodGET, "/api/admin/pulse", "", "").status)
}

package api

import (
	"maps"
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
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	r = call(t, h, methodGET, "/api/admin/pulse", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	changes, queries = pulsePart(t, r, "changes"), pulsePart(t, r, "queries")
	assert.InDelta(t, float64(2), changes["rows"], 0, "only its own bundle's writes")
	assert.InDelta(t, float64(2), queries["rows"], 0, "only its own bundle's searches: the one of every bundle would not be")
	// Its three lists hold its own bundle's searches alone, and nobody's token: the searcher carried no identifier.
	for _, list := range []string{"days", "bundles", "tokens"} {
		rows := rowsOf(t, queries[list])
		assert.Equal(t, 2, summed(rows, "queries"), "%s: only its own bundle's searches", list)
	}
	assert.Len(t, queries["bundles"], 1, "its one bundle")
	assert.Equal(t, []map[string]any{{"token": "", "empty": float64(1), "others": float64(0), "queries": float64(2)}}, rowsOf(t, queries["tokens"]),
		"a search logged under no token is one row under no name")

	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	// The pulse is the console's, behind read: a read token is answered; a write token is refused naming the scope.
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/pulse", reader, "").status)
	writeOnly, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/pulse", writeOnly, "").status, "write is not read")
	assert.Equal(t, http.StatusUnauthorized, call(t, h, methodGET, "/api/admin/pulse", "", "").status)
}

// summed is a list's rows summed by one counter.
func summed(rows []map[string]any, counter string) int {
	n := 0
	for _, row := range rows {
		v, ok := row[counter].(float64)
		if !ok {
			return -1
		}
		n += int(v)
	}
	return n
}

// keysOf is a JSON object's keys, sorted.
func keysOf(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }

// The pulse's queries carry the window's searches as three lists — a day, a bundle and a token — counted in
// the one walk and named as the query log's listing names them: a bundle by its identifier, "" for every
// bundle; a token by its identifier. A row holds its keys alone: no query's text is in the answer. A
// restricted admin token is answered, never refused — its own bundles' searches, and never the search of
// every bundle, which is in the lists of an unrestricted token alone.
func TestAdminPulseListsTheSearches(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	_, _, err := svc.PutConcept(t.Context(), writer, slugOps, "notes/a", "---\ntype: Note\n---\n# Title\n\nThe body of the note.\n")
	require.NoError(t, err)
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	ops := ""
	for _, b := range bundles {
		if b.Slug == slugOps {
			ops = b.ID
		}
	}
	require.NotEmpty(t, ops, "the bundle's identifier, as a row of the listing carries it")

	// Seeker searches its bundle three times — once for what nothing holds — and other searches once, every bundle.
	_, seeker, err := svc.Tokens().CreateToken(t.Context(), nameTest, "seeker", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	_, other, err := svc.Tokens().CreateToken(t.Context(), nameTest, "other", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	const secret = "zzzquux"
	for _, q := range []struct {
		tok          *store.Token
		text, bundle string
	}{{seeker, "body", slugOps}, {seeker, secret, slugOps}, {seeker, "body", slugOps}, {other, "body", ""}} {
		_, err := svc.Search(t.Context(), q.tok, &service.Query{Text: q.text, Bundle: q.bundle})
		require.NoError(t, err, q.text)
	}

	r := call(t, h, methodGET, "/api/admin/pulse?days=3", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	queries := pulsePart(t, r, "queries")
	for _, list := range []struct {
		name string
		keys []string
	}{
		{"days", []string{"day", "empty", "p50_ms", "p95_ms", "queries"}},
		{"bundles", []string{"bundle", "empty", "others", "queries"}},
		{"tokens", []string{"empty", "others", "queries", "token"}},
	} {
		rows := rowsOf(t, queries[list.name])
		assert.NotEmpty(t, rows, list.name)
		for _, row := range rows {
			assert.Equal(t, list.keys, keysOf(row), "%s: a row's keys, and nothing more", list.name)
		}
		assert.Equal(t, 4, summed(rows, "queries"), "%s counts the window's four searches", list.name)
		assert.Equal(t, 1, summed(rows, "empty"), "%s counts the one empty search", list.name)
	}
	days := rowsOf(t, queries["days"])
	require.Len(t, days, 3)
	assert.Equal(t, queries["from"], days[0]["day"], "oldest first")
	for i := range days {
		if i > 0 {
			assert.Less(t, days[i-1]["day"], days[i]["day"])
		}
		if days[i]["queries"] == float64(0) {
			assert.Equal(t, map[string]any{"day": days[i]["day"], "empty": float64(0), "p50_ms": float64(0), "p95_ms": float64(0), "queries": float64(0)},
				days[i], "a day without a search is a row of zeros")
		} else {
			assert.LessOrEqual(t, days[i]["p50_ms"], days[i]["p95_ms"])
		}
	}
	assert.Equal(t, []map[string]any{
		{"bundle": ops, "empty": float64(1), "others": float64(0), "queries": float64(3)},
		{"bundle": "", "empty": float64(0), "others": float64(0), "queries": float64(1)},
	}, rowsOf(t, queries["bundles"]), "the busiest first; every bundle under no name")
	assert.Equal(t, []map[string]any{
		{"token": seeker.ID, "empty": float64(1), "others": float64(0), "queries": float64(3)},
		{"token": other.ID, "empty": float64(0), "others": float64(0), "queries": float64(1)},
	}, rowsOf(t, queries["tokens"]), "whose searches, the busiest first")
	assert.NotContains(t, r.raw, secret, "no query's text in the lists")
	assert.NotContains(t, r.raw, "The body of the note", "no body in the lists")

	// A restricted admin token: its own bundle's searches — the three of seeker — and never the search of
	// every bundle, so other is in no row.
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	r = call(t, h, methodGET, "/api/admin/pulse?days=3", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	queries = pulsePart(t, r, "queries")
	assert.Equal(t, []map[string]any{{"bundle": ops, "empty": float64(1), "others": float64(0), "queries": float64(3)}}, rowsOf(t, queries["bundles"]))
	assert.Equal(t, []map[string]any{{"token": seeker.ID, "empty": float64(1), "others": float64(0), "queries": float64(3)}}, rowsOf(t, queries["tokens"]))
	assert.Equal(t, 3, summed(rowsOf(t, queries["days"]), "queries"))
}

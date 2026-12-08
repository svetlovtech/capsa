package store

import (
	"encoding/json"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// valueMaps collects every property list of a request's value maps: what the
// engine is asked to answer for a node.
func valueMaps(t *testing.T, v any, out *[][]string) {
	t.Helper()
	switch v := v.(type) {
	case map[string]any:
		if props, ok := v["properties"].([]any); ok {
			names := make([]string, 0, len(props))
			for _, p := range props {
				names = append(names, p.(string))
			}
			*out = append(*out, names)
		}
		for _, child := range v {
			valueMaps(t, child, out)
		}
	case []any:
		for _, child := range v {
			valueMaps(t, child, out)
		}
	}
}

// The pulse's page of the query log carries the properties the view counts
// and never the query's text: a query never leaves the engine for it.
func TestPulseQueriesPageAsksForNoQuery(t *testing.T) {
	for _, before := range []int64{0, 42} {
		req, err := pulseQueriesPage(before, PulsePage).request()
		require.NoError(t, err)
		b, err := json.Marshal(req)
		require.NoError(t, err)
		var v any
		require.NoError(t, json.Unmarshal(b, &v))
		var maps [][]string
		valueMaps(t, v, &maps)
		require.Len(t, maps, 1)
		require.Equal(t, []string{"nid", "at", "latency_ms", "results", "bundle"}, maps[0])
		require.False(t, slices.Contains(maps[0], "query"), "the page asks for the query's text")
	}
}

// The query log's walk is bounded by what it reads: a row of another bundle
// is read and not kept, and is of that number — a restriction that keeps
// one row in many costs the walk no more rows than a dense one, and the
// walk says cut when it stopped.
func TestPulseQueryWalkIsBoundedByWhatItReads(t *testing.T) {
	r := New(testdb.New(t))
	ctx := t.Context()
	kept, err := r.UpsertBundle(ctx, "kb", "", "", "0.3", nil)
	require.NoError(t, err)
	other, err := r.UpsertBundle(ctx, slugOther, "", "", "0.3", nil)
	require.NoError(t, err)
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, pathKept, kept.ID, modeVector, time.Millisecond, 1, nil, nil))
	for i := range 4 { // newer than the kept row, every one
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "q"+strconv.Itoa(i), other.ID, modeVector, time.Millisecond, 1, nil, nil))
	}
	since := time.Now().Add(-time.Hour)

	ticks, cut, err := r.QueryTicks(ctx, since, []string{kept.ID}, 100)
	require.NoError(t, err)
	require.Len(t, ticks, 1, "the bundle's search alone, once the log is read to its end")
	assert.False(t, cut)

	ticks, cut, err = r.QueryTicks(ctx, since, []string{kept.ID}, 3)
	require.NoError(t, err)
	assert.Empty(t, ticks, "three rows of another bundle were all the walk read")
	assert.True(t, cut, "rows were left unread")
}

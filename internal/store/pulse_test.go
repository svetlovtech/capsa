package store

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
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

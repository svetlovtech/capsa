package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Two bundles connect by nothing. A search that names no bundle spans both, an
// inbox lists its own bundle's episodes alone, and a link from one bundle into
// the other's folder escapes it (OKF-W019): it makes no edge, so memory_get
// names no neighbour.
func TestTwoBundlesConnectByNothing(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, "personal", "travel/paris", "---\ntype: Note\ntitle: Paris\ndescription: A week in Paris.\n---\n# Paris\n\nA week in Paris, then [Lisbon](../../work/trips/lisbon.md).\n")
	f.put(t, "work", "trips/lisbon", "---\ntype: Note\ntitle: Lisbon\ndescription: A conference in Lisbon.\n---\n# Lisbon\n\nA conference in Lisbon.\n")
	paris := f.remember(t, "personal", "A week in Paris.")
	lisbon := f.remember(t, "work", "A conference in Lisbon.")

	bundlesOf := func(page map[string]any) []string {
		out := make([]string, 0, 4)
		for _, h := range page["hits"].([]any) {
			out = append(out, h.(map[string]any)[keyBundle].(string))
		}
		return out
	}
	// A search with no bundle spans the two; one that names a bundle stays in it.
	both := e.must(toolMemorySearch, `{"query":"Paris Lisbon"}`)
	assert.Equal(t, "vector", both["mode"])
	assert.ElementsMatch(t, []string{"personal", "work"}, bundlesOf(both))
	assert.ElementsMatch(t, []string{"work"}, bundlesOf(e.must(toolMemorySearch, `{"query":"Paris Lisbon","bundle":"work"}`)))

	// The link escapes the bundle: the lint names the line, and no edge is made.
	lint := e.must(toolOKFLint, `{"bundle":"personal"}`)
	findings := lint["findings"].([]any)
	rules := make([]string, 0, len(findings))
	for _, finding := range findings {
		rules = append(rules, finding.(map[string]any)["rule"].(string))
	}
	assert.Contains(t, rules, "OKF-W019")
	assert.NotContains(t, e.must(toolMemoryGet, `{"bundle":"personal","path":"travel/paris"}`), "neighbors")
	assert.NotContains(t, e.must(toolMemoryGet, `{"bundle":"work","path":"trips/lisbon"}`), "neighbors")

	// Each inbox lists its own bundle's episodes.
	assert.Equal(t, []int64{paris}, episodeIDs(t, e.must(toolMemoryInbox, `{"bundle":"personal"}`)))
	assert.Equal(t, []int64{lisbon}, episodeIDs(t, e.must(toolMemoryInbox, `{"bundle":"work"}`)))
}

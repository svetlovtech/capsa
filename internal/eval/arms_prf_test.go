package eval

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestChooseExpansionTakesTheBandAndTheCount: the terms that join the query are the mid-frequency ones — a stopword
// below the floor and a hapax above the ceiling are left out — ranked by the chunks of the top that hold them,
// never the query's own, at most m. A unit test: the choice alone, no server.
func TestChooseExpansionTakesTheBandAndTheCount(t *testing.T) {
	// A thousand chunks indexed: a stopword in nine of ten, a hapax in one, the rest in between.
	td := TermDocs{Chunks: 1000, Docs: map[string]int{
		"the": 900, "rabbit": 1, "warren": 40, "burrow": 60, "meadow": 30, "fox": 50, "hedg": 20, "stream": 10,
	}}
	top := []string{
		"the warren burrow rabbit", // the first pass's best chunk
		"the warren meadow",
		"the burrow fox",
		"the warren hedg",
		"the stream",
		"the burrow stream", // the sixth: beyond k, read by nothing
	}
	got := chooseExpansion([]string{"warren"}, top, td, PRFChunks, PRFTerms)
	require.Equal(t, []string{"burrow", "stream", "hedg", "meadow", "fox"}, got, "by the chunks of the top that hold them, then the rarer, then the name")
	assert.NotContains(t, got, "the", "a stopword is below the floor")
	assert.NotContains(t, got, "warren", "the query's own term never joins")
	assert.NotContains(t, got, "rabbit", "a hapax is above the ceiling")

	// The count: at most m, the first of the order kept.
	assert.Equal(t, []string{"burrow", "stream"}, chooseExpansion([]string{"warren"}, top, td, PRFChunks, 2))
	// Beyond k a chunk is not read: its words count for nothing, and a chunk of it alone names nothing.
	assert.Equal(t, []string{"meadow", "burrow"}, chooseExpansion([]string{"warren"}, top, td, 2, 10), "one chunk each: the rarer first")
	// A term the store counts in no chunk is not in the band; nothing indexed chooses nothing.
	assert.Empty(t, chooseExpansion(nil, top, TermDocs{Chunks: 0, Docs: td.Docs}, 5, 10))
	assert.Empty(t, chooseExpansion(nil, []string{"unheard"}, TermDocs{Chunks: 1000, Docs: map[string]int{}}, 5, 10))
	// A term of the top that is unknown to the store is left out as one of no document.
	assert.Equal(t, []string{"burrow"}, chooseExpansion([]string{"warren"}, []string{"burrow unheard"}, td, 5, 10))
	// A term counts for a chunk once: one that stands thrice in a single chunk ranks behind one that two chunks hold.
	thrice := strings.Repeat("burrow ", 3) + "meadow"
	assert.Equal(t, []string{"meadow"}, chooseExpansion(nil, []string{thrice, "meadow"}, td, 5, 1),
		"a chunk's repeats count once, so the term of two chunks is first")
	assert.Equal(t, []string{"meadow", "burrow"}, chooseExpansion(nil, []string{thrice, "meadow"}, td, 5, 10),
		"one chunk for it, whatever its repeats")
}

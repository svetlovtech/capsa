package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A bundle's lint is made once between two of its writes, and memory_health answers what stands. Between two
// writes the answer is the same byte for byte — the hygiene's and a review's page's; after a write of the bundle it
// is the new state's, at once; a write of another bundle changes nothing.
func TestHealthAnswersWhatStandsBetweenTwoWrites(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/orphan", "---\ntype: Note\ntitle: An orphan\ndescription: D.\n---\n# Orphan\n\nAlone.\n")
	hygiene := func() string {
		_, text := e.call(toolMemoryHealth, `{"bundle":"ops"}`)
		return text
	}
	review := func() string {
		_, text := e.call(toolMemoryHealth, `{"bundle":"ops","review":"island","limit":100}`)
		return text
	}
	islands := func() []any {
		page, ok := mustJSON(t, review())["review"].(map[string]any)
		require.True(t, ok)
		candidates, _ := page["candidates"].([]any)
		return candidates
	}
	first := hygiene()
	require.Equal(t, float64(1), mustJSON(t, first)["hygiene"].(map[string]any)["islands"], "the premise: one island")
	assert.Equal(t, first, hygiene(), "between two writes the answer is the same, byte for byte")
	require.Len(t, islands(), 1, "and the review's: the orphan alone")

	// A write of another bundle changes nothing of this one's answers.
	f.put(t, "beside", "notes/jotted", "---\ntype: Note\ntitle: Jotted\n---\n# Jotted\n")
	assert.Equal(t, first, hygiene(), "a write of another bundle is no miss: the same answer, byte for byte")

	// A write of the bundle is answered at once: the orphan is linked, and is an island no more.
	f.put(t, opsBundle, "notes/linker", "---\ntype: Note\ntitle: The linker\ndescription: D.\n---\n# Linker\n\nSee [orphan](orphan.md).\n")
	after := hygiene()
	assert.NotEqual(t, first, after, "after a write of the bundle the answer is the new state's")
	assert.Equal(t, float64(0), mustJSON(t, after)["hygiene"].(map[string]any)["islands"])
	assert.Empty(t, islands(), "the review answers the new state at once")
	assert.Equal(t, after, hygiene(), "and it stands, byte for byte, until the next write")
}

package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The texts of the chunks of the concepts a list names: every chunk of
// each, keyed by the concept's path, and nothing of a concept the list does
// not name or of one that is not there.
func TestChunkTextsOfNamesEachConceptOnce(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	putConcept(t, r, b, "a", "first", "second")
	putConcept(t, r, b, "b", "third")
	putConcept(t, r, b, "c")

	texts, err := r.ChunkTextsOf(ctx, []string{"kb/a", "kb/b", "kb/none"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"first", "second"}, texts["a"])
	assert.Equal(t, []string{"third"}, texts["b"])
	assert.NotContains(t, texts, "c", "not named: not read")
	assert.NotContains(t, texts, "none")

	empty, err := r.ChunkTextsOf(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, empty)
}

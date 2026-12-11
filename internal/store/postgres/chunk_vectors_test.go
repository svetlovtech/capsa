package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A late answer of a model that was replaced stores nothing. The pass read its page under the first model; a page
// under the second adopted it and flagged the chunk; the first model's answer arrives afterwards. Stored, it would
// take the chunk out of the page with a vector the adopted model did not make: ranked by no search, and made
// again by no pass. The sidecar's write shares the statement. Two adoptions around one write.
func TestALateAnswerOfAReplacedModelStoresNothing(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "late", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	made, err := s.UpsertConceptIn(ctx, &store.Concept{
		BundleID: b.ID, Path: "a", Type: "Note", Title: "a", Status: "stable", Content: "x", ContentHash: "x",
	}, b, "editor", store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Heading: "a", Text: "x"}}})
	require.NoError(t, err)
	unit := func(i int) []float32 {
		v := make([]float32, store.VectorDim)
		v[i] = 1
		return v
	}
	flagged := func() (pending bool) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT pending FROM chunks WHERE concept_id = $1 AND ord = 0`, made.ID).Scan(&pending))
		return pending
	}

	// The first adoption: the pass under the first model reads the page and asks the model for its chunk.
	_, err = s.ListPendingChunks(ctx, 10, "first")
	require.NoError(t, err)
	// The second, around the answer: a page under the model that replaced the first adopts it.
	_, err = s.ListPendingChunks(ctx, 10, "second")
	require.NoError(t, err)
	require.True(t, flagged(), "the adoption flagged the chunk: its vector is the second model's to make")

	// The first model's answer arrives.
	n, err := s.SetChunkEmbeddings(ctx, made.ID, 1, "first", []int{0}, [][]float32{unit(1)})
	require.NoError(t, err, "a write that stored nothing is not an error")
	assert.Zero(t, n, "nothing is stored under a model an adoption replaced")
	set, err := s.StoreChunkVectors(ctx, "first", []store.ConceptVectorsIn{
		{ID: made.ID, Version: 1, Ords: []int{0}, Vectors: [][]float32{unit(1)}}}, true)
	require.NoError(t, err)
	assert.Zero(t, set, "the sidecar's write shares the statement")

	// The chunk waits for the second model still, and that model's answer is the one stored.
	waiting, err := s.ListPendingChunks(ctx, 10, "second")
	require.NoError(t, err)
	require.Len(t, waiting, 1, "still in the page of the adopted model")
	assert.True(t, flagged())
	n, err = s.SetChunkEmbeddings(ctx, made.ID, 1, "second", []int{0}, [][]float32{unit(2)})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.False(t, flagged())
}

package storetest

// The suite of a change of the width under one model: what the store answers on a database whose vectors were made
// at one width when its store opens at another, the model the same.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Doors opens the stores of one database, each at a width of dims and in their order. A call again answers the same
// database: a door at another width is the width changed on it.
type Doors func(dims ...uint) []store.Store

// ADatabase answers the doors of one empty database.
type ADatabase func(tb testing.TB) Doors

// beside is a unit vector halfway between the first two axes: its cosine with either of them is the square root of
// a half.
func beside(dim int) []float32 {
	v := make([]float32, dim)
	v[0], v[1] = 0.5, 0.5
	return v
}

// WidthSwitch runs the suite of a change of the width under one model. A vector's identity carries the width at every
// width but the first, so the change reads like a model switch: every chunk is pending for the model and counted
// stale, the pass makes every vector again at the new width, and a vector of the old one is ranked by no store.
func WidthSwitch(t *testing.T, database ADatabase) {
	t.Helper()
	doors := database(t)
	wide := doors(256, 128)
	first, then := wide[0], wide[1]
	ctx := t.Context()
	const (
		at256 = "m@256" // the identity of the model m at 256
		at128 = "m@128" // the identity of the model m at 128
	)
	kb := seedBundle(t, first, "kb")
	a := seedConcept(t, first, kb, &concept{path: "a", chunks: []store.ChunkInput{{Text: "near"}, {Ord: 1, Text: "far"}}})
	b := seedConcept(t, first, kb, &concept{path: "b", chunks: []store.ChunkInput{{Text: "beside"}}})
	near, far := unitAs(256, 0), unitAs(256, 1)
	n, err := first.SetChunkEmbeddings(ctx, a.ID, a.Version, at256, []int{0, 1}, [][]float32{near, far})
	require.NoError(t, err)
	require.Equal(t, 2, n)
	n, err = first.SetChunkEmbeddings(ctx, b.ID, b.Version, at256, []int{0}, [][]float32{beside(256)})
	require.NoError(t, err)
	require.Equal(t, 1, n)

	// At the width they were made at, the vectors stand: none is pending, none is stale, and the search ranks them.
	pending, err := first.CountPendingChunks(ctx, "", at256)
	require.NoError(t, err)
	assert.Equal(t, 0, pending)
	stale, err := first.CountStaleEmbeddings(ctx, "", at256)
	require.NoError(t, err)
	assert.Equal(t, 0, stale)
	hits, err := first.SearchVector(ctx, near, &store.Filter{EmbeddingModel: at256}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"near", "beside", "far"}, texts(hits))

	// The width changes under one model: every chunk is pending for it and counted stale, and no vector of the old
	// width is ranked at the new one.
	pending, err = then.CountPendingChunks(ctx, "", at128)
	require.NoError(t, err)
	assert.Equal(t, 3, pending, "every chunk is pending at the new width")
	stale, err = then.CountStaleEmbeddings(ctx, "", at128)
	require.NoError(t, err)
	assert.Equal(t, 3, stale, "every vector is stale for the model at the new width")
	hits, err = then.SearchVector(ctx, unitAs(128, 0), &store.Filter{EmbeddingModel: at256}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "a vector of the old width is ranked by no store at the new one")

	// The pass lists every chunk and makes its vector again at the new width, under the new identity.
	page, err := then.ListPendingChunks(ctx, 0, at128)
	require.NoError(t, err)
	require.Len(t, page, 3)
	byConcept := map[int64][]store.PendingChunk{}
	for _, c := range page {
		byConcept[c.ConceptID] = append(byConcept[c.ConceptID], c)
	}
	require.Len(t, byConcept, 2)
	made := 0
	for _, chunks := range byConcept {
		ords, vecs := make([]int, 0, len(chunks)), make([][]float32, 0, len(chunks))
		for _, c := range chunks {
			ords = append(ords, c.Ord)
			v := beside(128)
			if c.Path == "a" {
				v = unitAs(128, c.Ord)
			}
			vecs = append(vecs, v)
		}
		n, err := then.SetChunkEmbeddings(ctx, chunks[0].ConceptID, chunks[0].Version, at128, ords, vecs)
		require.NoError(t, err)
		made += n
	}
	require.Equal(t, 3, made, "every chunk takes its vector again")

	// After the pass nothing is pending or stale, the search ranks the new vectors alone, and no store at the old
	// width finds one: the old width is gone.
	pending, err = then.CountPendingChunks(ctx, "", at128)
	require.NoError(t, err)
	assert.Equal(t, 0, pending)
	stale, err = then.CountStaleEmbeddings(ctx, "", at128)
	require.NoError(t, err)
	assert.Equal(t, 0, stale)
	hits, err = then.SearchVector(ctx, unitAs(128, 0), &store.Filter{EmbeddingModel: at128}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"near", "beside", "far"}, texts(hits))
	require.NotEmpty(t, hits)
	assert.InDelta(t, float32(1), hits[0].Score, 1e-6)
	old := doors(256)[0]
	hits, err = old.SearchVector(ctx, near, &store.Filter{EmbeddingModel: at128}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "no vector stands at the old width")
}

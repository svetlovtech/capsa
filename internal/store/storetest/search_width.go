package storetest

// The suite of a store opened at another width than the first, and at no width: what a vector of another width meets
// through the store. What the engine does with such a vector is its own test's.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// AtWidth opens a store whose vectors are dim wide: another than the first one, or none at all (0).
type AtWidth func(tb testing.TB, dim uint) store.Store

// unitAs is a unit vector dim wide: 1 at i, 0 elsewhere.
func unitAs(dim, i int) []float32 {
	v := make([]float32, dim)
	v[i] = 1
	return v
}

// AnotherWidth runs the suite over a store at another width than the first: a vector of another width is refused
// before anything is sent, and never ranked; a store without a width takes no vector and searches none.
func AnotherWidth(t *testing.T, open AtWidth) {
	t.Helper()

	// The width of the vectors is the store's, never a constant: a corpus of the store's width is searched by
	// meaning, and a vector of another width is refused before anything is sent.
	t.Run("a vector of another width is refused at a narrower store", func(t *testing.T) {
		r := open(t, 256)
		ctx := t.Context()
		const narrow = "m@256" // the identity of the model m at 256
		kb := seedBundle(t, r, "kb")
		a := seedConcept(t, r, kb, &concept{path: "a", chunks: []store.ChunkInput{{Text: "near"}, {Ord: 1, Text: "far"}}})
		wide := seedConcept(t, r, kb, &concept{path: "wide", chunks: []store.ChunkInput{{Text: "wide once"}}})
		near, far := unitAs(256, 0), unitAs(256, 1)
		n, err := r.SetChunkEmbeddings(ctx, a.ID, a.Version, narrow, []int{0, 1}, [][]float32{near, far})
		require.NoError(t, err)
		require.Equal(t, 2, n, "a vector of the store's width is stored")
		_, err = r.SetChunkEmbeddings(ctx, wide.ID, wide.Version, narrow, []int{0}, [][]float32{unitAs(store.FirstVectorDim, 0)})
		require.ErrorContains(t, err, "unusable vector")
		require.ErrorContains(t, err, "the width is 256")
		_, err = r.SearchVector(ctx, unitAs(store.FirstVectorDim, 0), &store.Filter{EmbeddingModel: narrow}, 10)
		require.ErrorContains(t, err, "dimensions, want 256")

		// The store's own vectors are ranked on their width, nearest first.
		hits, err := r.SearchVector(ctx, near, &store.Filter{EmbeddingModel: narrow}, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"near", "far"}, texts(hits))
		assert.Equal(t, "a", hits[0].Path)
		assert.InDelta(t, float32(1), hits[0].Score, 1e-6, "the cosine on a 256-wide index")

		// Made again at the store's width, the refused chunk takes its vector.
		n, err = r.SetChunkEmbeddings(ctx, wide.ID, wide.Version, narrow, []int{0}, [][]float32{unitAs(256, 2)})
		require.NoError(t, err, "made again by capsa index, at the store's width")
		require.Equal(t, 1, n)
	})

	// A store without a width — no provider — takes no vector and searches none.
	t.Run("a store without a width takes no vector and searches none", func(t *testing.T) {
		none := open(t, 0)
		ctx := t.Context()
		_, err := none.SearchVector(ctx, unitAs(256, 0), &store.Filter{EmbeddingModel: "m@256"}, 10)
		require.ErrorContains(t, err, "needs the width")
		kb := seedBundle(t, none, "kb")
		c := seedConcept(t, none, kb, &concept{path: "a", chunks: []store.ChunkInput{{Text: "a narrow"}}})
		_, err = none.SetChunkEmbeddings(ctx, c.ID, c.Version, "m@256", []int{0}, [][]float32{unitAs(256, 0)})
		require.ErrorContains(t, err, "unusable vector")
	})
}

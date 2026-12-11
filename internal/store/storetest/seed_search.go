package storetest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// unitAt is a unit vector as wide as the store's index: 1 at i, 0 elsewhere.
func unitAt(i int) []float32 {
	v := make([]float32, store.VectorDim)
	v[i] = 1
	return v
}

// seedVectors gives a stored concept's chunks their vectors through the
// indexer's door: the i-th vector is the chunk at the ordinal i, made by the
// model named. A chunk left out stays pending.
func seedVectors(t *testing.T, r store.Store, c store.UpsertConceptResult, model string, vecs ...[]float32) {
	t.Helper()
	ords := make([]int, len(vecs))
	for i := range vecs {
		ords[i] = i
	}
	n, err := r.SetChunkEmbeddings(t.Context(), c.ID, c.Version, model, ords, vecs)
	require.NoError(t, err)
	require.Equal(t, len(vecs), n, "every chunk took its vector")
}

// texts lists the chunks of the hits, in order.
func texts(hits []store.Hit) []string {
	out := make([]string, len(hits))
	for i := range hits {
		out[i] = hits[i].Text
	}
	return out
}

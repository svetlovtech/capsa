package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// FuseRRF fuses the two legs by reciprocal rank at k = 60: a chunk found by both legs sums its
// two ranks' shares; a tie keeps the vector leg's rank, then the word leg's; a full tie keeps
// the legs' own order.
func TestFuseRRF(t *testing.T) {
	key := func(h *store.Hit) [2]int64 { return [2]int64{h.ConceptID, int64(h.Ord)} }
	hit := func(id int64) store.Hit { return store.Hit{ConceptID: id, Ord: 0} }
	ids := func(hits []store.Hit) []int64 {
		out := make([]int64, len(hits))
		for i := range hits {
			out[i] = hits[i].ConceptID
		}
		return out
	}

	t.Run("both legs", func(t *testing.T) {
		// a first by the vectors, b first by the words: b's two shares beat a's one.
		out, scores := FuseRRF([]store.Hit{hit(1), hit(2)}, []store.Hit{hit(2), hit(3)}, key)
		assert.Equal(t, []int64{2, 1, 3}, ids(out))
		assert.InDelta(t, 1.0/62.0+1.0/61.0, scores[0], 1e-12, "b: the vectors' rank 2 and the words' rank 1")
		assert.InDelta(t, 1.0/61.0, scores[1], 1e-12, "a: the vectors' rank 1 alone")
		assert.InDelta(t, 1.0/62.0, scores[2], 1e-12, "c: the words' rank 2 alone")
	})

	t.Run("a tie keeps the vector leg's rank, then the word leg's", func(t *testing.T) {
		// x is the vectors' second and the words' first; y the vectors' first and the words'
		// second: the same two shares, and the vector leg's rank decides.
		out, _ := FuseRRF([]store.Hit{hit(1), hit(2)}, []store.Hit{hit(2), hit(1)}, key)
		assert.Equal(t, []int64{1, 2}, ids(out), "the vector leg's rank 1 before its rank 2")
		// a and c hold one share each, and a was placed by the vectors.
		out, _ = FuseRRF([]store.Hit{hit(1)}, []store.Hit{hit(3), hit(2)}, key)
		assert.Equal(t, []int64{1, 3, 2}, ids(out))
	})

	t.Run("one leg alone keeps its order", func(t *testing.T) {
		out, scores := FuseRRF([]store.Hit{hit(1), hit(2)}, nil, key)
		assert.Equal(t, []int64{1, 2}, ids(out))
		assert.InDelta(t, 1.0/61.0, scores[0], 1e-12)
		assert.InDelta(t, 1.0/62.0, scores[1], 1e-12)
	})

	t.Run("nothing", func(t *testing.T) {
		out, scores := FuseRRF([]store.Hit{}, []store.Hit{}, key)
		require.Empty(t, out)
		require.Empty(t, scores)
	})
}

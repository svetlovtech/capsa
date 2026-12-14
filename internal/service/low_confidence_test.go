package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// low_confidence is read from cosines alone: two equally weak ones make a vector answer low. A
// reranked vector answer carries the reranker's scores where the cosines were, and nothing is read
// from them; the hybrid reads the vector leg's cosines of its hits, never the fused shares, and a
// hit the words placed alone adds none; a word answer has no cosine to read.
func TestLowConfidenceIsReadFromCosinesAlone(t *testing.T) {
	chunk := func(id int64, score float32) store.Hit {
		return store.Hit{ConceptID: id, Score: score}
	}
	for _, tc := range []struct {
		name string
		st   searchState
		low  bool
	}{
		{"two equally weak cosines", searchState{mode: ModeVector,
			hits: []store.Hit{chunk(1, 0.2), chunk(2, 0.2)}}, true},
		{"a clear cosine", searchState{mode: ModeVector,
			hits: []store.Hit{chunk(1, 0.8), chunk(2, 0.5)}}, false},
		{"the same scores under a reranker are not cosines", searchState{mode: modeVectorRerank,
			hits: []store.Hit{chunk(1, 0.2), chunk(2, 0.2)}}, false},
		{"the hybrid reads the vector leg's cosines, not the fused shares", searchState{mode: ModeHybrid,
			hits:     []store.Hit{chunk(1, 0.03), chunk(2, 0.02)},
			vecScore: map[hitKey]float32{{concept: 1}: 0.2, {concept: 2}: 0.2}}, true},
		{"the hybrid: a hit the words placed alone adds no cosine", searchState{mode: ModeHybrid,
			hits:     []store.Hit{chunk(1, 0.03), chunk(2, 0.02)},
			vecScore: map[hitKey]float32{{concept: 2}: 0.8}}, false},
		{"a word answer is never low", searchState{mode: modeFTS,
			hits: []store.Hit{chunk(1, 30), chunk(2, 30)}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.st.order("", 8)
			assert.Equal(t, tc.low, lowConfidenceOf(&tc.st))
		})
	}
}

// A literal match changes the order. Confidence uses the raw cosines of the hits that made the page.
func TestVectorConfidenceBeforeBoost(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second float32
		limit         int
		low           bool
	}{
		{"weak match crosses the threshold", 0.29, 0.26, 2, true},
		{"boost hides a tie", 0.6, 0.595, 2, true},
		{"boost makes a tie", 0.58, 0.6, 2, false},
		{"only the boosted hit survives", 0.29, 0.305, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := searchState{mode: ModeVector, hits: []store.Hit{
				{ConceptID: 1, Score: tc.first, Text: "harbor"},
				{ConceptID: 2, Score: tc.second},
			}}
			st.order("harbor", tc.limit)
			require.Len(t, st.hits, tc.limit)
			assert.InDelta(t, tc.first+0.02, st.hits[0].Score, 1e-6)
			assert.Equal(t, tc.low, lowConfidenceOf(&st))
		})
	}
}

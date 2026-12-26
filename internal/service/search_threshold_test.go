package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/svetlovtech/capsa/internal/store"
)

// A base's threshold is the fifth percentile of its history, by the nearest rank: of a hundred scores in
// order the fifth from the bottom whatever the rest are worth, and a history of repeats counts the rows.
func TestWordThresholdIsTheFifthPercentileOfTheHistory(t *testing.T) {
	ramp := make([]float32, 0, 100)
	for i := 1; i <= 100; i++ {
		ramp = append(ramp, float32(i))
	}
	t.Run("a hundred scores one apart", func(t *testing.T) {
		th, ok := wordThreshold(ramp)
		assert.True(t, ok)
		assert.Equal(t, float32(5), th)
	})
	t.Run("the order of the history is not its rank's", func(t *testing.T) {
		// The five lowest open the slice from the top down; the rest are 6 to 100.
		inFront := append([]float32{5, 4, 3, 2, 1}, ramp[5:]...)
		th, ok := wordThreshold(inFront)
		assert.True(t, ok)
		assert.Equal(t, float32(5), th)
		assert.Len(t, inFront, 100)
		assert.Equal(t, float32(5), inFront[0], "the history is not changed")
		assert.Equal(t, float32(1), inFront[4])
	})
	t.Run("two hundred scores: the tenth from the bottom", func(t *testing.T) {
		twice := append(append([]float32{}, ramp...), ramp...)
		th, ok := wordThreshold(twice)
		assert.True(t, ok)
		assert.Equal(t, float32(5), th, "each of the first ten values stands twice")
	})
	t.Run("a base of high scores has a high line, a base of low ones a low one", func(t *testing.T) {
		high := make([]float32, 0, 100)
		low := make([]float32, 0, 100)
		for i := range ramp {
			high = append(high, ramp[i]+100)
			low = append(low, ramp[i]/10)
		}
		th, ok := wordThreshold(high)
		assert.True(t, ok)
		assert.Equal(t, float32(105), th)
		th, ok = wordThreshold(low)
		assert.True(t, ok)
		assert.Equal(t, float32(0.5), th)
	})
}

// A base under the minimum of history has no threshold: its word answers name no doubt until its history
// stands — an empty log, a week of few asks and a history one ask short alike.
func TestWordThresholdNeedsTheMinimumHistory(t *testing.T) {
	for _, tc := range []struct {
		name string
		asks int
	}{
		{"no history", 0},
		{"one ask", 1},
		{"a history one ask short", wordThresholdMinAsks - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			best := make([]float32, tc.asks)
			th, ok := wordThreshold(best)
			assert.False(t, ok)
			assert.Zero(t, th)
		})
	}
	t.Run("at the minimum the line stands", func(t *testing.T) {
		best := make([]float32, wordThresholdMinAsks)
		th, ok := wordThreshold(best)
		assert.True(t, ok)
		assert.Zero(t, th)
	})
}

// The word leg names its doubt when its best score stands under the base's threshold, and by the search's
// own scores under a reranker. The hits stay: a true question under the line keeps its listing. A base
// without a threshold doubts nothing, and an empty answer is the vector rule's alone.
func TestAWordAnswerNamesItsDoubtUnderTheThreshold(t *testing.T) {
	chunk := func(id int64, score float32) store.Hit {
		return store.Hit{ConceptID: id, Score: score}
	}
	for _, tc := range []struct {
		name string
		st   searchState
		low  bool
	}{
		{"a best score under the base's line", searchState{mode: modeFTS, threshold: 16,
			hits: []store.Hit{chunk(1, 12), chunk(2, 11)}}, true},
		{"a best score over the base's line", searchState{mode: modeFTS, threshold: 16,
			hits: []store.Hit{chunk(1, 30), chunk(2, 29)}}, false},
		{"a best score at the line stands", searchState{mode: modeFTS, threshold: 16,
			hits: []store.Hit{chunk(1, 16), chunk(2, 2)}}, false},
		{"a base without a threshold doubts nothing", searchState{mode: modeFTS,
			hits: []store.Hit{chunk(1, 0.5), chunk(2, 0.4)}}, false},
		{"a reranked answer is judged by the search's scores", searchState{mode: modeFTS + rerankSuffix, threshold: 16,
			hits: []store.Hit{chunk(1, 0.9), chunk(2, 0.8)}, before: map[hitKey]float32{{concept: 1}: 12, {concept: 2}: 14}}, true},
		{"a reranked answer over the line by the search's scores", searchState{mode: modeFTS + rerankSuffix, threshold: 16,
			hits: []store.Hit{chunk(1, 0.01), chunk(2, 0.9)}, before: map[hitKey]float32{{concept: 1}: 20, {concept: 2}: 30}}, false},
		{"the hybrid keeps the vector rule: a word-only hit adds no cosine", searchState{mode: ModeHybrid, threshold: 100,
			hits: []store.Hit{chunk(1, 0.03), chunk(2, 0.02)}, vecScore: map[hitKey]float32{{concept: 2}: 0.8}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.st.order("", 8)
			assert.Equal(t, tc.low, lowConfidenceOf(&tc.st))
			assert.NotEmpty(t, tc.st.hits, "the flag hides no hit")
		})
	}
}

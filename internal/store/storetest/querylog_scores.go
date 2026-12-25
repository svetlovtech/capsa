package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// QueryLogScores is the suite of the read of a base's history: the best scores of one mode's searches by
// base, and the two marks of a row that keep a row out of it.
func QueryLogScores(t *testing.T, newStore Factory) {
	t.Helper()
	ctx := t.Context()
	yes := true
	score := func(v float32) *float32 { return &v }

	// An empty log is an empty map.
	t.Run("an empty log answers nothing", func(t *testing.T) {
		r := newStore(t)
		scores, err := r.BestScores(ctx, time.Now().Add(-time.Hour), modeFTS)
		require.NoError(t, err)
		assert.Empty(t, scores)
	})

	// The read answers the rows of the mode named, of the window, that answered a row by their terms: by base,
	// a row of every base its own. The scores are not ordered.
	t.Run("the window's best scores stand by base", func(t *testing.T) {
		r := newStore(t)
		log := func(query, bundle, mode string, results int, top *float32, marks *store.QueryLogMarks) {
			require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, query, bundle, mode, time.Millisecond, results, top, nil, marks))
		}
		since := time.Now().Add(-time.Hour)
		log("a", "one", modeFTS, 3, score(30), nil)
		log("b", "one", modeFTS, 1, score(12), &store.QueryLogMarks{LowConfidence: true})
		log("c", "two", modeFTS, 2, score(40), nil)
		log("d", "", modeFTS, 2, score(22), nil)
		log("vector", "one", modeVector, 2, score(0.9), nil)
		log("nothing", "one", modeFTS, 0, nil, nil)
		log("near words", "one", modeFTS, 3, score(5), &store.QueryLogMarks{LowConfidence: true, Similar: true})
		log("no score", "one", modeFTS, 3, nil, nil)

		scores, err := r.BestScores(ctx, since, modeFTS)
		require.NoError(t, err)
		assert.Equal(t, map[string][]float32{"one": {30, 12}, "two": {40}, "": {22}}, scores)
		vector, err := r.BestScores(ctx, since, modeVector)
		require.NoError(t, err)
		assert.Equal(t, map[string][]float32{"one": {0.9}}, vector, "a row is of its mode alone")
		ahead, err := r.BestScores(ctx, time.Now().Add(time.Hour), modeFTS)
		require.NoError(t, err)
		assert.Empty(t, ahead, "a window that starts ahead of every row holds none")
	})

	// A folded row is still a row: the fold's counters keep sums and no score, and the read never asks them.
	// The prune takes the row, and with it the score.
	t.Run("a folded row still counts, a pruned one no more", func(t *testing.T) {
		r := newStore(t)
		log := func() {
			require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "q", "one", modeFTS, time.Millisecond, 1, score(20), nil, nil))
		}
		log()
		log()
		folded, err := r.FoldQueryLog(ctx, 1000, time.Now().Add(time.Hour))
		require.NoError(t, err)
		require.Equal(t, 2, folded)
		scores, err := r.BestScores(ctx, time.Now().Add(-time.Hour), modeFTS)
		require.NoError(t, err)
		assert.Equal(t, map[string][]float32{"one": {20, 20}}, scores)
		gone, err := r.PruneQueryLog(ctx, time.Now().Add(time.Hour), 100)
		require.NoError(t, err)
		require.Equal(t, 2, gone)
		scores, err = r.BestScores(ctx, time.Now().Add(-time.Hour), modeFTS)
		require.NoError(t, err)
		assert.Empty(t, scores)
	})

	// A row keeps its marks as written: a low answer is weak to the list of the misses, and one of the nearest
	// words is weak too — and no base's history.
	t.Run("a row keeps its marks", func(t *testing.T) {
		r := newStore(t)
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "weak", "one", modeFTS, time.Millisecond, 2, nil, nil,
			&store.QueryLogMarks{LowConfidence: yes}))
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "near", "one", modeFTS, time.Millisecond, 2, score(4), nil,
			&store.QueryLogMarks{LowConfidence: true, Similar: true}))
		from, until := window()
		out, err := r.QueryMisses(ctx, from, until, nil, nil, 10)
		require.NoError(t, err)
		assert.Equal(t, 2, out.Weak, "an answer of the nearest words is a weak ask")
		scores, err := r.BestScores(ctx, from, modeFTS)
		require.NoError(t, err)
		assert.Empty(t, scores, "an ask logged without a score and an answer of the nearest words are no history")
	})
}

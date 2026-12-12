package storetest

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// logSearches writes n logged searches: one tool, the modes in turn.
func logSearches(t *testing.T, r store.Store, n int) {
	t.Helper()
	for i := range n {
		mode := modeFTS
		if i%2 == 0 {
			mode = modeVector
		}
		require.NoError(t, r.QueryLog(t.Context(), "", toolMemorySearch, "search", "", mode, time.Duration(i+1)*time.Millisecond, 1, nil, nil, nil))
	}
}

// summedUp is the statistics without the time of a tool's last use, as a read answers them.
func summedUp(t *testing.T, r store.Store) []store.QueryStats {
	t.Helper()
	stats, err := r.QueryStats(t.Context())
	require.NoError(t, err)
	out := make([]store.QueryStats, len(stats))
	for i, s := range stats {
		s.LastUsedAt = nil
		out[i] = s
	}
	return out
}

// QueryLogFold is the suite of the query log's fold and prune: what a page takes, what lands once and what
// the prune deletes, through the store.
func QueryLogFold(t *testing.T, newStore Factory) {
	t.Helper()

	// A row younger than the grace stays in the tail, where the statistics count it all the same; a fold on a
	// later clock takes it, and the statistics do not move.
	t.Run("the fold takes the rows older than the grace and the statistics stay true", func(t *testing.T) {
		r := newStore(t)
		logSearches(t, r, 5)
		before := summedUp(t, r)
		require.Len(t, before, 1)
		assert.Equal(t, int64(5), before[0].Calls)

		n, err := r.FoldQueryLog(t.Context(), 1000, time.Now())
		require.NoError(t, err)
		assert.Zero(t, n, "no row is older than the grace")
		assert.Equal(t, before, summedUp(t, r))

		later := time.Now().Add(2 * time.Minute)
		n, err = r.FoldQueryLog(t.Context(), 1000, later)
		require.NoError(t, err)
		assert.Equal(t, 5, n)
		assert.Equal(t, before, summedUp(t, r), "the counters hold what the tail held")

		n, err = r.FoldQueryLog(t.Context(), 1000, later)
		require.NoError(t, err)
		assert.Zero(t, n, "nothing is left to take")
		assert.Equal(t, before, summedUp(t, r))
	})

	// Two callers fold one page at once: one lands it, the other is refused, and no row is counted twice.
	t.Run("a page lands once under two callers", func(t *testing.T) {
		r := newStore(t)
		const rows = 20
		logSearches(t, r, rows)
		later := time.Now().Add(2 * time.Minute)
		start := make(chan struct{})
		took := make(chan int, 2)
		failed := make(chan error, 2)
		for range 2 {
			go func() {
				<-start
				n, err := r.FoldQueryLog(t.Context(), 1000, later)
				took <- n
				failed <- err
			}()
		}
		close(start)
		answers := make([]int, 0, 2)
		for range 2 {
			require.NoError(t, <-failed)
			answers = append(answers, <-took)
		}
		slices.Sort(answers)
		assert.Equal(t, []int{0, rows}, answers, "the page is taken once")
		stats := summedUp(t, r)
		require.Len(t, stats, 1)
		assert.Equal(t, int64(rows), stats[0].Calls)
	})
	t.Run("a limit bounds a page", func(t *testing.T) {
		r := newStore(t)
		logSearches(t, r, 6)
		later := time.Now().Add(2 * time.Minute)
		first, err := r.FoldQueryLog(t.Context(), 2, later)
		require.NoError(t, err)
		assert.LessOrEqual(t, first, 2)
		rest, err := r.FoldQueryLog(t.Context(), 2, later)
		require.NoError(t, err)
		assert.LessOrEqual(t, first+rest, 4)
		stats := summedUp(t, r)
		require.Len(t, stats, 1)
		assert.Equal(t, int64(6), stats[0].Calls, "a fold changes the counts by nothing")
	})

	// The prune deletes what a fold counted and nothing younger: a log never folded keeps every row, and the
	// statistics keep what was deleted.
	t.Run("the prune deletes the folded rows alone", func(t *testing.T) {
		r := newStore(t)
		logSearches(t, r, 6)
		before := summedUp(t, r)
		far := time.Now().Add(time.Hour)

		n, err := r.PruneQueryLog(t.Context(), far, 100)
		require.NoError(t, err)
		assert.Zero(t, n, "a log never folded keeps every row")

		later := time.Now().Add(2 * time.Minute)
		folded, err := r.FoldQueryLog(t.Context(), 1, later)
		require.NoError(t, err)
		require.Equal(t, 1, folded)
		n, err = r.PruneQueryLog(t.Context(), far, 100)
		require.NoError(t, err)
		assert.Equal(t, folded, n, "the rows a fold counted, and no other")
		queries, err := r.RecentQueries(t.Context(), 100)
		require.NoError(t, err)
		assert.Len(t, queries, 6-folded)

		folded, err = r.FoldQueryLog(t.Context(), 1000, later)
		require.NoError(t, err)
		assert.Equal(t, 6-1, folded)
		n, err = r.PruneQueryLog(t.Context(), far, 100)
		require.NoError(t, err)
		assert.Equal(t, 6-1, n)
		queries, err = r.RecentQueries(t.Context(), 100)
		require.NoError(t, err)
		assert.Empty(t, queries)
		assert.Equal(t, before, summedUp(t, r), "the counters hold what was deleted")
	})
}

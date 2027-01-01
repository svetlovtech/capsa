package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// QueryLog is the suite of the query log, through the store.
func QueryLog(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("a logged search is listed newest first and counted per tool", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		none, err := r.QueryStats(ctx)
		require.NoError(t, err, "an empty log aggregates to nothing")
		assert.Empty(t, none)
		queries, err := r.RecentQueries(ctx, 5)
		require.NoError(t, err)
		assert.Empty(t, queries)

		score := float32(0.7)
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "как задеплоить", "", modeVector, 150*time.Millisecond, 3, &score, nil, nil))
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "деплой", "", modeFTS, 20*time.Millisecond, 0, nil, nil, nil))
		require.NoError(t, r.QueryLog(ctx, tokenTok, toolAdminSearch, "x y", "bundle-id", modeVectorRerank, 5*time.Millisecond, 1, nil, nil, nil))

		queries, err = r.RecentQueries(ctx, 10)
		require.NoError(t, err)
		require.Len(t, queries, 3)
		assert.Equal(t, store.QueryLogEntry{ID: queries[0].ID, Tool: toolAdminSearch, Query: "x y", Mode: modeVectorRerank, LatencyMs: 5, Results: 1, CreatedAt: queries[0].CreatedAt, TokenID: tokenTok, Bundle: "bundle-id"}, queries[0], "newest first")
		assert.Nil(t, queries[0].TopScore)
		assert.Equal(t, store.QueryLogEntry{ID: queries[2].ID, Tool: toolMemorySearch, Query: "как задеплоить", Mode: modeVector, LatencyMs: 150, Results: 3,
			TopScore: &score, CreatedAt: queries[2].CreatedAt}, queries[2], "as written, the score kept")
		assert.Equal(t, "деплой", queries[1].Query)
		assert.Nil(t, queries[1].TopScore)
		assert.Greater(t, queries[0].ID, queries[2].ID, "the node's own id: unique where a millisecond ties")
		assert.False(t, queries[0].CreatedAt.Before(queries[2].CreatedAt), "the server's clock, one way")

		queries, err = r.RecentQueries(ctx, 2)
		require.NoError(t, err)
		assert.Equal(t, []string{"x y", "деплой"}, func() []string {
			out := make([]string, len(queries))
			for i := range queries {
				out[i] = queries[i].Query
			}
			return out
		}(), "the limit is the newest rows")
		queries, err = r.RecentQueries(ctx, 0)
		require.NoError(t, err)
		assert.Empty(t, queries, "a limit of zero is no rows")

		stats, err := r.QueryStats(ctx)
		require.NoError(t, err)
		require.Len(t, stats, 2)
		assert.Equal(t, toolAdminSearch, stats[0].Tool, "by tool")
		assert.Equal(t, store.QueryStats{Tool: toolAdminSearch, Calls: 1, VectorCalls: 1, AvgLatencyMs: 5, AvgResults: 1, LastUsedAt: stats[0].LastUsedAt}, stats[0],
			"a reranked vector search asked the vectors")
		require.NotNil(t, stats[0].LastUsedAt)
		assert.Equal(t, store.QueryStats{Tool: toolMemorySearch, Calls: 2, VectorCalls: 1, AvgLatencyMs: 85, AvgResults: 1.5, LastUsedAt: stats[1].LastUsedAt}, stats[1])

		// A pass may write its rows without waiting for the write-ahead log.
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "ещё", "", modeFTS, 0, 0, nil, nil, nil, store.Unawaited()))
		queries, err = r.RecentQueries(ctx, 10)
		require.NoError(t, err)
		assert.Len(t, queries, 4)
	})
	t.Run("the vector calls count the hybrid and the reranked vector search", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		for _, mode := range []string{modeHybrid, modeVector, modeVectorRerank, modeFTS} {
			require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "деплой", "", mode, time.Millisecond, 1, nil, nil, nil))
		}

		stats, err := r.QueryStats(ctx)
		require.NoError(t, err)
		require.Len(t, stats, 1)
		assert.Equal(t, int64(4), stats[0].Calls)
		assert.Equal(t, int64(3), stats[0].VectorCalls, "the hybrid, the vector and the reranked vector search asked the vectors")

		later := time.Now().Add(2 * time.Minute)
		_, err = r.FoldQueryLog(ctx, 1000, later)
		require.NoError(t, err)
		folded := summedUp(t, r)
		require.Len(t, folded, 1)
		assert.Equal(t, int64(4), folded[0].Calls)
		assert.Equal(t, int64(3), folded[0].VectorCalls, "the counters keep the count the tail had")
	})
	t.Run("the row keeps the hits of a search", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		keys := []string{"one/deploy.md", "one/rollback.md", "two/monitoring.md"}
		require.NoError(t, r.QueryLog(ctx, tokenTok, toolMemorySearch, "q", "bundle-id", modeVector, time.Millisecond, 3, nil, keys, nil))
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "none", "", modeFTS, time.Millisecond, 0, nil, nil, nil))

		queries, err := r.RecentQueries(ctx, 10)
		require.NoError(t, err)
		require.Len(t, queries, 2)
		assert.Equal(t, keys, queries[1].Hits, "the answer's keys, in its order")
		assert.Equal(t, tokenTok, queries[1].TokenID)
		assert.Equal(t, "bundle-id", queries[1].Bundle)
		assert.Nil(t, queries[0].Hits, "an empty answer makes no property")
		assert.Empty(t, queries[0].TokenID)
		assert.Empty(t, queries[0].Bundle)

		before, err := r.QueriesBefore(ctx, queries[0].ID+1, toolMemorySearch, "", 10)
		require.NoError(t, err)
		require.Len(t, before, 2)
		assert.Equal(t, keys, before[1].Hits)
		assert.Equal(t, tokenTok, before[1].TokenID)
		one, err := r.QueryByID(ctx, queries[1].ID)
		require.NoError(t, err)
		assert.Equal(t, keys, one.Hits)
		assert.Equal(t, "bundle-id", one.Bundle)
		one, err = r.QueryByID(ctx, queries[0].ID)
		require.NoError(t, err)
		assert.Nil(t, one.Hits)
	})
}

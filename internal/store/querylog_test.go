package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// A logged search is stored as written and listed newest first, by the
// node's own id — rows written within one millisecond keep their order — and
// the statistics aggregate per tool.
func TestQueryLogListsTheNewestAndCountsPerTool(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	none, err := r.QueryStats(ctx)
	require.NoError(t, err, "an empty log aggregates to nothing")
	assert.Empty(t, none)
	queries, err := r.RecentQueries(ctx, 5)
	require.NoError(t, err)
	assert.Empty(t, queries)

	score := float32(0.7)
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "как задеплоить", "", modeVector, 150*time.Millisecond, 3, &score, nil))
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "деплой", "", modeFTS, 20*time.Millisecond, 0, nil, nil))
	require.NoError(t, r.QueryLog(ctx, tokenTok, toolAdminSearch, "x y", "bundle-id", modeVectorRerank, 5*time.Millisecond, 1, nil, nil))

	queries, err = r.RecentQueries(ctx, 10)
	require.NoError(t, err)
	require.Len(t, queries, 3)
	assert.Equal(t, QueryLogEntry{ID: queries[0].ID, Tool: toolAdminSearch, Query: "x y", Mode: modeVectorRerank, LatencyMs: 5, Results: 1, CreatedAt: queries[0].CreatedAt, TokenID: tokenTok, Bundle: "bundle-id"}, queries[0], "newest first")
	assert.Nil(t, queries[0].TopScore)
	assert.Equal(t, QueryLogEntry{ID: queries[2].ID, Tool: toolMemorySearch, Query: "как задеплоить", Mode: modeVector, LatencyMs: 150, Results: 3,
		TopScore: &score, CreatedAt: queries[2].CreatedAt}, queries[2], "as written, the score kept")
	assert.Equal(t, "деплой", queries[1].Query)
	assert.Nil(t, queries[1].TopScore)
	assert.Greater(t, queries[0].ID, queries[2].ID, "the node's own id: unique where a millisecond ties")
	assert.False(t, queries[0].CreatedAt.Before(queries[2].CreatedAt), "the server's clock, one way")
	row, found, err := r.One(ctx, helixdb.LabelQueryLog, "tool", toolAdminSearch, "$id", "nid", "token_id", "bundle")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, row.Int64("$id"), row.Int64("nid"), "nid is the node's own id")
	assert.Equal(t, tokenTok, row.Str("token_id"))
	assert.Equal(t, "bundle-id", row.Str("bundle"))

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
	assert.Equal(t, QueryStats{Tool: toolAdminSearch, Calls: 1, VectorCalls: 0, AvgLatencyMs: 5, AvgResults: 1, LastUsedAt: stats[0].LastUsedAt}, stats[0],
		"vector+rerank is not the vector mode")
	require.NotNil(t, stats[0].LastUsedAt)
	assert.Equal(t, QueryStats{Tool: toolMemorySearch, Calls: 2, VectorCalls: 1, AvgLatencyMs: 85, AvgResults: 1.5, LastUsedAt: stats[1].LastUsedAt}, stats[1])

	// A pass may write its rows without waiting for the write-ahead log.
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "ещё", "", modeFTS, 0, 0, nil, nil, Unawaited()))
	queries, err = r.RecentQueries(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, queries, 4)
}

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// The statistics of Stats answer what the log holds before anything is folded (the tail is the
// whole log), after the service's own fold, and after a page that landed already. Seven rows of two
// tools, as the store's fold test writes them.
func TestStatsKeepTheQueryStatisticsTrue(t *testing.T) {
	svc, repo := newService(t, embedtest.NewFake(store.VectorDim))
	ctx := t.Context()
	want := []store.QueryStats{
		{Tool: toolAdminSearch, Calls: 2, VectorCalls: 1, AvgLatencyMs: 6.5, AvgResults: 1}, // its vector+rerank row asked the vectors
		{Tool: toolMemorySearch, Calls: 5, VectorCalls: 3, AvgLatencyMs: 50, AvgResults: 2.8},
	}
	for _, e := range []struct {
		tool, mode string
		latency    time.Duration
		results    int
	}{
		{toolMemorySearch, ModeVector, 150 * time.Millisecond, 3},
		{toolMemorySearch, ftsMode, 20 * time.Millisecond, 0},
		{toolAdminSearch, modeVectorRerank, 5 * time.Millisecond, 1},
		{toolMemorySearch, ModeVector, 10 * time.Millisecond, 2},
		{toolMemorySearch, ftsMode, 30 * time.Millisecond, 4},
		{toolAdminSearch, ftsMode, 8 * time.Millisecond, 1},
		{toolMemorySearch, ModeVector, 40 * time.Millisecond, 5},
	} {
		require.NoError(t, repo.QueryLog(ctx, "", e.tool, "q", "", e.mode, e.latency, e.results, nil, nil, nil))
	}
	withoutTime := func(st *Stats) []store.QueryStats {
		out := make([]store.QueryStats, len(st.Queries))
		for i, q := range st.Queries {
			out[i] = q
			out[i].LastUsedAt = nil
		}
		return out
	}
	agrees := func(step string) {
		t.Helper()
		st, err := svc.Stats(ctx)
		require.NoError(t, err)
		assert.Equal(t, want, withoutTime(st), step)
		require.NotEmpty(t, st.Queries)
		assert.NotNil(t, st.Queries[0].LastUsedAt, step)
	}

	agrees("nothing folded: Stats reads the whole log as the tail")

	// Rows just written are within the grace: the service's fold takes nothing — on the clock of now,
	// by either path — and Stats is unchanged.
	svc.queryLog.foldQueryLogAt(ctx, time.Now())
	n, err := svc.FoldQueryLog(ctx, 100)
	require.NoError(t, err)
	assert.Zero(t, n, "rows within the grace stay for the next page")
	agrees("within the grace nothing is folded")

	// A clock past the grace: the fold Stats runs takes every row in pages
	// of statsFoldRows (fewer than a page here), and Stats answers the same
	// from the counters.
	svc.queryLog.foldQueryLogAt(ctx, time.Now().Add(time.Hour))
	agrees("everything folded: Stats reads the counters")

	// The page landed: the fold again takes nothing.
	svc.queryLog.foldQueryLogAt(ctx, time.Now().Add(time.Hour))
	agrees("a log folded whole gives the fold nothing")

	// A row written after the fold is the tail: counted by the next Stats.
	require.NoError(t, repo.QueryLog(ctx, "", toolAdminSearch, "q", "", ftsMode, 3*time.Millisecond, 0, nil, nil, nil))
	st, err := svc.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, []store.QueryStats{
		{Tool: toolAdminSearch, Calls: 3, VectorCalls: 1, AvgLatencyMs: float64(16) / 3, AvgResults: float64(2) / 3},
		want[1],
	}, withoutTime(st), "a row after the fold is the tail")
}

// queryLogRows is the log the service's tests of the query log write:
// seven rows of two tools, as the store's fold test writes them.
var queryLogRows = []struct {
	tool, mode string
	latency    time.Duration
	results    int
}{
	{toolMemorySearch, ModeVector, 150 * time.Millisecond, 3},
	{toolMemorySearch, ftsMode, 20 * time.Millisecond, 0},
	{toolAdminSearch, modeVectorRerank, 5 * time.Millisecond, 1},
	{toolMemorySearch, ModeVector, 10 * time.Millisecond, 2},
	{toolMemorySearch, ftsMode, 30 * time.Millisecond, 4},
	{toolAdminSearch, ftsMode, 8 * time.Millisecond, 1},
	{toolMemorySearch, ModeVector, 40 * time.Millisecond, 5},
}

// The janitor's retention through the service: the rows a fold counted are deleted by a pass, the
// listing no longer has them, and the statistics of Stats do not move. A row no fold counted stays.
func TestPruneQueryLogKeepsTheStatisticsOfStats(t *testing.T) {
	svc, repo := newService(t, embedtest.NewFake(store.VectorDim))
	ctx := t.Context()
	later := time.Now().Add(time.Hour)
	for _, e := range queryLogRows {
		require.NoError(t, repo.QueryLog(ctx, "", e.tool, "q", "", e.mode, e.latency, e.results, nil, nil, nil))
	}
	withoutTime := func(st *Stats) []store.QueryStats {
		out := make([]store.QueryStats, len(st.Queries))
		for i, q := range st.Queries {
			out[i] = q
			out[i].LastUsedAt = nil
		}
		return out
	}
	agrees := func(step string, calls int64) {
		t.Helper()
		want := []store.QueryStats{
			{Tool: toolAdminSearch, Calls: 2, VectorCalls: 1, AvgLatencyMs: 6.5, AvgResults: 1},
			{Tool: toolMemorySearch, Calls: calls, VectorCalls: 3, AvgLatencyMs: float64(250+(calls-5)*7) / float64(calls), AvgResults: float64(14+calls-5) / float64(calls)},
		}
		st, err := svc.Stats(ctx)
		require.NoError(t, err)
		assert.Equal(t, want, withoutTime(st), step)
	}
	agrees("nothing folded: the whole log is the tail", 5)

	// Nothing folded: the retention deletes nothing.
	n, err := svc.PruneQueryLog(ctx, later)
	require.NoError(t, err)
	assert.Zero(t, n, "a log never folded keeps every row")

	// Folded on a clock past the grace; a row written after the fold is not
	// the retention's yet.
	for range 10 {
		k, err := repo.FoldQueryLog(ctx, 3, later)
		require.NoError(t, err)
		if k == 0 {
			break
		}
	}
	require.NoError(t, repo.QueryLog(ctx, "", toolMemorySearch, "q", "", ftsMode, 7*time.Millisecond, 1, nil, nil, nil))
	n, err = svc.PruneQueryLog(ctx, later)
	require.NoError(t, err)
	assert.Equal(t, 7, n, "the seven folded rows; the eighth is not folded")
	entries, err := svc.RecentQueries(ctx, 100)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, 7, entries[0].LatencyMs)
	agrees("the folded rows deleted: Stats reads the counters, the eighth is the tail", 6)

	n, err = svc.PruneQueryLog(ctx, later)
	require.NoError(t, err)
	assert.Zero(t, n, "nothing more is the retention's")
}

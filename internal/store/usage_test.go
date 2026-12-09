package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/usage"
)

var _ usage.Sink = (*Repo)(nil)

func delta(day string, calls int64) usage.Delta {
	return usage.Delta{Day: day, Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: calls, Texts: calls * 2}
}

// A row is looked up by its key and grown in the request; absent, it is made with the delta. Nothing else is written:
// no counter, no audit row.
func TestGrowUsageMakesARowAndGrowsIt(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	require.NoError(t, r.GrowUsage(ctx, nil, Unawaited()))
	require.NoError(t, r.GrowUsage(ctx, []usage.Delta{delta("2026-01-05", 3)}, Unawaited()))
	require.NoError(t, r.GrowUsage(ctx, []usage.Delta{
		{Day: "2026-01-05", Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: 2, Errors: 1, Texts: 4, Tokens: 9, NoUsage: 1},
		{Day: "2026-01-05", Role: "rerank", Kind: "search", Model: "r", Host: "stub:2", Calls: 1, Texts: 3, Tokens: 7},
	}, Unawaited()))

	rows, err := r.UsageRows(ctx, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 100)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, UsageRow{Day: "2026-01-05", Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1",
		Calls: 5, Errors: 1, Texts: 10, Tokens: 9, NoUsage: 1}, rows[0])
	assert.Equal(t, UsageRow{Day: "2026-01-05", Role: "rerank", Kind: "search", Model: "r", Host: "stub:2",
		Calls: 1, Texts: 3, Tokens: 7}, rows[1])
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelUsage))
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelAudit), "the row is no audit row")
	head, err := r.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(0), head, "the row grows no counter: the change feed never shows it")
}

// Two writers growing one row at once, many times, leave the sum of their deltas: a conflicting request is sent
// again whole or not at all. The writers are two requests in flight together, one per goroutine, released as one
// every round by a barrier.
func TestTwoWritersGrowingOneRowLeaveTheSum(t *testing.T) {
	r := newRepo(t)
	const writers, rounds = 2, 60
	for range rounds {
		start := make(chan struct{})
		done := make(chan error, writers)
		for range writers {
			go func() {
				<-start
				done <- r.GrowUsage(t.Context(), []usage.Delta{delta("2026-02-01", 1)}, Unawaited())
			}()
		}
		close(start)
		for range writers {
			require.NoError(t, <-done)
		}
	}
	rows, err := r.UsageRows(t.Context(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 100)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, int64(writers*rounds), rows[0].Calls, "the sum of the two writers' deltas")
	assert.Equal(t, int64(2*writers*rounds), rows[0].Texts)
	assert.Equal(t, int64(1), countNodes(t.Context(), t, r, helixdb.LabelUsage))
	stats := r.Resends()
	assert.Equal(t, int64(writers*rounds), stats.Writes)
	// The resends are read, never assumed: a run that met no conflict is not a failure of the sum.
	t.Logf("usage rows under two writers: writes %d, resends %d, exhausted %d", stats.Writes, stats.Resends, stats.Exhausted)
}

// The read answers the days asked — from `since` on, the newest first — and no other; limit cuts it.
func TestUsageRowsAnswersTheDaysAskedAndNoOther(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	for _, day := range []string{"2026-01-01", "2026-01-05", "2026-01-09"} {
		require.NoError(t, r.GrowUsage(ctx, []usage.Delta{delta(day, 1)}, Unawaited()))
	}
	since := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	rows, err := r.UsageRows(ctx, since, 100)
	require.NoError(t, err)
	days := make([]string, len(rows))
	for i := range rows {
		days[i] = rows[i].Day
	}
	assert.Equal(t, []string{"2026-01-09", "2026-01-05"}, days)
	rows, err = r.UsageRows(ctx, since, 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "2026-01-09", rows[0].Day)
	rows, err = r.UsageRows(ctx, since, 0)
	require.NoError(t, err)
	assert.Empty(t, rows)
}

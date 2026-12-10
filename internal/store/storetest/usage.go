package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/usage"
)

// delta is one day's use of a provider, as the meter reports it.
func delta(day string, calls int64) usage.Delta {
	return usage.Delta{Day: day, Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: calls, Texts: calls * 2}
}

// Usage is the suite of the usage rows, through the store.
func Usage(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("a row is made with the delta and grown in the request", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		require.NoError(t, r.GrowUsage(ctx, nil, store.Unawaited()))
		require.NoError(t, r.GrowUsage(ctx, []usage.Delta{delta("2026-01-05", 3)}, store.Unawaited()))
		require.NoError(t, r.GrowUsage(ctx, []usage.Delta{
			{Day: "2026-01-05", Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: 2, Errors: 1, Texts: 4, Tokens: 9, NoUsage: 1},
			{Day: "2026-01-05", Role: "rerank", Kind: "search", Model: "r", Host: "stub:2", Calls: 1, Texts: 3, Tokens: 7},
		}, store.Unawaited()))

		rows, err := r.UsageRows(ctx, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 100)
		require.NoError(t, err)
		require.Len(t, rows, 2)
		assert.Equal(t, store.UsageRow{Day: "2026-01-05", Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1",
			Calls: 5, Errors: 1, Texts: 10, Tokens: 9, NoUsage: 1}, rows[0])
		assert.Equal(t, store.UsageRow{Day: "2026-01-05", Role: "rerank", Kind: "search", Model: "r", Host: "stub:2",
			Calls: 1, Texts: 3, Tokens: 7}, rows[1])
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(0), head, "the row grows no counter: the change feed never shows it")
	})
	t.Run("two writers growing one row leave the sum", func(t *testing.T) {
		r := newStore(t)
		const writers, rounds = 2, 60
		for range rounds {
			start := make(chan struct{})
			done := make(chan error, writers)
			for range writers {
				go func() {
					<-start
					done <- r.GrowUsage(t.Context(), []usage.Delta{delta("2026-02-01", 1)}, store.Unawaited())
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
		// The resends are read, never assumed: a store may send a conflicting request again and count it, and
		// one whose statement is awaited once counts none. The sum is the promise, on both.
		stats := r.Resends()
		t.Logf("usage rows under two writers: writes %d, resends %d, exhausted %d", stats.Writes, stats.Resends, stats.Exhausted)
	})
	t.Run("the read answers the days asked and no other", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		for _, day := range []string{"2026-01-01", "2026-01-05", "2026-01-09"} {
			require.NoError(t, r.GrowUsage(ctx, []usage.Delta{delta(day, 1)}, store.Unawaited()))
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
	})
}

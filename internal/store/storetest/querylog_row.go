package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// QueryLogRow is the suite of the query log's row: what it keeps of a search's hits, and that it is a row of the
// query log alone.
func QueryLogRow(t *testing.T, newStore Factory) {
	t.Helper()

	// A logged search is a row of the query log alone: no number of the change feed is spent on it, and no
	// audit row is written.
	t.Run("a logged search writes no audit row", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		before, err := r.AuditHead(ctx)
		require.NoError(t, err)
		logSearches(t, r, 3)
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, before, head, "the feed's number did not move")
		entries, err := r.AuditAfter(ctx, 0, 100)
		require.NoError(t, err)
		assert.Empty(t, entries, "no row in the log")
	})

	// A row keeps the first store.QueryLogHits of the keys a search found, an empty one left out: the ninth is
	// not kept.
	t.Run("a row keeps the first eight hit keys", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		keys := []string{"a/1", "a/2", "a/3", "a/4", "a/5", "a/6", "a/7", "a/8", "a/9"}
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "search", "", modeVector, time.Millisecond, 9, nil, append([]string{"", ""}, keys...), nil))
		entries, err := r.RecentQueries(ctx, 1)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, 9, entries[0].Results, "the count is the search's own")
		assert.Equal(t, keys[:store.QueryLogHits], entries[0].Hits)
	})
}

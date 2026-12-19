package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A logged search's record never stands ahead of the clock read after its write. The column keeps a millisecond
// and the server rounds a time it stores: a record could name the half-millisecond after the search, and a window
// ending between the two — the trends' ends at the clock of the process that asked — left the row in neither of
// its weeks. The row is stamped at the start of its millisecond: at or before the search, never after it. The
// property holds however slow the machine is — a slower write only has the clock read later —, and a rounded
// record fails it inside these rows.
func TestALoggedSearchIsNeverRecordedAfterTheClockReadAfterItsWrite(t *testing.T) {
	s, _ := recordsStore(t)
	ctx := t.Context()
	const rows = 100
	for i := range rows {
		require.NoError(t, s.QueryLog(ctx, "", "memory_search", "a search", "", "hybrid", time.Millisecond, 0, nil, nil, nil))
		after := time.Now()
		newest, err := s.RecentQueries(ctx, 1)
		require.NoError(t, err)
		require.Len(t, newest, 1)
		require.False(t, newest[0].CreatedAt.After(after), "row %d: recorded at %s, the clock read after its write at %s",
			i+1, newest[0].CreatedAt.Format(time.RFC3339Nano), after.Format(time.RFC3339Nano))
	}
}

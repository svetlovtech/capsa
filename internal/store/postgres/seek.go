package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// The seek by a time: the cursor a time opens the feed at. The index audit_log_by_at serves it in one statement,
// and the answer is exact after a step of the clock — the smallest number among the rows at or after the time,
// whatever order the times came in.

// seekSQL is the seek: every audit row is searched, the hidden ones among them, and the smallest number is
// answered. No row at or after the time answers NULL, which is no row.
const seekSQL = `SELECT min(seq) FROM audit_log WHERE at >= $1`

// FirstChangeSince answers the smallest seq of the audit log whose row is at or after at — the cursor a time
// opens the feed at: `Changes` from `seq - 1` shows every change from that time on. ok is false when no row is
// at or after the time; a time before the first row answers the first row's seq, and the first row is the
// first change's.
func (s *Store) FirstChangeSince(ctx context.Context, at time.Time) (seq int64, ok bool, err error) {
	var first sql.NullInt64
	if err := s.db.QueryRowContext(ctx, seekSQL, at).Scan(&first); err != nil {
		return 0, false, fmt.Errorf("seek audit: %w", mapErr(err))
	}
	return first.Int64, first.Valid, nil
}

package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A base's move into a database of its own carries the marks of its review — the mark as it stood — and the home
// holds none of them after it: the standing list is read from the base's database then.
func TestAMoveCarriesTheReviewMarks(t *testing.T) {
	s, homeDB, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	b := &store.Bundle{ID: "b1", Slug: "one"}
	// The note x was written before its source y: by its link, x is a candidate of source_changed.
	_, err := homeDB.ExecContext(ctx, `UPDATE concepts SET updated_at = updated_at - interval '1 hour' WHERE id = 7`)
	require.NoError(t, err)
	sources := []store.ReviewSource{{Path: "y", Version: 1}}
	at := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	require.NoError(t, s.SetReviewMark(ctx, &store.ReviewMark{BundleID: b.ID, Path: "x", Version: 3, Mark: store.ReviewMarkDismissed,
		Digest: store.ReviewDigest(sources), MarkedBy: "admin:ada", MarkedAt: at}, store.AuditRow{Actor: "admin:ada", Action: store.ActionReviewSeen}))

	moved, err := s.MigrateBase(ctx, b, dsn, open, store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), moved.Rows["review_marks"], "the move counts the mark among the rows it carried")

	var left int
	require.NoError(t, homeDB.QueryRowContext(ctx, `SELECT count(*) FROM review_marks`).Scan(&left))
	assert.Zero(t, left, "the home holds the mark no more")

	base, err := open(ctx, name)
	require.NoError(t, err)
	rows, counts, err := base.ReviewMarkedStanding(ctx, b.ID, "", 10)
	require.NoError(t, err)
	require.Len(t, rows, 1, "the mark stands in the base's database, for the revisions it was left on")
	assert.Equal(t, "x", rows[0].Path)
	assert.Equal(t, sources, rows[0].Sources)
	assert.Equal(t, store.ReviewMarkDismissed, rows[0].Mark)
	assert.Equal(t, "admin:ada", rows[0].MarkedBy)
	assert.True(t, at.Equal(rows[0].MarkedAt))
	assert.Equal(t, store.ReviewCounts{Open: 0, Standing: 1}, counts)
}

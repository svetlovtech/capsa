package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A note by the holder renews the lease from the clock as its statement runs, never from its transaction's start.
// The note's transaction is held at the registry's row — as a move holds it — and the holder's renewal, the
// statement a renewal is made with, commits meanwhile on a connection of the test's own: its end stands on a later
// start, and the note's end does not move under it. From its transaction's start the note answered the earlier end.
func TestANotesRenewalReadsTheClockAsItRuns(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	task, err := s.UpsertConceptIn(ctx, &store.Concept{
		BundleID: b.ID, Path: "a", Type: "Task", Title: "a", Status: "open",
		Frontmatter: []byte("---\ntype: Task\n---\n"), Body: "open", Content: "---\ntype: Task\n---\nopen", ContentHash: "a:open",
	}, b, "writer", store.WriteOptions{})
	require.NoError(t, err)
	_, ok, err := s.ClaimTaskRowBy(ctx, task.ID, "tok1", store.Claimant{Holder: "holder-1", Session: "session-1"}, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)

	// The registry's row FOR UPDATE: the note's transaction begins there and waits, before the note is written.
	held, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = held.Rollback() })
	var named *string
	require.NoError(t, held.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = $1 FOR UPDATE`, b.ID).Scan(&named))

	type answer struct {
		lease   store.TaskLease
		renewed bool
		err     error
	}
	done := make(chan answer, 1)
	go func() {
		_, lease, renewed, err := s.AddTaskNote(ctx, task.ID, "tok1", "stopped at step 3", time.Minute, store.AuditRow{TokenID: "tok1", Actor: "agent"}, b, "a")
		done <- answer{lease, renewed, err}
	}()
	waitForWaiters(t, db, 1)
	// The two starts are to differ by more than the milliseconds the columns keep.
	time.Sleep(10 * time.Millisecond)

	var (
		id int64
		l  leaseRow
	)
	require.NoError(t, db.QueryRowContext(ctx, renewOne, task.ID, "tok1", time.Minute.Milliseconds()).Scan(l.scan(&id)...))
	stood := l.lease(id, true).LeaseUntil
	require.NoError(t, held.Rollback())

	got := <-done
	require.NoError(t, got.err)
	require.True(t, got.renewed, "the holder's note renews its live lease")
	assert.False(t, got.lease.LeaseUntil.Before(stood), "the note's end %s does not move under the renewal's %s", got.lease.LeaseUntil, stood)
	var at time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&at))
	assert.False(t, got.lease.LeaseUntil.After(at.Add(time.Minute)), "to the clock as the statement ran, plus the lease")
}

package postgres

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// announceThird is the third the service passes for a lease of fifteen minutes: five minutes.
const announceThird = 300 * time.Second

// aClaimedTask stores one in_progress task and claims it for tok1: its lease is the janitor's candidate.
func aClaimedTask(t *testing.T, s *Store, b *store.Bundle) int64 {
	t.Helper()
	ctx := t.Context()
	made, err := s.UpsertConceptIn(ctx, &store.Concept{
		BundleID: b.ID, Path: "tasks/one", Type: "Task", Title: "one", Status: okf.TaskInProgress,
		Frontmatter: []byte("---\ntype: Task\n---\n"), Body: okf.TaskInProgress, Content: "---\ntype: Task\n---\nin_progress",
		ContentHash: "tasks/one:in_progress",
	}, b, "writer", store.WriteOptions{})
	require.NoError(t, err)
	got, ok, err := s.ClaimTaskRowBy(ctx, made.ID, "tok1", store.Claimant{Holder: "holder-1"}, time.Minute)
	require.NoError(t, err)
	require.True(t, ok, "the task is claimed")
	return got.ConceptID
}

// leaseSince moves a task's lease as the clock left it: claimedAgo since its start, untilIn to its end.
func leaseSince(t *testing.T, db *sql.DB, id int64, claimedAgo, untilIn time.Duration) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `UPDATE concepts SET lease_claimed_at = now() - $2::double precision * interval '1 second',
		lease_until = now() + $3::double precision * interval '1 second' WHERE id = $1`, id, claimedAgo.Seconds(), untilIn.Seconds())
	require.NoError(t, err)
}

// generation is a task's lease as its row stands: its end and its start.
func generation(t *testing.T, db *sql.DB, id int64) (until, claimed time.Time) {
	t.Helper()
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT lease_until, lease_claimed_at FROM concepts WHERE id = $1`, id).Scan(&until, &claimed))
	return until, claimed
}

// announcements counts the feed's rows task.lease_soon.
func announcements(t *testing.T, s *Store) int {
	t.Helper()
	entries, err := s.AuditAfter(t.Context(), 0, 100)
	require.NoError(t, err)
	n := 0
	for _, e := range entries {
		if e.Action == store.ActionTaskLeaseSoon {
			n++
		}
	}
	return n
}

// awaitRanOut waits until the server says the task's lease has run out. No interval is measured: the wait ends on
// a state the server reports, and only a server that answers nothing runs it out.
func awaitRanOut(t *testing.T, db *sql.DB, id int64) {
	t.Helper()
	ctx := t.Context()
	every := time.NewTicker(20 * time.Millisecond)
	defer every.Stop()
	for limit := 1000; limit > 0; limit-- {
		var ranOut bool
		require.NoError(t, db.QueryRowContext(ctx,
			`SELECT lease_until <= clock_timestamp() FROM concepts WHERE id = $1`, id).Scan(&ranOut))
		if ranOut {
			return
		}
		<-every.C
	}
	t.Fatal("the lease never ran out")
}

// The janitor's page is served by the index on the lease's end: its clock and its third are parameters, so the
// leases ending outside the third are not examined, whatever their number. The planner chooses by the table's size,
// so the table is given one.
func TestTheAnnouncementsPageIsServedByTheIndexOnTheLeasesEnd(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	// Twenty thousand leases a thousand seconds to six hours away, and twenty inside the third.
	_, err = db.ExecContext(ctx, `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data,
		created_at, updated_at, lease_token, lease_holder, lease_claimed_at, lease_until)
		SELECT $1, 'tasks/' || i, 'kb/tasks/' || i, 'Task', 'in_progress', 1, 'tasks/' || i, '{}'::jsonb, now()::timestamptz, now(),
			'tok', 'holder', now() - interval '900 seconds',
			now() + make_interval(secs => CASE WHEN i % 1000 = 0 THEN 290 - i / 1000 ELSE 1000 + i END)
		FROM generate_series(1, 20000) AS i`, b.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ANALYZE concepts`)
	require.NoError(t, err)

	plan := planOf(t, db, announceColumns, 10, time.Now().UTC(), announceThird.Seconds())
	t.Logf("the page's plan:\n%s", plan)
	assert.Contains(t, plan, "Index Scan using tasks_by_lease_end on concepts c", "the index on the lease's end serves the page")
	assert.Contains(t, plan, "Presorted Key: c.lease_until", "the index brings the page in its own order: it stops at its limit")
	assert.NotContains(t, plan, "Seq Scan on concepts c", "the table is not walked")
}

// A lease another transaction holds is not announced while it is held, and one that runs out while it is held is
// not announced at all. The page locks the rows it answers and skips a locked one, so the guarded statement never
// waits for a lock — the wait in which a lease ran out unjudged, a statement that waited for a lock held and
// released without a write going on with the clock it had read before the wait. One connection holds the row by
// hand and writes nothing; the store's pass runs on another. No interval is measured: the lease's running out is
// a state the server reports, and a pass that waited for the lock would end on the server's own timeout.
func TestALeaseAnotherTransactionHoldsIsNotAnnouncedWhileItIsHeld(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", nil)
	require.NoError(t, err)
	id := aClaimedTask(t, s, b)
	// The lease's last two seconds: inside its last third, and about to run out.
	leaseSince(t, db, id, 800*time.Second, 2*time.Second)
	locksTimeOut(t, db)
	audit := store.AuditRow{Actor: "janitor"}

	// The blocker: a transaction of another connection holds the row's lock and writes nothing.
	blocker, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	var locked int64
	require.NoError(t, blocker.QueryRowContext(ctx, `SELECT id FROM concepts WHERE id = $1 FOR UPDATE`, id).Scan(&locked))

	announced, err := s.AnnounceTaskLeases(ctx, 10, announceThird, audit)
	require.NoError(t, err)
	assert.Empty(t, announced, "a lease another transaction holds is skipped this pass")
	lease, has, err := s.GetTaskLease(ctx, id)
	require.NoError(t, err)
	require.True(t, has)
	assert.False(t, lease.Announced, "no stamp while the row is held")
	assert.Zero(t, announcements(t, s), "no row of the feed")

	// The lease runs out while the blocker stands; the blocker releases without a write.
	awaitRanOut(t, db, id)
	require.NoError(t, blocker.Commit())

	announced, err = s.AnnounceTaskLeases(ctx, 10, announceThird, audit)
	require.NoError(t, err)
	assert.Empty(t, announced, "a lease that ran out while its row was held is not announced")
	lease, has, err = s.GetTaskLease(ctx, id)
	require.NoError(t, err)
	require.True(t, has, "the lease ran out and is the janitor's to release, not this pass's")
	assert.False(t, lease.Announced)
	assert.Zero(t, announcements(t, s), "still no row of the feed")
}

// A lease skipped while another transaction held it is announced at the next pass once the row is free: nothing of
// it was written, and its third is still its own.
func TestALeaseSkippedWhileHeldIsAnnouncedAtTheNextPass(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", nil)
	require.NoError(t, err)
	id := aClaimedTask(t, s, b)
	// Sixty seconds' length, twenty standing: inside the lease's own third and the setting's.
	leaseSince(t, db, id, 40*time.Second, 20*time.Second)
	locksTimeOut(t, db)
	audit := store.AuditRow{Actor: "janitor"}

	blocker, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	var locked int64
	require.NoError(t, blocker.QueryRowContext(ctx, `SELECT id FROM concepts WHERE id = $1 FOR UPDATE`, id).Scan(&locked))

	announced, err := s.AnnounceTaskLeases(ctx, 10, announceThird, audit)
	require.NoError(t, err)
	assert.Empty(t, announced, "skipped while the row is held")
	require.NoError(t, blocker.Commit())

	announced, err = s.AnnounceTaskLeases(ctx, 10, announceThird, audit)
	require.NoError(t, err)
	require.Len(t, announced, 1, "taken the next pass")
	assert.Equal(t, id, announced[0].ConceptID)
	assert.Equal(t, "holder-1", announced[0].Holder)
	assert.Equal(t, int64(20), announced[0].Third, "the lease's own third, the less the row showed")
	assert.LessOrEqual(t, announced[0].SecondsLeft, int64(20))
	assert.Equal(t, 1, announcements(t, s))
}

// The guarded statement names the lease the page read by its generation, not by its token alone: a lease released
// and taken again by the same token is another lease. The statement is asked by hand with the old lease's end and
// start — what a page read before the handoff — and writes nothing; with the lease's own it stamps.
func TestAnAnnouncementNamesTheLeaseByItsGeneration(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", nil)
	require.NoError(t, err)
	id := aClaimedTask(t, s, b)
	oldUntil, oldClaimed := generation(t, db, id)

	// Released and taken again by the same token, in its last third: sixty seconds' length, twenty standing.
	ok, err := s.ReleaseTaskLease(ctx, b.ID, id, "tok1")
	require.NoError(t, err)
	require.True(t, ok)
	_, ok, err = s.ClaimTaskRowBy(ctx, id, "tok1", store.Claimant{Holder: "holder-2"}, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	leaseSince(t, db, id, 40*time.Second, 20*time.Second)
	until, claimed := generation(t, db, id)

	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	var (
		gotUntil    time.Time
		left, bound int64
	)
	third := (20 * time.Second).Seconds()
	err = tx.QueryRowContext(ctx, announceOne, id, "tok1", third, oldUntil, oldClaimed).Scan(&gotUntil, &left, &bound)
	require.ErrorIs(t, err, sql.ErrNoRows, "the old lease's generation, the same token: the statement writes nothing")
	err = tx.QueryRowContext(ctx, announceOne, id, "tok1", third, until, claimed).Scan(&gotUntil, &left, &bound)
	require.NoError(t, err, "the lease's own generation")
	assert.True(t, gotUntil.Equal(until), "the row names the lease the page read")
	assert.Equal(t, int64(20), bound)
	assert.LessOrEqual(t, left, int64(20))
}

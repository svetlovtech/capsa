package postgres_test

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// seedTask stores a task through the one write, with the links its write makes.
func seedTask(t *testing.T, r store.Store, b *store.Bundle, path, status string, links ...store.LinkInput) store.UpsertConceptResult {
	t.Helper()
	res, err := r.UpsertConceptIn(t.Context(), &store.Concept{
		BundleID: b.ID, Path: path, Type: "Task", Title: path, Status: status,
		Frontmatter: []byte("---\ntype: Task\n---\n"), Body: status, Content: "---\ntype: Task\n---\n" + status,
		ContentHash: path + ":" + status,
	}, b, "writer", store.WriteOptions{Links: links})
	require.NoError(t, err)
	return res
}

func claimant(holder string) store.Claimant {
	return store.Claimant{Holder: holder, Session: "session-1"}
}

func rankOfTheTask(t *testing.T, r store.Store) *int64 {
	t.Helper()
	tasks, err := r.ListConceptsByType(t.Context(), "kb", "Task", store.TypedQuery{})
	require.NoError(t, err)
	for i := range tasks {
		if tasks[i].Path == "a" {
			return tasks[i].Rank
		}
	}
	t.Fatal("no task a")
	return nil
}

// A claim is one statement: exactly one caller takes the task, the lease is the server's clock's, and the renewal
// and the release are the holder's alone.
func TestTaskClaimHoldsTheLease(t *testing.T) {
	r := newEmptyStore(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	task := seedTask(t, r, b, "a", "open")

	got, ok, err := r.ClaimTaskRowBy(ctx, task.ID, "tok1", claimant("holder-1"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, task.ID, got.ConceptID)
	assert.Equal(t, "a", got.Path)
	assert.Equal(t, task.Version, got.Version)
	assert.Equal(t, "tok1", got.TokenID)
	assert.Equal(t, "holder-1", got.Holder)
	assert.Equal(t, "session-1", got.Session)
	assert.Empty(t, got.Harness, "an identifier the source did not name is absent")
	assert.True(t, got.Live)
	assert.Equal(t, time.Minute, got.LeaseUntil.Sub(got.ClaimedAt), "the lease, both from the one statement")
	assert.Empty(t, got.Notes)

	_, ok, err = r.ClaimTaskRowBy(ctx, task.ID, "tok2", claimant("holder-2"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "a live lease refuses a claim")

	_, ok, err = r.RenewTaskLease(ctx, b.ID, task.ID, "tok2", time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "another token renews nothing")
	renewed, ok, err := r.RenewTaskLease(ctx, b.ID, task.ID, "tok1", 2*time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, renewed.LeaseUntil.After(got.LeaseUntil), "the holder's renewal extends the lease")

	ok, err = r.ReleaseTaskLease(ctx, b.ID, task.ID, "tok2")
	require.NoError(t, err)
	assert.False(t, ok, "another token releases nothing")
	ok, err = r.ReleaseTaskLease(ctx, b.ID, task.ID, "tok1")
	require.NoError(t, err)
	assert.True(t, ok)
	_, ok, err = r.GetTaskLease(ctx, task.ID)
	require.NoError(t, err)
	assert.False(t, ok, "released: no lease")

	// A lease of zero has run out at once: it is read, not live, and anybody claims over it.
	_, ok, err = r.ClaimTaskRowBy(ctx, task.ID, "tok3", claimant("holder-3"), 0)
	require.NoError(t, err)
	require.True(t, ok)
	lease, ok, err := r.GetTaskLease(ctx, task.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, lease.Live)
	assert.Equal(t, "holder-3", lease.Holder, "a ran-out lease names its holder until it is cleared")
	_, ok, err = r.ClaimTaskRowBy(ctx, task.ID, "tok4", claimant("holder-4"), time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "a ran-out lease is taken over")

	leases, err := r.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, leases, 1)
	assert.Equal(t, "tok4", leases[0].TokenID)
	assert.True(t, leases[0].Live)
}

// What a claim refuses, and that it refuses it before anything is sent.
func TestTaskClaimRefusals(t *testing.T) {
	r := newEmptyStore(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	task := seedTask(t, r, b, "a", "open")
	other, err := r.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: "n", Type: "Note", Status: "stable", Content: "c", ContentHash: "h"},
		b, "writer", store.WriteOptions{})
	require.NoError(t, err)

	_, ok, err := r.ClaimTaskRowBy(ctx, other.ID, "tok1", claimant("h"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "a concept that is not a task")
	_, ok, err = r.ClaimTaskRowBy(ctx, 987654321, "tok1", claimant("h"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "an unknown id")

	_, _, err = r.ClaimTaskRowBy(ctx, task.ID, "tok1", store.Claimant{Holder: "h", Machine: "not an identifier"}, time.Minute)
	require.ErrorIs(t, err, store.ErrBadClaimant)
	_, ok, err = r.GetTaskLease(ctx, task.ID)
	require.NoError(t, err)
	assert.False(t, ok, "a refused claim wrote no lease")
	_, _, err = r.ClaimNextReadyTaskIn(ctx, b, "", "", "tok1", store.Claimant{Holder: "h", Harness: "bad harness"}, time.Minute)
	require.ErrorIs(t, err, store.ErrBadClaimant)

	// A task whose status is not one a claim takes: cancelled.
	done := seedTask(t, r, b, "d", "cancelled")
	_, ok, err = r.ClaimTaskRowBy(ctx, done.ID, "tok1", claimant("h"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok)
}

// The janitor returns the in_progress tasks whose lease ran out or that have none, lowest id first and at most the
// limit; a live lease is left alone.
func TestTaskJanitorReturnsWhatRanOut(t *testing.T) {
	r := newEmptyStore(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)

	zombie := seedTask(t, r, b, "z", "in_progress")
	stale, err := r.ExpireTaskLeases(ctx, 10)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	assert.Equal(t, zombie.ID, stale[0].ConceptID)
	assert.Equal(t, b.ID, stale[0].BundleID)
	assert.Equal(t, "kb", stale[0].Slug)
	assert.Equal(t, "z", stale[0].Path)
	assert.Empty(t, stale[0].Holder, "there was no lease to name a holder")
	stale, err = r.ExpireTaskLeases(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, stale, 1, "a task without a lease is returned by every replica that reads it")

	// A ran-out lease on an open task is cleared and not returned.
	ran := seedTask(t, r, b, "r", "open")
	_, ok, err := r.ClaimTaskRowBy(ctx, ran.ID, "tok1", claimant("holder-r"), 0)
	require.NoError(t, err)
	require.True(t, ok)
	stale, err = r.ExpireTaskLeases(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, stale, 1)
	_, ok, err = r.GetTaskLease(ctx, ran.ID)
	require.NoError(t, err)
	assert.False(t, ok, "cleared")

	// An in_progress task whose lease ran out loses it and is returned with its holder.
	prog := seedTask(t, r, b, "p", "in_progress")
	_, ok, err = r.ClaimTaskRowBy(ctx, prog.ID, "tok1", claimant("holder-p"), 0)
	require.NoError(t, err)
	require.True(t, ok)
	stale, err = r.ExpireTaskLeases(ctx, 10)
	require.NoError(t, err)
	require.Len(t, stale, 2)
	assert.Equal(t, zombie.ID, stale[0].ConceptID, "lowest id first")
	assert.Equal(t, prog.ID, stale[1].ConceptID)
	assert.Equal(t, "holder-p", stale[1].Holder)
	_, ok, err = r.GetTaskLease(ctx, prog.ID)
	require.NoError(t, err)
	assert.False(t, ok, "cleared")

	stale, err = r.ExpireTaskLeases(ctx, 1)
	require.NoError(t, err)
	assert.Len(t, stale, 1, "at most limit a call")
	stale, err = r.ExpireTaskLeases(ctx, 0)
	require.NoError(t, err)
	assert.Empty(t, stale)

	// A live lease is left alone: the zombie alone is returned.
	_, ok, err = r.ClaimTaskRowBy(ctx, prog.ID, "tok1", claimant("holder-p"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	stale, err = r.ExpireTaskLeases(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, stale, 1)
	_, ok, err = r.GetTaskLease(ctx, prog.ID)
	require.NoError(t, err)
	assert.True(t, ok, "a live lease stands")
}

// The queue takes the first ready task in the board's order: open, its dependencies done, free. Two workers never
// share a task.
func TestTaskQueueTakesTheFirstReady(t *testing.T) {
	r := newEmptyStore(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	seedTask(t, r, b, "c", "open")
	seedTask(t, r, b, "a", "open", store.LinkInput{Kind: "depends_on", Path: "c"})
	seedTask(t, r, b, "sub/x", "open", store.LinkInput{Kind: "depends_on", Path: "a"})

	// The board is a, c, sub/x: a waits for c.
	got, ok, err := r.ClaimNextReadyTaskIn(ctx, b, "", "", "tok1", claimant("w1"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "c", got.Path)
	assert.Equal(t, "tok1", got.TokenID)
	_, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "", "", "tok2", claimant("w2"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "the rest waits for what was taken")
	_, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "sub/", "", "tok2", claimant("w2"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "a task behind a dependency is not ready under a prefix either")
	_, ok, err = r.ClaimNextReadyTaskIn(ctx, &store.Bundle{ID: "no-such-bundle", Slug: "no-such-bundle"}, "", "", "tok1", claimant("w1"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "an unknown bundle has nothing ready")

	// c done: a is ready; a done: sub/x.
	seedTask(t, r, b, "c", "done")
	got, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "", "", "tok2", claimant("w2"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "a", got.Path)
	seedTask(t, r, b, "a", "done")
	got, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "sub/", "", "tok3", claimant("w3"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "sub/x", got.Path)

	// Two workers pulling at once get two different tasks: each answer is read, an error or an empty hand fails the test.
	for _, path := range []string{"t1", "t2"} {
		seedTask(t, r, b, path, "open")
	}
	answers := make(chan answer, 2)
	start := make(chan struct{})
	for i := range 2 {
		go func() {
			<-start
			got, ok, err := r.ClaimNextReadyTaskIn(t.Context(), b, "t", "", "worker", claimant(strings.Repeat("w", i+1)), time.Minute)
			answers <- answer{path: got.Path, ok: ok, err: err}
		}()
	}
	close(start)
	first, second := <-answers, <-answers
	for _, got := range []answer{first, second} {
		require.NoError(t, got.err)
		require.True(t, got.ok, "a worker takes a task")
	}
	assert.NotEqual(t, first.path, second.path, "two workers never share a task")
}

// answer is what one of two workers got from the queue.
type answer struct {
	path string
	ok   bool
	err  error
}

// A note is content: it is trimmed and bounded, refused under another token's lease, and reaches the journal's
// reads alone.
func TestTaskNoteReachesTheJournalAlone(t *testing.T) {
	r, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	task := seedTask(t, r, b, "a", "open")
	row := store.AuditRow{TokenID: "tok1", Actor: "agent"}

	note, _, _, err := r.AddTaskNote(ctx, task.ID, "tok1", "  stopped at step 3  ", time.Minute, row, b, "a")
	require.NoError(t, err)
	assert.Positive(t, note.ID)
	assert.Equal(t, "tok1", note.Actor)
	assert.Equal(t, "stopped at step 3", note.Text, "trimmed")

	_, _, _, err = r.AddTaskNote(ctx, task.ID, "tok1", "   ", time.Minute, row, b, "a")
	require.ErrorIs(t, err, store.ErrInvalidTaskNote)
	_, _, _, err = r.AddTaskNote(ctx, task.ID, "tok1", strings.Repeat("n", store.MaxTaskNoteText+1), time.Minute, row, b, "a")
	require.ErrorIs(t, err, store.ErrInvalidTaskNote)
	_, _, _, err = r.AddTaskNote(ctx, task.ID, "tok1", "a note", time.Minute, row, nil, "")
	require.ErrorIs(t, err, store.ErrInvalidTaskNote)
	_, _, _, err = r.AddTaskNote(ctx, task.ID, "tok1", "a note", time.Minute, row, b, "elsewhere")
	require.ErrorIs(t, err, store.ErrNotFound)
	counts, err := r.CountTaskNotes(ctx, []int64{task.ID})
	require.NoError(t, err)
	assert.Equal(t, 1, counts[task.ID], "a refused note writes nothing")

	// Another token's lease refuses a note, naming the holder and the end.
	_, ok, err := r.ClaimTaskRowBy(ctx, task.ID, "tok1", claimant("holder-1"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	_, _, _, err = r.AddTaskNote(ctx, task.ID, "tok2", "second", time.Minute, store.AuditRow{TokenID: "tok2"}, b, "a")
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	var held *store.LeaseHeldError
	require.ErrorAs(t, err, &held)
	assert.Equal(t, "holder-1", held.Holder)
	assert.False(t, held.Until.IsZero())

	// The journal: newest first, below a note, the counts and the head.
	for _, text := range []string{"second", "third"} {
		_, _, renewed, err := r.AddTaskNote(ctx, task.ID, "tok1", text, time.Minute, row, b, "a")
		require.NoError(t, err)
		assert.True(t, renewed, "the holder's note renews its live lease")
	}
	notes, err := r.ListTaskNotes(ctx, task.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, notes, 3)
	assert.Equal(t, "third", notes[0].Text)
	assert.Equal(t, "stopped at step 3", notes[2].Text)
	page, err := r.ListTaskNotes(ctx, task.ID, notes[1].ID, 10)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, "stopped at step 3", page[0].Text)
	counts, heads, err := r.TaskNoteHeads(ctx, []int64{task.ID})
	require.NoError(t, err)
	assert.Equal(t, 3, counts[task.ID])
	assert.Equal(t, "third", heads[task.ID].Text)
	none, err := r.ListTaskNotes(ctx, 987654321, 0, 0)
	require.NoError(t, err)
	assert.Empty(t, none, "an unknown id is an empty page")

	// The rows of the notes carry the task's id, never the text.
	var rows int
	err = db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log WHERE action = 'task.note' AND position('step 3' in data::text) > 0`).Scan(&rows)
	require.NoError(t, err)
	assert.Zero(t, rows)
	assert.Equal(t, 3, auditRows(t, db, "task.note"))
}

// auditRows is how many rows of an action the change feed holds.
func auditRows(t *testing.T, db *sql.DB, action string) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_log WHERE action = $1`, action).Scan(&n))
	return n
}

// A reorder is the rank alone under the lease rule of a put, with its row last; the fill and the renumber keep a rank that stands.
func TestTaskRankIsTheBoardsOrder(t *testing.T) {
	r := newEmptyStore(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	task := seedTask(t, r, b, "a", "open")
	require.NotNil(t, rankOfTheTask(t, r), "a task is written with a rank: its creation time")

	err = r.SetTaskRank(ctx, task.ID, 500, "tok1", store.AuditRow{TokenID: "tok1"}, b, "a")
	require.NoError(t, err)
	assert.Equal(t, int64(500), *rankOfTheTask(t, r))
	err = r.SetTaskRank(ctx, task.ID, 500, "tok1", store.AuditRow{TokenID: "tok1"}, b, "elsewhere")
	require.ErrorIs(t, err, store.ErrNotFound)
	err = r.SetTaskRank(ctx, task.ID, 500, "tok1", store.AuditRow{TokenID: "tok1"}, nil, "")
	require.ErrorIs(t, err, store.ErrInvalidTaskNote)

	filled, err := r.FillTaskRanks(ctx)
	require.NoError(t, err)
	assert.Zero(t, filled, "a rank that stands is kept")

	// Another token's lease refuses the reorder, ran out or not.
	_, ok, err := r.ClaimTaskRowBy(ctx, task.ID, "tok2", claimant("holder-2"), 0)
	require.NoError(t, err)
	require.True(t, ok)
	err = r.SetTaskRank(ctx, task.ID, 600, "tok1", store.AuditRow{TokenID: "tok1"}, b, "a")
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	var held *store.LeaseHeldError
	require.ErrorAs(t, err, &held)
	assert.Equal(t, "holder-2", held.Holder)
	assert.Equal(t, int64(500), *rankOfTheTask(t, r))

	// A renumber is guarded by the rank that was read, and by the lease rule of a put: tok2 holds the task, so the
	// holder calls. Another token's renumber is TestRenumberIsRefusedWholeUnderAnotherTokensLease's.
	written, err := r.RenumberTaskRanks(ctx, "tok2", []store.TaskRank{
		{ID: task.ID, Path: "a", Was: new(int64(999)), Becomes: 20},
		{ID: task.ID, Path: "a", Was: new(int64(500)), Becomes: 10},
		{ID: task.ID, Path: "a", Becomes: 30},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, written)
	assert.Equal(t, int64(10), *rankOfTheTask(t, r))
}

// A rank of zero is a rank: a move that read no rank does not take it.
func TestTaskRankOfZeroIsKeptByAMoveThatReadNoRank(t *testing.T) {
	r := newEmptyStore(t)
	b, err := r.UpsertBundle(t.Context(), "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	zero := seedTask(t, r, b, "zero", "open")
	require.NoError(t, r.SetTaskRank(t.Context(), zero.ID, 0, "tok1", store.AuditRow{TokenID: "tok1"}, b, "zero"))
	written, err := r.RenumberTaskRanks(t.Context(), "tok1", []store.TaskRank{{ID: zero.ID, Path: "zero", Becomes: 30}})
	require.NoError(t, err)
	assert.Zero(t, written, "a move that read no rank lands on a task only while it has none")
	tasks, err := r.ListConceptsByType(t.Context(), "kb", "Task", store.TypedQuery{})
	require.NoError(t, err)
	for i := range tasks {
		if tasks[i].Path == "zero" {
			require.NotNil(t, tasks[i].Rank)
			assert.Zero(t, *tasks[i].Rank, "the rank of zero stands")
		}
	}
}

// A concept that stops being a Task carries no rank: the board's order is the tasks' alone.
func TestAConceptThatStopsBeingATaskCarriesNoRank(t *testing.T) {
	r := newEmptyStore(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	task := seedTask(t, r, b, "a", "open")
	require.NoError(t, r.SetTaskRank(ctx, task.ID, 500, "tok1", store.AuditRow{TokenID: "tok1"}, b, "a"))
	require.Equal(t, int64(500), *rankOfTheTask(t, r))

	_, err = r.UpsertConceptIn(ctx, &store.Concept{
		BundleID: b.ID, Path: "a", Type: "Concept", Title: "a", Status: "stable",
		Frontmatter: []byte("---\ntype: Concept\n---\n"), Body: "the answer", Content: "---\ntype: Concept\n---\nthe answer",
		ContentHash: "a:concept",
	}, b, "writer", store.WriteOptions{})
	require.NoError(t, err)

	got, err := r.GetConcept(ctx, b.ID, "a")
	require.NoError(t, err)
	assert.Equal(t, "Concept", got.Type)
	assert.Nil(t, got.Rank, "a concept of another type carries no rank")
}

// releaseTask is a Task concept with status open, as a release stores it. Its content differs from the seed's.
func releaseTask(b *store.Bundle, path string) *store.Concept {
	return &store.Concept{BundleID: b.ID, Path: path, Type: "Task", Title: path, Status: "open", TrustTier: "unverified",
		Content: "---\ntype: Task\nstatus: open\n---\ndo it", ContentHash: "released " + path}
}

// releaseOptions are the options of a release as the service writes it: the version read, the holder's lease rule,
// the audit row, and a handoff when the text is not empty.
func releaseOptions(expected int, token, handoff string) store.WriteOptions {
	return store.WriteOptions{ExpectedVersion: expected, ExceptLeaseOf: token,
		Audit: &store.AuditRow{TokenID: token, Actor: "agent", Action: "task.release"}, Handoff: handoff}
}

// A changed write of a task held by another token is refused with ErrLeaseHeld, a lease that ran out included, and
// the concept stands as it was; the holder's own token writes. The refusal is read back under the write's own rule.
func TestTaskWriteUnderAnotherTokensLeaseIsRefused(t *testing.T) {
	r := newEmptyStore(t)
	b, err := r.UpsertBundle(t.Context(), "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	task := seedTask(t, r, b, "a", "open")
	release := releaseTask(b, "a")
	release.ContentHash += " again"

	_, ok, err := r.ClaimTaskRowBy(t.Context(), task.ID, "tok1", claimant("holder-1"), 0)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = r.UpsertConceptIn(t.Context(), release, b, "agent", releaseOptions(1, "tok2", ""))
	require.ErrorIs(t, err, store.ErrLeaseHeld, "a lease that ran out still refuses another token")

	_, ok, err = r.ClaimTaskRowBy(t.Context(), task.ID, "tok1", claimant("holder-1"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = r.UpsertConceptIn(t.Context(), release, b, "agent", releaseOptions(1, "tok2", ""))
	require.ErrorIs(t, err, store.ErrLeaseHeld, "a live lease refuses another token")
	stored, err := r.GetConceptOf(t.Context(), b, "a")
	require.NoError(t, err)
	assert.Equal(t, task.Version, stored.Version, "a refused write leaves the version")

	_, err = r.UpsertConceptIn(t.Context(), release, b, "agent", releaseOptions(1, "tok1", ""))
	require.NoError(t, err, "the holder writes")
}

// waitForALockWait blocks until a session of this database waits on a lock: the statement the test holds a row
// against has reached that row. It fails the test when none waits in time.
func waitForALockWait(t *testing.T, db *sql.DB) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var waiting int
		err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE NOT l.granted AND a.datname = current_database()`).Scan(&waiting)
		require.NoError(t, err)
		if waiting > 0 {
			return
		}
		require.True(t, time.Now().Before(deadline), "no session waited on the row")
		time.Sleep(20 * time.Millisecond)
	}
}

// lockTask holds a task's row in a transaction of the test's own: FOR UPDATE taken, the transaction left open for
// the test's statements and its commit, rolled back at the test's end when it never committed.
func lockTask(t *testing.T, db *sql.DB, task int64) *sql.Tx {
	t.Helper()
	held, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = held.Rollback() })
	var id int64
	require.NoError(t, held.QueryRowContext(t.Context(), `SELECT id FROM concepts WHERE id = $1 FOR UPDATE`, task).Scan(&id))
	return held
}

// A claim is one statement on the database's clock: a second caller's statement waits on the row and judges the rule
// again on the row as the first caller left it — and finds the lease taken. Two connections make the moment: one
// holds the row with a lease that is not committed until the other's claim has reached it.
func TestTaskClaimJudgesTheRowAgainAfterAWait(t *testing.T) {
	r, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	task := seedTask(t, r, b, "a", "open")

	first := lockTask(t, db, task.ID)
	_, err = first.ExecContext(ctx, `UPDATE concepts SET lease_token = 'tok1', lease_claimed_at = now(),
		lease_until = now() + interval '1 minute' WHERE id = $1`, task.ID)
	require.NoError(t, err)

	type answered struct {
		ok  bool
		err error
	}
	second := make(chan answered, 1)
	go func() {
		_, ok, err := r.ClaimTaskRowBy(ctx, task.ID, "tok2", claimant("second"), time.Minute)
		second <- answered{ok, err}
	}()
	waitForALockWait(t, db)
	require.NoError(t, first.Commit())

	got := <-second
	require.NoError(t, got.err)
	assert.False(t, got.ok, "the second caller judged the rule again on the row as the first left it")
	lease, ok, err := r.GetTaskLease(ctx, task.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tok1", lease.TokenID, "one winner")
	assert.True(t, lease.Live)
}

// The janitor's clear is guarded: a lease renewed between its read and its clear keeps the lease, and its task is
// neither cleared nor returned. Two connections make the moment: one holds the row against the janitor's clear
// until it has renewed the lease. A task in the same state beside it is returned: the pass read the same list.
func TestTaskJanitorKeepsALeaseRenewedUnderIt(t *testing.T) {
	r, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	renewed := seedTask(t, r, b, "a", "in_progress")
	cleared := seedTask(t, r, b, "c", "in_progress")
	for _, task := range []store.UpsertConceptResult{renewed, cleared} {
		_, ok, err := r.ClaimTaskRowBy(ctx, task.ID, "tok1", claimant("holder"), 0)
		require.NoError(t, err)
		require.True(t, ok, "a lease that ran out")
	}

	first := lockTask(t, db, renewed.ID)
	type answered struct {
		stale []store.StaleTask
		err   error
	}
	pass := make(chan answered, 1)
	go func() {
		stale, err := r.ExpireTaskLeases(ctx, 10)
		pass <- answered{stale, err}
	}()
	waitForALockWait(t, db)
	_, err = first.ExecContext(ctx, `UPDATE concepts SET lease_until = now() + interval '1 hour' WHERE id = $1`, renewed.ID)
	require.NoError(t, err)
	require.NoError(t, first.Commit())

	got := <-pass
	require.NoError(t, got.err)
	require.Len(t, got.stale, 1, "the lease renewed under the janitor is neither cleared nor returned")
	assert.Equal(t, cleared.ID, got.stale[0].ConceptID)
	lease, ok, err := r.GetTaskLease(ctx, renewed.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, lease.Live, "the renewal stands")
	assert.Equal(t, "tok1", lease.TokenID)
	_, ok, err = r.GetTaskLease(ctx, cleared.ID)
	require.NoError(t, err)
	assert.False(t, ok, "the other lease was cleared and its task returned")
}

// The janitor's clear names the token it read: a claim that lands on the task between the read and the clear — by
// another token, whose lease ran out again before the clear reached the row — is neither cleared nor returned by this
// pass, and the next pass clears it. Two connections make the moment: one holds the row against the janitor's clear.
func TestTaskJanitorSeesATakeoverBetweenTheReadAndTheClear(t *testing.T) {
	r, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	task := seedTask(t, r, b, "a", "in_progress")
	_, ok, err := r.ClaimTaskRowBy(ctx, task.ID, "tok1", claimant("first"), 0)
	require.NoError(t, err)
	require.True(t, ok, "a lease that ran out")

	first := lockTask(t, db, task.ID)
	type answered struct {
		stale []store.StaleTask
		err   error
	}
	pass := make(chan answered, 1)
	go func() {
		stale, err := r.ExpireTaskLeases(ctx, 10)
		pass <- answered{stale, err}
	}()
	waitForALockWait(t, db)
	_, err = first.ExecContext(ctx, `UPDATE concepts SET lease_token = 'tok2', lease_holder = 'second',
		lease_until = now() - interval '1 second' WHERE id = $1`, task.ID)
	require.NoError(t, err)
	require.NoError(t, first.Commit())

	got := <-pass
	require.NoError(t, got.err)
	assert.Empty(t, got.stale, "the lease changed since the read: nothing is cleared, nothing is returned")
	lease, ok, err := r.GetTaskLease(ctx, task.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tok2", lease.TokenID, "the claim that landed keeps its lease")
	assert.False(t, lease.Live)

	stale, err := r.ExpireTaskLeases(ctx, 10)
	require.NoError(t, err)
	require.Len(t, stale, 1, "the next pass clears it and returns it")
	assert.Equal(t, "second", stale[0].Holder)
	_, ok, err = r.GetTaskLease(ctx, task.ID)
	require.NoError(t, err)
	assert.False(t, ok)
}

// rankOfPath is the stored rank of the task at the path, nil when it has none.
func rankOfPath(t *testing.T, r store.Store, path string) *int64 {
	t.Helper()
	tasks, err := r.ListConceptsByType(t.Context(), "kb", "Task", store.TypedQuery{})
	require.NoError(t, err)
	for i := range tasks {
		if tasks[i].Path == path {
			return tasks[i].Rank
		}
	}
	t.Fatalf("no task %s", path)
	return nil
}

// The fill gives a task that has no rank its creation time, in milliseconds, and keeps a rank that stands; after it
// the queue hands the older first. A task without a rank is made here by a statement: the one write gives every task
// its rank, so a page never meets one without.
func TestTaskFillGivesTheCreationTime(t *testing.T) {
	r, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	const base = 1_700_000_000
	older := seedTask(t, r, b, "older", "open")
	newer := seedTask(t, r, b, "newer", "open")
	for i, id := range []int64{older.ID, newer.ID} {
		_, err := db.ExecContext(ctx, `UPDATE concepts SET rank = NULL, created_at = to_timestamp($1::double precision) WHERE id = $2`,
			base+int64(5*i), id)
		require.NoError(t, err)
	}
	assert.Nil(t, rankOfPath(t, r, "older"))

	filled, err := r.FillTaskRanks(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, filled)
	assert.Equal(t, int64(base*1000), *rankOfPath(t, r, "older"), "the rank is the creation time, in milliseconds")
	assert.Equal(t, int64((base+5)*1000), *rankOfPath(t, r, "newer"))
	filled, err = r.FillTaskRanks(ctx)
	require.NoError(t, err)
	assert.Zero(t, filled, "idempotent: a second pass finds nothing")

	for _, path := range []string{"older", "newer"} {
		got, ok, err := r.ClaimNextReadyTaskIn(ctx, b, "", "", "tok1", claimant("w"), time.Minute)
		require.NoError(t, err)
		require.True(t, ok, path)
		assert.Equal(t, path, got.Path, "claimed after the fill, the oldest ready first")
	}
}

// A task behind a page of one rank is reached: the queue's statement walks the board's order past the candidates a
// worker cannot take — more than a page of tasks of one rank, each waiting for a dependency — to the first that is
// ready.
func TestTaskQueueReachesPastAPageOfOneRank(t *testing.T) {
	r := newEmptyStore(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	seedTask(t, r, b, "tasks/gate", "in_progress")
	atOneRank := func(path string, id int64) {
		t.Helper()
		require.NoError(t, r.SetTaskRank(ctx, id, 5, "tok1", store.AuditRow{TokenID: "tok1"}, b, path))
	}
	const blocked = 55
	for i := range blocked {
		path := fmt.Sprintf("tasks/a-%03d", i)
		id := seedTask(t, r, b, path, "open", store.LinkInput{Kind: "depends_on", Path: "tasks/gate"})
		atOneRank(path, id.ID)
	}
	ready := seedTask(t, r, b, "tasks/z-ready", "open")
	atOneRank("tasks/z-ready", ready.ID)

	got, ok, err := r.ClaimNextReadyTaskIn(ctx, b, "", "", "tok1", claimant("w"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/z-ready", got.Path, "the first ready task, behind a page of one rank")
	assert.Equal(t, ready.ID, got.ConceptID)
	_, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "", "", "tok2", claimant("w"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "the rest waits for the gate")
}

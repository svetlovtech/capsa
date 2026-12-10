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

func rankOf(t *testing.T, r store.Store, slug, path string) *int64 {
	t.Helper()
	tasks, err := r.ListConceptsByType(t.Context(), slug, "Task", store.TypedQuery{})
	require.NoError(t, err)
	for _, task := range tasks {
		if task.Path == path {
			return task.Rank
		}
	}
	t.Fatalf("no task %s", path)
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

	_, ok, err = r.RenewTaskLease(ctx, task.ID, "tok2", time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "another token renews nothing")
	renewed, ok, err := r.RenewTaskLease(ctx, task.ID, "tok1", 2*time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, renewed.LeaseUntil.After(got.LeaseUntil), "the holder's renewal extends the lease")

	ok, err = r.ReleaseTaskLease(ctx, task.ID, "tok2")
	require.NoError(t, err)
	assert.False(t, ok, "another token releases nothing")
	ok, err = r.ReleaseTaskLease(ctx, task.ID, "tok1")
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
	_, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "", "tok1", store.Claimant{Holder: "h", Harness: "bad harness"}, time.Minute)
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
	got, ok, err := r.ClaimNextReadyTaskIn(ctx, b, "", "tok1", claimant("w1"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "c", got.Path)
	assert.Equal(t, "tok1", got.TokenID)
	_, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "", "tok2", claimant("w2"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "the rest waits for what was taken")
	_, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "sub/", "tok2", claimant("w2"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "a task behind a dependency is not ready under a prefix either")
	_, ok, err = r.ClaimNextReadyTaskIn(ctx, &store.Bundle{ID: "no-such-bundle", Slug: "no-such-bundle"}, "", "tok1", claimant("w1"), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "an unknown bundle has nothing ready")

	// c done: a is ready; a done: sub/x.
	seedTask(t, r, b, "c", "done")
	got, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "", "tok2", claimant("w2"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "a", got.Path)
	seedTask(t, r, b, "a", "done")
	got, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "sub/", "tok3", claimant("w3"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "sub/x", got.Path)

	// Two workers pulling at once get two different tasks.
	for _, path := range []string{"t1", "t2"} {
		seedTask(t, r, b, path, "open")
	}
	taken := make(chan int64, 2)
	start := make(chan struct{})
	for i := range 2 {
		go func() {
			<-start
			got, ok, err := r.ClaimNextReadyTaskIn(t.Context(), b, "t", "worker", claimant(strings.Repeat("w", i+1)), time.Minute)
			if err == nil && ok {
				taken <- got.ConceptID
			}
		}()
	}
	close(start)
	first, second := <-taken, <-taken
	assert.NotEqual(t, first, second, "two workers never share a task")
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

	note, err := r.AddTaskNote(ctx, task.ID, "tok1", "  stopped at step 3  ", row, b, "a")
	require.NoError(t, err)
	assert.Positive(t, note.ID)
	assert.Equal(t, "tok1", note.Actor)
	assert.Equal(t, "stopped at step 3", note.Text, "trimmed")

	_, err = r.AddTaskNote(ctx, task.ID, "tok1", "   ", row, b, "a")
	require.ErrorIs(t, err, store.ErrInvalidTaskNote)
	_, err = r.AddTaskNote(ctx, task.ID, "tok1", strings.Repeat("n", store.MaxTaskNoteText+1), row, b, "a")
	require.ErrorIs(t, err, store.ErrInvalidTaskNote)
	_, err = r.AddTaskNote(ctx, task.ID, "tok1", "a note", row, nil, "")
	require.ErrorIs(t, err, store.ErrInvalidTaskNote)
	_, err = r.AddTaskNote(ctx, task.ID, "tok1", "a note", row, b, "elsewhere")
	require.ErrorIs(t, err, store.ErrNotFound)
	counts, err := r.CountTaskNotes(ctx, []int64{task.ID})
	require.NoError(t, err)
	assert.Equal(t, 1, counts[task.ID], "a refused note writes nothing")

	// Another token's lease refuses a note, naming the holder and the end.
	_, ok, err := r.ClaimTaskRowBy(ctx, task.ID, "tok1", claimant("holder-1"), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = r.AddTaskNote(ctx, task.ID, "tok2", "second", store.AuditRow{TokenID: "tok2"}, b, "a")
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	var held *store.LeaseHeldError
	require.ErrorAs(t, err, &held)
	assert.Equal(t, "holder-1", held.Holder)
	assert.False(t, held.Until.IsZero())

	// The journal: newest first, below a note, the counts and the head.
	for _, text := range []string{"second", "third"} {
		_, err = r.AddTaskNote(ctx, task.ID, "tok1", text, row, b, "a")
		require.NoError(t, err)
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
	require.NotNil(t, rankOf(t, r, "kb", "a"), "a task is written with a rank: its creation time")

	err = r.SetTaskRank(ctx, task.ID, 500, "tok1", store.AuditRow{TokenID: "tok1"}, b, "a")
	require.NoError(t, err)
	assert.Equal(t, int64(500), *rankOf(t, r, "kb", "a"))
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
	assert.Equal(t, int64(500), *rankOf(t, r, "kb", "a"))

	// A renumber is guarded by the rank that was read.
	written, err := r.RenumberTaskRanks(ctx, []store.TaskRank{
		{ID: task.ID, Path: "a", Was: rankPtr(int64(999)), Becomes: 20},
		{ID: task.ID, Path: "a", Was: rankPtr(int64(500)), Becomes: 10},
		{ID: task.ID, Path: "a", Becomes: 30},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, written)
	assert.Equal(t, int64(10), *rankOf(t, r, "kb", "a"))
}

func rankPtr(v int64) *int64 { return &v }

// A handoff rides the changed lane: the note is written with the version in one transaction and comes back with it;
// a write that changes nothing writes none; a refused one leaves no version, no note and no row; a handoff the write
// cannot carry is refused before anything is sent. The rows are counted from the table: the audit's read answers on
// PostgreSQL when the audit family lands, and the suite's own test with it.
func TestTaskHandoffRidesTheChangedLane(t *testing.T) {
	r, db := storeWithItsDatabase(t)
	b, err := r.UpsertBundle(t.Context(), "handoff", "Handoff", "", "0.3", nil)
	require.NoError(t, err)
	me, other := taskToken(1), taskToken(2)
	const held = "  stopped at step two; next: the migration  "

	type arranged struct {
		c *store.Concept
		o store.WriteOptions
	}
	cases := []struct {
		name     string
		arrange  func(t *testing.T) (int64, arranged)
		changed  bool  // the write made a version
		notes    int   // the journal after
		releases int   // the rows of task.release this write left
		refused  error // nil: the write landed
	}{
		{name: "with the version", arrange: func(t *testing.T) (int64, arranged) {
			return seedTask(t, r, b, "tasks/with", "open").ID, arranged{releaseTask(b, "tasks/with"), releaseOptions(1, me, held)}
		}, changed: true, notes: 1, releases: 1},
		{name: "no handoff", arrange: func(t *testing.T) (int64, arranged) {
			return seedTask(t, r, b, "tasks/plain", "open").ID, arranged{releaseTask(b, "tasks/plain"), releaseOptions(1, me, "")}
		}, changed: true, notes: 0, releases: 1},
		{name: "unchanged: no version, no note", arrange: func(t *testing.T) (int64, arranged) {
			id := seedTask(t, r, b, "tasks/same", "open").ID
			_, err := r.UpsertConceptIn(t.Context(), releaseTask(b, "tasks/same"), b, "agent", releaseOptions(1, me, ""))
			require.NoError(t, err)
			return id, arranged{releaseTask(b, "tasks/same"), releaseOptions(2, me, held)}
		}, changed: false, notes: 0, releases: 1},
		{name: "another token's lease", arrange: func(t *testing.T) (int64, arranged) {
			id := seedTask(t, r, b, "tasks/held", "in_progress").ID
			_, ok, err := r.ClaimTask(t.Context(), id, other, "other", 10*time.Minute)
			require.NoError(t, err)
			require.True(t, ok)
			return id, arranged{releaseTask(b, "tasks/held"), releaseOptions(1, me, held)}
		}, changed: false, notes: 0, releases: 0, refused: store.ErrLeaseHeld},
		{name: "a stale version", arrange: func(t *testing.T) (int64, arranged) {
			return seedTask(t, r, b, "tasks/stale", "open").ID, arranged{releaseTask(b, "tasks/stale"), releaseOptions(2, me, held)}
		}, changed: false, notes: 0, releases: 0, refused: store.ErrVersionConflict},
		{name: "not a task", arrange: func(t *testing.T) (int64, arranged) {
			id := seedTask(t, r, b, "tasks/typed", "open").ID
			return id, arranged{&store.Concept{BundleID: b.ID, Path: "tasks/typed", Type: "Playbook", Status: "stable", Content: "do it",
				ContentHash: "typed"}, releaseOptions(1, me, held)}
		}, refused: store.ErrInvalidTaskNote},
		{name: "no audit row", arrange: func(t *testing.T) (int64, arranged) {
			id, a := seedTask(t, r, b, "tasks/rowless", "open").ID, releaseOptions(1, me, held)
			a.Audit = nil
			return id, arranged{releaseTask(b, "tasks/rowless"), a}
		}, refused: store.ErrInvalidTaskNote},
		{name: "a token of no id", arrange: func(t *testing.T) (int64, arranged) {
			id, a := seedTask(t, r, b, "tasks/idless", "open").ID, releaseOptions(1, me, held)
			a.Audit.TokenID = ""
			return id, arranged{releaseTask(b, "tasks/idless"), a}
		}, refused: store.ErrInvalidTaskNote},
		{name: "too long", arrange: func(t *testing.T) (int64, arranged) {
			return seedTask(t, r, b, "tasks/long", "open").ID, arranged{releaseTask(b, "tasks/long"), releaseOptions(1, me, strings.Repeat("н", store.MaxTaskNoteText+1))}
		}, refused: store.ErrInvalidTaskNote},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, a := tc.arrange(t)
			before := auditRows(t, db, "task.release")
			res, err := r.UpsertConceptIn(t.Context(), a.c, b, "agent", a.o)
			if tc.refused != nil {
				require.ErrorIs(t, err, tc.refused)
				assert.Nil(t, res.Note)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.changed, res.Changed)
			}
			after := auditRows(t, db, "task.release")
			assert.Equal(t, tc.releases, after-before, "the rows of task.release this write left")
			assert.Zero(t, auditRows(t, db, store.ActionTaskNote), "a handoff is the release's own row, never a row of its own")
			assert.Zero(t, rowsCarrying(t, db, "stopped at step two"), "the rows carry identifiers, never the text")
			notes, err := r.ListTaskNotes(t.Context(), id, 0, 0)
			require.NoError(t, err)
			assert.Len(t, notes, tc.notes)
			if !tc.changed {
				assert.Nil(t, res.Note)
				return
			}
			c, err := r.GetConceptOf(t.Context(), b, a.c.Path)
			require.NoError(t, err)
			assert.Equal(t, 2, c.Version, "the version and the note are one write")
			if tc.notes == 0 {
				assert.Nil(t, res.Note, "no handoff, no note in the answer")
				return
			}
			require.NotNil(t, res.Note, "the note comes back with the version")
			require.Len(t, notes, 1)
			assert.Equal(t, "stopped at step two; next: the migration", notes[0].Text, "trimmed")
			assert.Equal(t, me, notes[0].Actor, "the token's id, as every note's actor is")
			assert.False(t, notes[0].At.IsZero())
			assert.Equal(t, notes[0], *res.Note, "the answer is the journal's note")
		})
	}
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

// taskToken is a token's id: no token is stored, a lease only records the id.
func taskToken(i int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", i) }

// rowsCarrying is how many rows of the change feed carry the text in their detail.
func rowsCarrying(t *testing.T, db *sql.DB, text string) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_log WHERE position($1 in data::text) > 0`, text).Scan(&n))
	return n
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

package storetest

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// noted writes a note as the service does: the audit row names the token.
func noted(t *testing.T, r store.Store, b *store.Bundle, task int64, path, token, text string) (store.TaskNote, error) {
	t.Helper()
	note, _, _, err := r.AddTaskNote(t.Context(), task, token, text, testLease, store.AuditRow{TokenID: token, Actor: actorAgent}, b, path)
	if err != nil {
		return note, fmt.Errorf("add task note: %w", err)
	}
	return note, nil
}

// seedPlain stores a concept that is not a task, through the one write, and gives its id.
func seedPlain(t *testing.T, r store.Store, b *store.Bundle, path string) int64 {
	t.Helper()
	res, err := r.UpsertConceptIn(t.Context(), coreConcept(b.ID, path, "a playbook"), b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	return res.ID
}

// The holder's note lands; a lease of another token — live or ran out — refuses it with the holder and the end
// named; anything that is not the task of that bundle and path is not found. A note writes no version, and a refused
// note writes no row.
func addTaskNote(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "journal")
	me, other := tokenID(1), tokenID(2)

	type arranged struct {
		task int64
		own  string // the task's path
		path string // where the note goes
	}
	cases := []struct {
		name    string
		arrange func(t *testing.T) arranged
		token   string
		text    string

		refused error // nil: the note lands
		held    bool  // the refusal names the holder and the end
		renews  bool  // the writer holds a live lease: the note renews it
	}{
		{name: "no lease", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedTask(t, r, b, "tasks/free")
			return arranged{task: id, own: "tasks/free", path: "tasks/free"}
		}, token: me, text: "started"},
		{name: "the holder's own", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedTask(t, r, b, "tasks/mine")
			leaseHeldBy(t, r, id, me, "the holder", time.Minute)
			return arranged{task: id, own: "tasks/mine", path: "tasks/mine"}
		}, token: me, text: "stopped at step 3", renews: true},
		{name: "the holder's own, ran out", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedTask(t, r, b, "tasks/ran-mine")
			leaseRanOut(t, r, id, me, "the holder")
			return arranged{task: id, own: "tasks/ran-mine", path: "tasks/ran-mine"}
		}, token: me, text: "too late, still mine"},
		{name: "another token's live lease", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedTask(t, r, b, "tasks/theirs")
			leaseHeldBy(t, r, id, other, "the holder", time.Minute)
			return arranged{task: id, own: "tasks/theirs", path: "tasks/theirs"}
		}, token: me, text: "not mine to note", refused: store.ErrLeaseHeld, held: true},
		{name: "another token's lease, ran out", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedTask(t, r, b, "tasks/ran-theirs")
			leaseRanOut(t, r, id, other, "the holder")
			return arranged{task: id, own: "tasks/ran-theirs", path: "tasks/ran-theirs"}
		}, token: me, text: "still not mine", refused: store.ErrLeaseHeld, held: true},
		{name: "a concept that is not a task", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedPlain(t, r, b, "notes/target")
			return arranged{task: id, own: "notes/target", path: "notes/target"}
		}, token: me, text: "not a task", refused: store.ErrNotFound},
		{name: "another path", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedTask(t, r, b, "tasks/elsewhere")
			return arranged{task: id, own: "tasks/elsewhere", path: "tasks/somewhere-else"}
		}, token: me, text: "the wrong file", refused: store.ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.arrange(t)
			path := got.path
			version := versionOf(t, r, b, got.own)
			rows := noteRowsOf(t, r)
			was, had, err := r.GetTaskLease(t.Context(), got.task)
			require.NoError(t, err)
			note, err := noted(t, r, b, got.task, path, c.token, c.text)
			if c.refused == nil {
				require.NoError(t, err)
				assert.Positive(t, note.ID)
				assert.Equal(t, c.text, note.Text)
				assert.Equal(t, c.token, note.Actor)
				assert.False(t, note.At.IsZero(), "the server's clock")
				// The server's clock: within this call, to the second.
				assert.WithinDuration(t, time.Now(), note.At, time.Minute)
				notes := notesOf(t, r, got.task)
				require.Len(t, notes, 1)
				assert.Equal(t, note, notes[0])
				assert.Equal(t, rows+1, noteRowsOf(t, r), "one row, under the lane")
			} else {
				require.ErrorIs(t, err, c.refused)
				assert.Empty(t, notesOf(t, r, got.task), "a refused note is not there")
				assert.Equal(t, rows, noteRowsOf(t, r), "a refused note writes no row")
				var held *store.LeaseHeldError
				if c.held {
					require.ErrorAs(t, err, &held)
					assert.Equal(t, "the holder", held.Holder)
					assert.False(t, held.Until.IsZero())
					assert.Contains(t, err.Error(), "the holder")
				} else {
					assert.NotErrorAs(t, err, &held)
				}
			}
			assert.Equal(t, version, versionOf(t, r, b, got.own), "a note writes no version")
			// A note by the holder of a live lease renews it, as a renewal does; every other leaves the lease as it stands.
			after, has, err := r.GetTaskLease(t.Context(), got.task)
			require.NoError(t, err)
			switch {
			case c.renews:
				require.True(t, has)
				assert.True(t, after.Live, "renewed")
				assert.Greater(t, after.LeaseUntil.Sub(was.LeaseUntil), testLease-2*time.Minute, "to now + the lease's length")
				assert.Equal(t, "the holder", after.Holder)
			case has:
				assert.True(t, had)
				assert.Equal(t, was.LeaseUntil, after.LeaseUntil, "the lease stands as it was")
				assert.Equal(t, was.Live, after.Live)
			default:
				assert.False(t, had, "a note takes no lease")
			}
		})
	}
}

// The text's bound: one character at least, 2,000 at most, after trimming; longer is refused before anything is
// sent.
func addTaskNoteTextBound(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "bound")
	task := seedTask(t, r, b, "tasks/one")
	me := tokenID(1)
	cases := []struct {
		name    string
		text    string
		refused bool
	}{
		{name: "empty", text: "", refused: true},
		{name: "blank", text: " \n\t ", refused: true},
		{name: "one character", text: "x"},
		{name: "the most", text: strings.Repeat("ё", store.MaxTaskNoteText)},
		{name: "one too many", text: strings.Repeat("a", store.MaxTaskNoteText+1), refused: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := noted(t, r, b, task, "tasks/one", me, c.text)
			if c.refused {
				require.ErrorIs(t, err, store.ErrInvalidTaskNote)
			} else {
				require.NoError(t, err)
			}
		})
	}
	// The journal says what landed: the two that passed the bound, and not one that was refused.
	notes := notesOf(t, r, task)
	require.Len(t, notes, 2)
	assert.Equal(t, strings.Repeat("ё", store.MaxTaskNoteText), notes[0].Text, "newest first")
	assert.Equal(t, "x", notes[1].Text)
}

// The journal is newest first, by the note's own id; a page is one bound, and the next page starts at the last note
// shown. The counts and the heads answer for the tasks asked about, and nothing for none.
func listTaskNotes(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "pages")
	task := seedTask(t, r, b, "tasks/one")
	me := tokenID(1)
	ids := make([]int64, 5)
	for i := range 5 {
		note, err := noted(t, r, b, task, "tasks/one", me, "note "+string(rune('1'+i)))
		require.NoError(t, err)
		ids[i] = note.ID
	}
	for i := 1; i < len(ids); i++ {
		require.Greater(t, ids[i], ids[i-1], "ids follow the writes")
	}
	all := notesOf(t, r, task)
	require.Len(t, all, 5)
	for i, note := range all {
		assert.Equal(t, ids[4-i], note.ID, "newest first")
		assert.Equal(t, "note "+string(rune('5'-i)), note.Text)
	}

	var walked []int64
	before := int64(0)
	for pages := 0; ; pages++ {
		page, err := r.ListTaskNotes(ctx, task, before, 2)
		require.NoError(t, err)
		require.Less(t, pages, 4, "the journal ends")
		if len(page) == 0 {
			break
		}
		require.LessOrEqual(t, len(page), 2)
		for _, note := range page {
			walked = append(walked, note.ID)
			before = note.ID
		}
	}
	assert.Equal(t, []int64{ids[4], ids[3], ids[2], ids[1], ids[0]}, walked)

	empty, err := r.ListTaskNotes(ctx, task+1_000, 0, 2)
	require.NoError(t, err)
	assert.Empty(t, empty, "an unknown task has no journal")

	// The count answers for the tasks it is asked about: absent when the task has no note; no ids, no request.
	bare := seedTask(t, r, b, "tasks/bare")
	counts, err := r.CountTaskNotes(ctx, []int64{task, bare, task + 1_000})
	require.NoError(t, err)
	assert.Equal(t, map[int64]int{task: 5}, counts)
	none, err := r.CountTaskNotes(ctx, []int64{bare})
	require.NoError(t, err)
	assert.Empty(t, none)
	noRequest, err := r.CountTaskNotes(ctx, nil)
	require.NoError(t, err)
	assert.Nil(t, noRequest)

	// The heads are the count and the newest note of each task — one note a task, whatever the journal carries —
	// absent when it has none.
	counts, heads, err := r.TaskNoteHeads(ctx, []int64{task, bare, task + 1_000})
	require.NoError(t, err)
	assert.Equal(t, map[int64]int{task: 5}, counts)
	require.Len(t, heads, 1, "one note a task")
	head := heads[task]
	assert.Equal(t, ids[4], head.ID, "the newest, as it is stored")
	assert.Equal(t, me, head.Actor)
	assert.Equal(t, "note 5", head.Text)
	assert.False(t, head.At.IsZero())
	_, heads, err = r.TaskNoteHeads(ctx, []int64{bare})
	require.NoError(t, err)
	assert.Empty(t, heads)
	counts, heads, err = r.TaskNoteHeads(ctx, nil)
	require.NoError(t, err)
	assert.Nil(t, counts)
	assert.Nil(t, heads)
}

// A claim reads the head of the journal back in its own request: the newest notes of the task it took, at most ten;
// a task with none answers the lease it answered before (Notes nil), and a claim that lost answers nothing of the
// journal.
func claimReadsTheJournalBack(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "back")
	task := seedTask(t, r, b, "tasks/one")
	bare := seedTask(t, r, b, "tasks/bare")
	me := tokenID(1)

	got, ok, err := r.ClaimTaskRowBy(t.Context(), bare, me, store.Claimant{Holder: "worker"}, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Nil(t, got.Notes, "a task with no journal answers as before")

	for i := range 12 {
		_, err := noted(t, r, b, task, "tasks/one", me, "note "+string(rune('1'+i)))
		require.NoError(t, err)
	}
	got, ok, err = r.ClaimTaskRowBy(t.Context(), task, me, store.Claimant{Holder: "worker"}, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, got.Notes, 10)
	journal := notesOf(t, r, task)
	require.Len(t, journal, 12)
	for i := range 10 {
		assert.Equal(t, journal[i], got.Notes[i], "the newest, newest first")
	}
	assert.Equal(t, "note "+string(rune('1'+2+9)), got.Notes[0].Text)

	// A claim that lost the race answers no notes.
	lost, ok, err := r.ClaimTaskRowBy(t.Context(), task, tokenID(2), store.Claimant{Holder: "another"}, testLease)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Nil(t, lost.Notes)
}

// A note is not OKF content: the bundle's concepts are what they were, and no file's content carries a note — an
// export writes none of it.
func taskNoteIsNotOKFContent(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "plain")
	task := seedTask(t, r, b, "tasks/one")
	_, err := noted(t, r, b, task, "tasks/one", tokenID(1), "the-journal-marker")
	require.NoError(t, err)

	typed, err := r.ListConceptsByType(t.Context(), "plain", okf.TaskType, store.TypedQuery{})
	require.NoError(t, err)
	require.Len(t, typed, 1)
	c, err := r.GetConcept(t.Context(), b.ID, "tasks/one")
	require.NoError(t, err)
	for _, text := range []string{c.Content, c.Body} {
		assert.NotContains(t, text, "the-journal-marker", "no file's content carries a note")
	}
}

// A task's delete drops its notes in the same request: the import's prune leaves no note behind, with the task gone,
// and the journal of a task that stays is untouched.
func taskDeleteDropsItsNotes(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "dropped")

	// The prune takes back only what an import gave: one task carries the mark, the other none.
	one := coreConcept(b.ID, "tasks/one", "tasks/one")
	one.Type = okf.TaskType
	made, err := r.UpsertConceptIn(ctx, one, b, actorImport, store.WriteOptions{Imported: true})
	require.NoError(t, err)
	gone := made.ID
	kept := seedTask(t, r, b, "tasks/kept")
	me := tokenID(1)
	for _, task := range []struct {
		id   int64
		path string
	}{{gone, "tasks/one"}, {kept, "tasks/kept"}} {
		_, err := noted(t, r, b, task.id, task.path, me, "a note")
		require.NoError(t, err)
	}
	require.Len(t, notesOf(t, r, gone), 1)

	deleted, held, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"tasks/kept"}, &store.AuditRow{Actor: "cli:import"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted)
	assert.Equal(t, int64(0), held)
	_, err = r.GetConceptOf(ctx, b, "tasks/one")
	assert.ErrorIs(t, err, store.ErrNotFound, "the task is gone")
	assert.Empty(t, notesOf(t, r, gone), "a task in the trash shows no note")
	assert.Len(t, notesOf(t, r, kept), 1, "the other task's journal stays")
}

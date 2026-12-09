package store

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// noted writes a note as the service does: the audit row names the token.
func noted(t *testing.T, r *Repo, b *Bundle, task int64, path, token, text string) (TaskNote, error) {
	t.Helper()
	return r.AddTaskNote(t.Context(), task, token, text, AuditRow{TokenID: token, Actor: actorAgent}, b, path)
}

// notesOf is the task's whole journal, read through the traversal.
func notesOf(t *testing.T, r *Repo, task int64) []TaskNote {
	t.Helper()
	notes, err := r.ListTaskNotes(t.Context(), task, 0, 0)
	require.NoError(t, err)
	return notes
}

// versionOf is the task's stored version.
func versionOf(t *testing.T, r *Repo, task int64) int64 {
	t.Helper()
	row, found, err := r.OneByID(t.Context(), task, extraVersion)
	require.NoError(t, err)
	require.True(t, found)
	return row.Int64(extraVersion)
}

// auditRowsOf counts the audit rows of the action.
func auditRowsOf(t *testing.T, r *Repo, action string) int {
	t.Helper()
	rows, err := r.RecentAudit(t.Context(), 500)
	require.NoError(t, err)
	n := 0
	for _, row := range rows {
		if row.Action == action {
			n++
		}
	}
	return n
}

// The holder's note lands; a lease of another token — live or ran out —
// refuses it with the holder and the end named; anything that is not the
// task of that bundle and path is not found. A note writes no version, and
// a refused note writes no row.
func TestAddTaskNote(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "journal")
	me, other := tokenID(1), tokenID(2)

	type arranged struct {
		task int64
		path string
	}
	cases := []struct {
		name    string
		arrange func(t *testing.T) arranged
		token   string
		path    string // "" is the task's own
		text    string
		refused error // nil: the note lands
		held    bool  // the refusal names the holder and the end
	}{
		{name: "no lease", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/free")
			return arranged{id, "tasks/free"}
		}, token: me, text: "started"},
		{name: "the holder's own", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/mine")
			lease(t, r, id, me, 60_000)
			return arranged{id, "tasks/mine"}
		}, token: me, text: "stopped at step 3"},
		{name: "the holder's own, ran out", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/ran-mine")
			lease(t, r, id, me, 60_000)
			expire(t, r, id)
			return arranged{id, "tasks/ran-mine"}
		}, token: me, text: "too late, still mine"},
		{name: "another token's live lease", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/theirs")
			lease(t, r, id, other, 60_000)
			return arranged{id, "tasks/theirs"}
		}, token: me, text: "not mine to note", refused: ErrLeaseHeld, held: true},
		{name: "another token's lease, ran out", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/ran-theirs")
			lease(t, r, id, other, 60_000)
			expire(t, r, id)
			return arranged{id, "tasks/ran-theirs"}
		}, token: me, text: "still not mine", refused: ErrLeaseHeld, held: true},
		{name: "a concept that is not a task", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedTyped(t, r, b, "notes/target", typePlaybook, okf.StatusStable)
			return arranged{id, "notes/target"}
		}, token: me, text: "not a task", refused: ErrNotFound},
		{name: "another path", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/elsewhere")
			return arranged{id, "tasks/somewhere-else"}
		}, token: me, text: "the wrong file", refused: ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.arrange(t)
			path := c.path
			if path == "" {
				path = got.path
			}
			before := versionOf(t, r, got.task)
			rows := auditRowsOf(t, r, ActionTaskNote)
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
				assert.Equal(t, rows+1, auditRowsOf(t, r, ActionTaskNote), "one row, under the lane")
			} else {
				require.ErrorIs(t, err, c.refused)
				assert.Empty(t, notesOf(t, r, got.task), "a refused note is not there")
				assert.Equal(t, rows, auditRowsOf(t, r, ActionTaskNote), "a refused note writes no row")
				var held *LeaseHeldError
				if c.held {
					require.ErrorAs(t, err, &held)
					assert.Equal(t, claimantHolder, held.Holder)
					assert.False(t, held.Until.IsZero())
					assert.Contains(t, err.Error(), claimantHolder)
				} else {
					assert.NotErrorAs(t, err, &held)
				}
			}
			assert.Equal(t, before, versionOf(t, r, got.task), "a note writes no version")
		})
	}
}

// The text's bound: one character at least, 2,000 at most, after trimming;
// longer is refused before anything is sent.
func TestAddTaskNoteTextBound(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "bound")
	task, _ := seedTask(t, r, b, "tasks/one")
	me := tokenID(1)
	cases := []struct {
		name    string
		text    string
		refused bool
	}{
		{name: "empty", text: "", refused: true},
		{name: "blank", text: " \n\t ", refused: true},
		{name: "one character", text: "x"},
		{name: "the most", text: strings.Repeat("ё", MaxTaskNoteText)},
		{name: "one too many", text: strings.Repeat("a", MaxTaskNoteText+1), refused: true},
	}
	var landed int
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := noted(t, r, b, task, "tasks/one", me, c.text)
			if c.refused {
				require.ErrorIs(t, err, ErrInvalidTaskNote)
				return
			}
			require.NoError(t, err)
			landed++
		})
	}
	notes := notesOf(t, r, task)
	require.Len(t, notes, 2)
	assert.Equal(t, strings.Repeat("ё", MaxTaskNoteText), notes[0].Text, "newest first")
	assert.Equal(t, "x", notes[1].Text)
}

// The journal is newest first, by the node's own id; a page is one bound,
// and the next page starts at the last note shown.
func TestListTaskNotes(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "pages")
	task, _ := seedTask(t, r, b, "tasks/one")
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

	// The count is one read for the tasks it is asked about: by the task's
	// id, absent when the task has no note; no ids, no request.
	bare, _ := seedTask(t, r, b, "tasks/bare")
	counts, err := r.CountTaskNotes(ctx, []int64{task, bare, task + 1_000})
	require.NoError(t, err)
	assert.Equal(t, map[int64]int{task: 5}, counts)
	none, err := r.CountTaskNotes(ctx, []int64{bare})
	require.NoError(t, err)
	assert.Empty(t, none)
	noRequest, err := r.CountTaskNotes(ctx, nil)
	require.NoError(t, err)
	assert.Nil(t, noRequest)

	// The heads are the count and the newest note of each task — one note a
	// task, whatever the journal carries — absent when it has none.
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

// A task's delete drops its notes in the same request: the import's prune
// and the admin delete leave no note behind, with the task gone.
func TestTaskDeleteDropsItsNotes(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "dropped")

	// The prune takes back only what an import gave: one task carries the mark, the other none.
	one := concept(b.ID, "tasks/one", "tasks/one")
	one.Type = okf.TaskType
	made, err := r.UpsertConceptIf(ctx, one, actorImport, WriteOptions{Imported: true})
	require.NoError(t, err)
	task := made.ID
	kept, _ := seedTask(t, r, b, "tasks/kept")
	me := tokenID(1)
	for _, task := range []int64{task, kept} {
		_, err := noted(t, r, b, task, "tasks/"+map[int64]string{task: "one", kept: pathKept}[task], me, "a note")
		require.NoError(t, err)
	}
	require.Len(t, notesOf(t, r, task), 1)

	gone, held, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"tasks/kept"}, &AuditRow{Actor: "cli:import"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone)
	assert.Equal(t, int64(0), held)
	assert.Empty(t, notesOf(t, r, task), "the notes went with the task")
	assert.Len(t, notesOf(t, r, kept), 1, "the other task's journal stays")
	left, err := r.Rows(ctx, NewPage(helixdb.LabelTaskNote).Limit(5))
	require.NoError(t, err)
	assert.Len(t, left, 1, "no orphan behind the task")
	edges, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("bundle_id", b.ID).Props("$id", "path"))
	require.NoError(t, err)
	require.Len(t, edges, 1)
	assert.Equal(t, "tasks/kept", edges[0].Str("path"))
}

// A note is not OKF content: the bundle's concepts are what they were, and
// no file's content carries a note — an export writes none of it.
func TestTaskNoteIsNotOKFContent(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "plain")
	task, _ := seedTask(t, r, b, "tasks/one")
	_, err := noted(t, r, b, task, "tasks/one", tokenID(1), "the-journal-marker")
	require.NoError(t, err)

	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("bundle_id", b.ID).Props("$id", "path", "content", "body"))
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "tasks/one", rows[0].Str("path"))
	for _, prop := range []string{"content", "body"} {
		assert.NotContains(t, rows[0].Str(prop), "the-journal-marker", prop)
	}
	typed, err := r.ListConceptsByType(ctx, "plain", okf.TaskType, TypedQuery{})
	require.NoError(t, err)
	require.Len(t, typed, 1)
}

// A claim reads the head of the journal back in its own request: the newest
// notes of the task it took, at most ten; a task with none answers the
// lease it answered before (Notes nil), and a claim that lost answers
// nothing of the journal.
func TestClaimReadsTheJournalBack(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "back")
	task, _ := seedTask(t, r, b, "tasks/one")
	bare, _ := seedTask(t, r, b, "tasks/bare")
	me := tokenID(1)

	got, ok, err := r.ClaimTaskRow(ctx, bare, me, claimantWorker, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Nil(t, got.Notes, "a task with no journal answers as before")

	for i := range 12 {
		_, err := noted(t, r, b, task, "tasks/one", me, "note "+string(rune('1'+i)))
		require.NoError(t, err)
	}
	got, ok, err = r.ClaimTaskRow(ctx, task, me, claimantWorker, testLease)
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
	lost, ok, err := r.ClaimTaskRow(ctx, task, tokenID(2), "another", testLease)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Nil(t, lost.Notes)
}

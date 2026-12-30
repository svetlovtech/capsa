package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A holder closes a task with its last note in one call: the note is in the journal as task_note leaves
// it — the journal's newest, never in the content — and the transition is one version after it, the lease
// released; two rows stand, the note's and the transition's, identifiers alone. Both forms write it. A
// foreign token and a token that never claimed write neither: no note, no row, no version. A text that is
// no note refuses the call before anything is read.
func TestCloseCarriesItsLastNoteAndWritesTwoRows(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 10 * time.Minute})
	svc := f.svc
	a, rival := token(t, svc, store.ScopeWrite), token(t, svc, store.ScopeWrite)
	const note = "Steps 1–3 verified; the release notes are written."

	// Complete with a note.
	_, err := svc.TaskCreate(t.Context(), a, f.slug, TaskInput{Path: taskPathA, Title: "a", Body: "## Work\n\ndo it"})
	require.NoError(t, err)
	claimed, err := svc.ClaimTask(t.Context(), a, f.slug, taskPathA, "")
	require.NoError(t, err)
	older, err := svc.NoteTask(t.Context(), a, f.slug, taskPathA, "working on it")
	require.NoError(t, err)
	audit := auditEntries(t, f.repo)
	notes, closes := rowsOf(audit, store.ActionTaskNote, taskPathA), rowsOf(audit, store.ActionTaskComplete, taskPathA)

	out, err := svc.CompleteTaskWithNote(t.Context(), a, f.slug, taskPathA, "  "+note+"  ")
	require.NoError(t, err)
	require.NotNil(t, out.Note, "the close answers the note it wrote")
	assert.Equal(t, note, out.Note.Text, "trimmed")
	assert.Equal(t, a.ID, out.Note.Actor)
	assert.Greater(t, out.Note.ID, older.ID, "after the note under the claim: the journal's newest")
	assert.Equal(t, okf.TaskDone, out.Status)
	assert.Equal(t, claimed.Version+1, out.Version, "one version: the transition's")
	_, has := f.lease(t, taskPathA)
	assert.False(t, has, "the lease is released after, as before")
	audit = auditEntries(t, f.repo)
	assert.Equal(t, notes+1, rowsOf(audit, store.ActionTaskNote, taskPathA), "one row: the note's own")
	assert.Equal(t, closes+1, rowsOf(audit, store.ActionTaskComplete, taskPathA), "one row: the transition's own")
	for _, action := range []string{store.ActionTaskNote, store.ActionTaskComplete} {
		row := mustAudit(t, f.repo, action, taskPathA)
		assert.NotContains(t, string(row.Detail), note, "%s carries identifiers, never the text", action)
	}
	page := mustNotes(t, svc, a, taskPathA)
	require.Len(t, page, 2)
	assert.Equal(t, *out.Note, page[0], "the closing note, first")
	for _, v := range f.versions(t, taskPathA) {
		assert.NotContains(t, v.Content, note, "the note is never in the content")
	}

	// Fail with a reason and a note: the reason is the outcome, the note the journal's.
	_, err = svc.TaskCreate(t.Context(), a, f.slug, TaskInput{Path: taskPathB, Title: "b", Body: "## Work\n\ndo it"})
	require.NoError(t, err)
	claimed, err = svc.ClaimTask(t.Context(), a, f.slug, taskPathB, "")
	require.NoError(t, err)
	audit = auditEntries(t, f.repo)
	notes, fails := rowsOf(audit, store.ActionTaskNote, taskPathB), rowsOf(audit, store.ActionTaskFail, taskPathB)
	out, err = svc.FailTaskWithNote(t.Context(), a, f.slug, taskPathB, "the fixture is missing", note)
	require.NoError(t, err)
	require.NotNil(t, out.Note)
	assert.Equal(t, okf.TaskFailed, out.Status)
	assert.Equal(t, claimed.Version+1, out.Version)
	assert.Contains(t, f.get(t, taskPathB).Content, "the fixture is missing", "the reason is the outcome")
	audit = auditEntries(t, f.repo)
	assert.Equal(t, notes+1, rowsOf(audit, store.ActionTaskNote, taskPathB))
	assert.Equal(t, fails+1, rowsOf(audit, store.ActionTaskFail, taskPathB))
	assert.Len(t, mustNotes(t, svc, a, taskPathB), 1)

	// A foreign token and a token that never claimed: refused, and nothing is written.
	_, err = svc.TaskCreate(t.Context(), a, f.slug, TaskInput{Path: "tasks/c", Title: "c"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), a, f.slug, "tasks/c", "")
	require.NoError(t, err)
	audit = auditEntries(t, f.repo)
	notes, closes = rowsOf(audit, store.ActionTaskNote, "tasks/c"), rowsOf(audit, store.ActionTaskComplete, "tasks/c")
	_, err = svc.CompleteTaskWithNote(t.Context(), rival, f.slug, "tasks/c", "a foreign word")
	require.ErrorIs(t, err, ErrForbidden)
	_, err = svc.TaskCreate(t.Context(), rival, f.slug, TaskInput{Path: "tasks/d", Title: "never claimed"})
	require.NoError(t, err)
	_, err = svc.FailTaskWithNote(t.Context(), rival, f.slug, "tasks/d", "why", "never held")
	require.ErrorIs(t, err, ErrTaskNotClaimed)
	audit = auditEntries(t, f.repo)
	assert.Equal(t, notes, rowsOf(audit, store.ActionTaskNote, "tasks/c"), "no row")
	assert.Equal(t, closes, rowsOf(audit, store.ActionTaskComplete, "tasks/c"), "no row")
	assert.Empty(t, mustNotes(t, svc, a, "tasks/c"), "no note in the journal")
	assert.Empty(t, mustNotes(t, svc, a, "tasks/d"), "no note in the journal")
	assert.Equal(t, okf.TaskInProgress, f.get(t, "tasks/c").Status, "no transition")

	// A text that is no note: refused before anything is read. An empty one is none.
	for _, text := range []string{"   ", strings.Repeat("я", store.MaxTaskNoteText+1)} {
		_, err = svc.CompleteTaskWithNote(t.Context(), a, f.slug, "tasks/c", text)
		require.ErrorIs(t, err, ErrInvalidTask)
	}
	plain, err := svc.CompleteTaskWithNote(t.Context(), a, f.slug, "tasks/c", "")
	require.NoError(t, err)
	assert.Nil(t, plain.Note, "no note without a text")
	assert.Equal(t, okf.TaskDone, plain.Status)
	assert.Len(t, mustNotes(t, svc, a, "tasks/c"), 0)
}

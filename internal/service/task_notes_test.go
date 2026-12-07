package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The task journal through the service: the holder's note lands, another
// token's is refused with the holder and the end named, a claim carries the
// head of the journal back, a page reads newest first, and the audit row
// carries identifiers — never the text.
func TestTaskNotesThroughTheService(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 10 * time.Minute})
	svc, repo := f.svc, f.repo
	worker := token(t, svc, store.ScopeWrite)
	rival := token(t, svc, store.ScopeWrite)
	reader := token(t, svc, store.ScopeRead)
	_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: taskPathA, Title: "a", Body: "do a"})
	require.NoError(t, err)

	// An open task, nobody holds it: a note lands, and the audit row names
	// the task and the token — not the text.
	first, err := svc.NoteTask(t.Context(), worker, "kb", taskPathA, "  stopped at step two  ")
	require.NoError(t, err)
	assert.Equal(t, "stopped at step two", first.Text, "trimmed")
	assert.Equal(t, worker.ID, first.Actor)
	assert.Positive(t, first.ID)
	row := mustAudit(t, repo, store.ActionTaskNote, taskPathA)
	assert.Equal(t, worker.Name, row.Actor)
	assert.NotContains(t, string(row.Detail), "stopped at step two", "a note's text is content")

	// The bound of the text: empty and too long are a bad request, named
	// as every invalid task request is.
	for name, text := range map[string]string{
		"empty":     "  \n ",
		"too long":  strings.Repeat("н", store.MaxTaskNoteText+1),
		"the bound": strings.Repeat("a", store.MaxTaskNoteText),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.NoteTask(t.Context(), worker, "kb", taskPathA, text)
			if name == "the bound" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, ErrInvalidTask)
		})
	}
	_, err = svc.NoteTask(t.Context(), reader, "kb", taskPathA, "x")
	require.ErrorIs(t, err, ErrForbidden, "a note is a write")
	_, err = svc.NoteTask(t.Context(), worker, "nowhere", taskPathA, "x")
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.NoteTask(t.Context(), worker, "kb", "tasks/ghost", "x")
	require.ErrorIs(t, err, store.ErrNotFound)

	// The holder notes freely; another token's note is refused with the
	// holder and the end named, and nothing was written for it.
	claimed, err := svc.ClaimTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)
	require.Len(t, claimed.Notes, 2, "the head of the journal rides the claim's own request: the two notes written before, newest first")
	assert.Equal(t, first.ID, claimed.Notes[1].ID)
	assert.Equal(t, taskPathA, claimed.Path)
	_, err = svc.NoteTask(t.Context(), rival, "kb", taskPathA, "rival's word")
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	assert.Contains(t, err.Error(), worker.Name)
	assert.Contains(t, err.Error(), claimed.LeaseExpiresAt.UTC().Format(time.RFC3339), "the end is named")
	_, err = svc.NoteTask(t.Context(), worker, "kb", taskPathA, "the holder's third")
	require.NoError(t, err)

	// A page of the journal: newest first, the next page after the last
	// note's id.
	notes, err := svc.ListTaskNotes(t.Context(), worker, "kb", taskPathA, TaskNotesInput{})
	require.NoError(t, err)
	require.Len(t, notes, 3)
	assert.Equal(t, "the holder's third", notes[0].Text)
	assert.Greater(t, notes[0].ID, notes[1].ID)
	assert.Equal(t, "stopped at step two", notes[2].Text)
	page, err := svc.ListTaskNotes(t.Context(), worker, "kb", taskPathA, TaskNotesInput{Before: notes[1].ID})
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, notes[2].ID, page[0].ID)
	_, err = svc.ListTaskNotes(t.Context(), worker, "kb", "tasks/ghost", TaskNotesInput{})
	require.ErrorIs(t, err, store.ErrNotFound)
	// Reading the journal takes the read scope alone.
	notes, err = svc.ListTaskNotes(t.Context(), reader, "kb", taskPathA, TaskNotesInput{})
	require.NoError(t, err)
	assert.Len(t, notes, 3)
}

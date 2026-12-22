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

// The task journal through the service: the holder's note lands, another token's is refused with
// the holder and the end named, a claim carries the head of the journal back, a page reads newest
// first, and the audit row carries identifiers — never the text.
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
	assert.False(t, first.Renewed, "nobody holds the task: the note renews no lease")
	assert.Nil(t, first.LeaseUntil)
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
	third, err := svc.NoteTask(t.Context(), worker, "kb", taskPathA, "the holder's third")
	require.NoError(t, err)
	assert.True(t, third.Renewed, "the holder's note renews its live lease")
	require.NotNil(t, third.LeaseUntil)
	assert.WithinDuration(t, time.Now().Add(10*time.Minute), *third.LeaseUntil, time.Minute, "to now + the lease's length")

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

// A note by the holder renews the live lease in the note's own request, to the lease's full length, and its row
// says so; the task's listing reads the new end and writes no version. A lease that ran out is not renewed — its
// holder claims again like anyone else — and the note still lands.
func TestTaskNoteRenewsTheHoldersLiveLease(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 10 * time.Minute})
	svc, repo := f.svc, f.repo
	worker := token(t, svc, store.ScopeWrite)
	_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: taskPathA, Title: "a"})
	require.NoError(t, err)

	// An open task: the row of the note says no renewal.
	_, err = svc.NoteTask(t.Context(), worker, "kb", taskPathA, "before the claim")
	require.NoError(t, err)
	row := mustAudit(t, repo, store.ActionTaskNote, taskPathA)
	assert.Equal(t, mustKey(t, row.Detail, "renewed"), nil, "no lease, nothing renewed")

	claimed, err := svc.ClaimTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)
	version := claimed.Version
	noted, err := svc.NoteTask(t.Context(), worker, "kb", taskPathA, "halfway")
	require.NoError(t, err)
	require.NotNil(t, noted.LeaseUntil)
	assert.GreaterOrEqual(t, noted.LeaseUntil.Sub(claimed.LeaseExpiresAt), time.Duration(0), "the end moves on, never back")
	// The lease as the board reads it is the renewed one, and the task is at the version the claim wrote.
	tasks, _, err := svc.ListTasks(t.Context(), worker, "kb", TaskFilter{Status: okf.TaskInProgress})
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	require.NotNil(t, tasks[0].Lease)
	assert.WithinDuration(t, *noted.LeaseUntil, tasks[0].Lease.ExpiresAt, time.Second)
	assert.Equal(t, version, tasks[0].Version, "a note writes no version, a renewal neither")
	row = mustAudit(t, repo, store.ActionTaskNote, taskPathA)
	assert.Equal(t, true, mustKey(t, row.Detail, "renewed"), "the row says the note renewed the lease")
	assert.Equal(t, noted.LeaseUntil.UTC().Format(time.RFC3339), mustKey(t, row.Detail, "lease_until"), "and its end")

	// A lease that ran out is left alone: the note lands and renews nothing.
	f.leaseSince(t, 20*time.Minute, -time.Minute)
	late, err := svc.NoteTask(t.Context(), worker, "kb", taskPathA, "too late")
	require.NoError(t, err)
	assert.False(t, late.Renewed, "a ran-out lease is not renewed")
	assert.Nil(t, late.LeaseUntil)
	assert.Equal(t, "too late", late.Text)
	row = mustAudit(t, repo, store.ActionTaskNote, taskPathA)
	assert.Equal(t, nil, mustKey(t, row.Detail, "renewed"))
}

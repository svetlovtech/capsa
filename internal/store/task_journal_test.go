package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withEntryAndNote is a task with an entry of its journal and a note behind
// it — two nodes behind the one HAS_NOTE edge, of two labels — and the note.
func withEntryAndNote(t *testing.T, r *Repo, b *Bundle, path string) (task int64, note TaskNote) {
	t.Helper()
	task, _ = seedTask(t, r, b, path)
	me := tokenID(1)
	_, err := writeEntry(t, r, b, path+"/"+entryName, me, UnderTask{ConceptID: task, Path: path}, &WriteOptions{})
	require.NoError(t, err)
	note, err = noted(t, r, b, task, path, me, "where it stopped")
	require.NoError(t, err)
	require.Len(t, entriesOf(t, r, task), 2, "the entry and the note stand behind the edge")
	return task, note
}

// A claim's journal is the notes alone. An entry stands behind the same
// HAS_NOTE edge as a note, and the head a claim reads back — what task_claim
// shows — never leads with it: with an empty text and a zero time, it would
// read as a note.
func TestAClaimReadsTheJournalsNotesAlone(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "claims")
	task, note := withEntryAndNote(t, r, b, "tasks/one")

	got, ok, err := r.ClaimTaskRow(t.Context(), task, tokenID(2), claimantHolder, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, got.Notes, 1, "the note alone: an entry is no note")
	assert.Equal(t, note.ID, got.Notes[0].ID)
	assert.Equal(t, note.Actor, got.Notes[0].Actor)
	assert.Equal(t, "where it stopped", got.Notes[0].Text)
	assert.True(t, note.At.Equal(got.Notes[0].At), "as it is stored")
}

// A page of a journal is the notes alone, and so are the count and the head
// the board reads: an entry stands behind the same HAS_NOTE edge as a note
// and is none.
func TestAJournalIsReadAsNotesAlone(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "pages")
	task, note := withEntryAndNote(t, r, b, "tasks/one")

	page, err := r.ListTaskNotes(t.Context(), task, 0, 0)
	require.NoError(t, err)
	require.Len(t, page, 1, "the note alone")
	assert.Equal(t, note.ID, page[0].ID)
	assert.Equal(t, "where it stopped", page[0].Text)

	counts, err := r.CountTaskNotes(t.Context(), []int64{task})
	require.NoError(t, err)
	assert.Equal(t, map[int64]int{task: 1}, counts, "an entry is not counted")

	counts, heads, err := r.TaskNoteHeads(t.Context(), []int64{task})
	require.NoError(t, err)
	assert.Equal(t, map[int64]int{task: 1}, counts)
	require.Len(t, heads, 1)
	assert.Equal(t, note.ID, heads[task].ID, "the newest of the journal is the note")
	assert.Equal(t, "where it stopped", heads[task].Text)
}

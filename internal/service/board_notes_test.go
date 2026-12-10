package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A card's last_note is a note, and its count counts notes: an entry of the
// journal stands behind the same HAS_NOTE edge and is neither — with an
// empty text and a zero time, it would read on the board as the newest note.
func TestTheBoardsLastNoteIsANoteAlone(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	worker := token(t, svc, store.ScopeWrite)
	_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: taskPathA, Title: "a", Body: "do a"})
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), worker, "kb", entryPathA, entryFile(taskPathA, "first"), MustNotExist())
	require.NoError(t, err)
	note, err := svc.NoteTask(t.Context(), worker, "kb", taskPathA, "where it stopped")
	require.NoError(t, err)
	assert.Equal(t, 2, f.notesOf(t, taskPathA), "the entry and the note stand behind the edge")

	board, err := svc.TaskBoard(t.Context(), worker, "kb", 0)
	require.NoError(t, err)
	var card *BoardCard
	for _, l := range board.Lanes {
		for i := range l.Cards {
			if l.Cards[i].Path == taskPathA {
				card = &l.Cards[i]
			}
		}
	}
	require.NotNil(t, card, "the task is on the board")
	require.NotNil(t, card.LastNote, "the journal's newest note is on the card")
	assert.Equal(t, note.ID, card.LastNote.ID)
	assert.Equal(t, "where it stopped", card.LastNote.Text, "the note, not an entry: an empty text")
	assert.Equal(t, 1, card.Notes, "an entry is not a note of the count")
}

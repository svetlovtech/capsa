package tasks

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/sdk"
)

// noted keeps the journal's head inside claimNotesBytes: the newest whole notes that fit, the next
// cut to what fits — never splitting a character — and nothing older after it.
func TestNotedFitsTheByteBudgetOfNotes(t *testing.T) {
	assert.Nil(t, noted(nil), "no notes, no field")
	head := make([]store.TaskNote, 0, 40)
	for i := range 40 {
		head = append(head, store.TaskNote{ID: int64(i + 1), At: time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC), Actor: "worker", Text: strings.Repeat("мир", 80)})
	}
	got := noted(head)
	require.Greater(t, len(got), 1)
	assert.Less(t, len(got), len(head), "not every note fits")
	assert.LessOrEqual(t, sdk.JSONBytes(got), claimNotesBytes)
	for i := range got[:len(got)-1] {
		assert.Equal(t, head[i].Text, got[i].Text, "the newest come whole, in order")
		assert.False(t, got[i].Truncated)
	}
	last := got[len(got)-1]
	assert.True(t, last.Truncated)
	assert.True(t, utf8.ValidString(last.Text), "a cut never splits a character")
	assert.Less(t, len(last.Text), len(head[len(got)-1].Text))
	assert.Greater(t, sdk.JSONBytes(append(got[:len(got)-1:len(got)-1], taskNoteView{ID: last.ID, At: last.At, Actor: last.Actor, Text: head[len(got)-1].Text})), claimNotesBytes, "the last one whole would not fit")
	short := noted([]store.TaskNote{{ID: 1, Text: "fine"}})
	assert.Equal(t, []taskNoteView{{ID: 1, Text: "fine"}}, short)
}

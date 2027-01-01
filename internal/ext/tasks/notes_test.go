package tasks

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/sdk"
)

// noted keeps the journal's head inside claimNotesBytes: the newest whole notes that fit, the next
// cut to what fits — never splitting a character — and nothing older after it.
func TestNotedFitsTheByteBudgetOfNotes(t *testing.T) {
	assert.Nil(t, noted(nil, claimNotesBytes), "no notes, no field")
	head := make([]store.TaskNote, 0, 40)
	for i := range 40 {
		head = append(head, store.TaskNote{ID: int64(i + 1), At: time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC), Actor: "worker", Text: strings.Repeat("мир", 80)})
	}
	got := noted(head, claimNotesBytes)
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
	short := noted([]store.TaskNote{{ID: 1, Text: "fine"}}, claimNotesBytes)
	assert.Equal(t, []taskNoteView{{ID: 1, Text: "fine"}}, short)
}

// A claim's answer stands under the door's budget with a journal of notes: the head of the journal is
// fitted to what the budget leaves beside the task's own fields — the subtraction the content's window
// makes — and the answer as it encodes stays under it.
func TestAClaimsNotesFitTheDoorsBudget(t *testing.T) {
	tl := &tools{door: fixedDoor{Server: mcp.New(nil, &mcp.Options{MaxResultBytes: 1024})}}
	at := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	notes := make([]store.TaskNote, 0, 5)
	for i := range 5 {
		notes = append(notes, store.TaskNote{ID: int64(i + 1), At: at, Actor: "worker", Text: strings.Repeat("stop", 100)})
	}
	task := &service.ClaimedTask{ConceptView: &service.ConceptView{Bundle: "ops", Path: "tasks/one",
		Title: "One", Status: "in_progress", Version: 3, Content: strings.Repeat("work", 2000)},
		Holder: "holder", Session: "s-1", ClaimedAt: at, LeaseExpiresAt: at.Add(time.Hour), Notes: notes}
	out := tl.claimed(task, nil)
	require.NotNil(t, out)
	size := sdk.JSONBytes(taskClaimOutput{Task: out})
	assert.Less(t, size, tl.door.MaxResultBytes(), "the answer encodes %d bytes, over the door's budget", size)
	assert.NotEmpty(t, out.Notes, "the journal's head is answered, cut as it must")
	assert.LessOrEqual(t, sdk.JSONBytes(out.Notes), claimNotesBytes, "the notes stay within their own allowance")

	// A bound that does not hold one record's own keys — the id, the stamps and the truncated
	// marker, whatever its text — holds no note at all: the head is answered without the journal,
	// never with a record that alone pushes the answer over the budget.
	task = &service.ClaimedTask{ConceptView: &service.ConceptView{Bundle: "ops", Path: "tasks/one",
		Title: strings.Repeat("t", 664), Status: "in_progress", Version: 3, Content: strings.Repeat("work", 2000)},
		Holder: "holder", Session: "s-1", ClaimedAt: at, LeaseExpiresAt: at.Add(time.Hour),
		Notes: []store.TaskNote{{ID: 1, At: at, Actor: "worker", Text: "x"}}}
	out = tl.claimed(task, nil)
	require.NotNil(t, out)
	size = sdk.JSONBytes(taskClaimOutput{Task: out})
	assert.Less(t, size, tl.door.MaxResultBytes(), "the answer encodes %d bytes, over the door's budget", size)
	assert.Empty(t, out.Notes, "a record its own keys alone push over the bound is not answered")
}

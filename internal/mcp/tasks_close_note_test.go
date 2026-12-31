package mcp

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A complete or a fail carries the task's last note in one call: the answer names the note it wrote
// and the status; the next claim of a reopened task reads the note first. A note with another action is
// invalid, nothing written; a token that never claimed writes neither; a read token is refused.
func TestTaskUpdateCloseCarriesItsLastNote(t *testing.T) {
	f := newFixture(t)
	a := f.endpoint(t, f.plain[tokenWriter])
	const path = "tasks/close-note"
	a.must(toolTaskCreate, fmt.Sprintf(`{"bundle":"ops","title":"Close","path":%q,"body":"## Work\\n\\ndo it"}`, path))
	a.must(toolTaskClaim, fmt.Sprintf(`{"bundle":"ops","path":%q}`, path))

	// The schema cannot refuse the mix of two optional properties: a note with another
	// action is invalid, and the task is as it was.
	for _, action := range []string{"release", "cancel", "assign", "reopen", "seen", "declined"} {
		text := a.fails(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":%q,"note":"where I stopped"}`, path, action))
		assert.Contains(t, text, "note goes with action complete or fail alone", action)
	}
	held := a.must(toolTaskClaim, fmt.Sprintf(`{"bundle":"ops","path":%q}`, path))
	assert.Equal(t, true, held["renewed"], "the claim still stands, renewed: nothing was written")

	// A token that never claimed, and a read token: no note, no transition.
	assert.Contains(t, f.endpoint(t, f.plain[tokenAdmin]).fails(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"complete","note":"a foreign word"}`, path)), "held by another token")
	assert.Contains(t, f.endpoint(t, f.plain[tokenReader]).fails(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"complete","note":"a reader's word"}`, path)), "write")

	// Complete with the note: the status and the note in the answer, the text not echoed.
	out := a.must(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"complete","note":"  steps 1-3 verified  "}`, path))
	assert.Equal(t, "done", out["status"])
	note, ok := out["note"].(map[string]any)
	require.True(t, ok, "the answer names the note: %v", out)
	assert.Positive(t, note["id"])
	assert.Contains(t, note, "at")
	assert.Len(t, out, 5, "bundle, path, status, version and the note")
	assert.NotContains(t, fmt.Sprint(out), "steps 1-3", "the text is the caller's own; the answer does not echo it")

	// Reopened, the next claim reads the note first, and fails with a reason and a note of its own.
	b := f.endpoint(t, f.plain[tokenAdmin])
	a.must(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"reopen"}`, path))
	claimed := b.must(toolTaskClaim, fmt.Sprintf(`{"bundle":"ops","path":%q}`, path))
	notes, ok := claimed["task"].(map[string]any)["notes"].([]any)
	require.True(t, ok, "the claim carries the journal's head: %v", claimed)
	require.Len(t, notes, 1)
	first := notes[0].(map[string]any)
	assert.Equal(t, "steps 1-3 verified", first["text"], "trimmed")
	assert.EqualValues(t, note["id"], first["id"])
	out = b.must(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"fail","reason":"the fixture is missing","note":"where it stopped"}`, path))
	assert.Equal(t, "failed", out["status"])
	second, ok := out["note"].(map[string]any)
	require.True(t, ok, "the answer names the note: %v", out)
	assert.NotEqualValues(t, note["id"], second["id"], "another note")
	// The bound is the schema's own; a plain close answers no note.
	a.must(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"reopen"}`, path))
	b.must(toolTaskClaim, fmt.Sprintf(`{"bundle":"ops","path":%q}`, path))
	assert.Contains(t, b.fails(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"complete","note":"   "}`, path)), "1 to 2000 characters")
	out = b.must(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"complete"}`, path))
	_, has := out["note"]
	assert.False(t, has, "no note, no field: the answer of before")
}

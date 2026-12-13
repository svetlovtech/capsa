package mcp

import (
	"fmt"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A release carries a handoff: the answer names the note it wrote, the next
// claim reads it first, and a handoff with another action is invalid —
// nothing written. A release without one answers as before: no note.
func TestTaskUpdateReleaseCarriesAHandoff(t *testing.T) {
	f := newFixture(t)
	a := f.endpoint(t, f.plain[tokenWriter])
	const path = "tasks/handoff"
	a.must(toolTaskCreate, fmt.Sprintf(`{"bundle":"ops","title":"Handoff","path":%q}`, path))
	a.must(toolTaskClaim, fmt.Sprintf(`{"bundle":"ops","path":%q}`, path))

	// The schema cannot refuse the mix of two optional properties: a
	// handoff with another action is invalid, and the task is as it was.
	for _, action := range []string{"complete", "fail", "cancel", "reopen"} {
		text := a.fails(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":%q,"handoff":"where I stopped"}`, path, action))
		assert.Contains(t, text, "handoff goes with action release alone", action)
		assert.Contains(t, text, action)
	}
	held := a.must(toolTaskClaim, fmt.Sprintf(`{"bundle":"ops","path":%q}`, path))
	assert.Equal(t, true, held["renewed"], "the claim still stands, renewed: nothing was written")

	// The release with a handoff: the version, and the note in the answer.
	out := a.must(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"release","handoff":"  steps 1-3 verified; next: the migration  "}`, path))
	assert.Equal(t, "open", out["status"])
	note, ok := out["note"].(map[string]any)
	require.True(t, ok, "the answer names the note: %v", out)
	assert.Positive(t, note["id"])
	assert.Contains(t, note, "at")
	assert.Len(t, out, 5, "bundle, path, status, version and the note: the text is not echoed")
	assert.NotContains(t, fmt.Sprint(out), "steps 1-3", "the text is the caller's own; the answer does not echo it")

	// The next holder reads it first, on the claim.
	b := f.endpoint(t, f.plain[tokenAdmin])
	claimed := b.must(toolTaskClaim, fmt.Sprintf(`{"bundle":"ops","path":%q}`, path))
	notes, ok := claimed["task"].(map[string]any)["notes"].([]any)
	require.True(t, ok, "the claim carries the journal's head: %v", claimed)
	require.Len(t, notes, 1)
	first := notes[0].(map[string]any)
	assert.Equal(t, "steps 1-3 verified; next: the migration", first["text"], "trimmed")
	assert.EqualValues(t, note["id"], first["id"])

	// A retry after that claim changes nothing; and the bound is the
	// schema's own, refused in capsa's words.
	assert.Contains(t, a.fails(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"release","handoff":"late"}`, path)), "held by another token")
	assert.Contains(t, a.fails(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"release","handoff":%q}`, path, strings.Repeat("a", 2001))), "Error: "+toolTaskUpdate+": handoff: 2001 characters, at most 2000")
	b.must(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"release"}`, path))
	out = a.must(toolTaskUpdate, fmt.Sprintf(`{"bundle":"ops","path":%q,"action":"cancel"}`, path))
	_, has := out["note"]
	assert.False(t, has, "no handoff, no note: the answer of before")
}

// The handler takes its input by pointer, and the SDK gives a pointer input nil
// when a call carries no arguments: no input reads as the zero value. The
// schema's required fields keep such a call from the handler over a transport,
// so the handler is asked directly. The answer is asked for too: an empty
// action is refused before the service is asked, so the server has none, and
// the test needs no store.
func TestTaskUpdateWithNoInputReadsAsEmpty(t *testing.T) {
	s := New(nil, &Options{})
	s.fixed = &store.Token{Name: tokenWriter, Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, c := range []struct {
		name string
		in   *taskUpdateInput
	}{{"no input", nil}, {"an empty input", new(taskUpdateInput)}} {
		res, out, err := s.taskUpdate(t.Context(), nil, c.in)
		require.NoError(t, err, c.name)
		assert.Empty(t, out, c.name)
		require.NotNil(t, res, c.name)
		assert.True(t, res.IsError, c.name)
		require.Len(t, res.Content, 1, c.name)
		assert.Equal(t, `Error: task_update: unknown action ""`, res.Content[0].(*gomcp.TextContent).Text, c.name)
	}
}

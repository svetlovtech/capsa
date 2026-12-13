package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A conflict file is the watch's own or a person's: the watch's is written over by the next conflict on the
// same note — it says the last change — and a person's file of that name is never touched; the store's
// version goes under the first free name beside it. No line, no state and no error carries a content.
func TestWatchConflictFileIsNeverWrittenOverAPersons(t *testing.T) {
	st := watchSetup(t)
	w := st.watchOf(t, false, "")
	row := &change{Path: "notes/d", Actor: "mcp:agent", Version: 3}
	require.NoError(t, w.writeConflict("notes/d.md", row, []byte("the store's\n")))
	got, there := st.textOf(t, "notes/d.conflict.md")
	require.True(t, there)
	assert.Equal(t, "the store's version of a note\n", got, "the person's file stands")

	got, there = st.textOf(t, "notes/d.2.conflict.md")
	require.True(t, there)
	assert.Contains(t, got, "notes/d.md, as mcp:agent changed it before this pass.") // the row names who, not when
	assert.True(t, len(got) < 300)

	// The watch's own is written over, with the later change.
	row.Actor, row.Version = "admin:alice", 4
	require.NoError(t, w.writeConflict("notes/d.md", row, []byte("later\n")))
	got, _ = st.textOf(t, "notes/d.2.conflict.md")
	assert.Contains(t, got, "as admin:alice changed it before this pass.")
	assert.True(t, strings.HasSuffix(got, "-->\nlater\n"))
	got, _ = st.textOf(t, "notes/d.conflict.md")
	assert.Equal(t, "the store's version of a note\n", got)

	// A row the feed does not name — a first sync — says so and names nobody.
	require.NoError(t, w.writeConflict("a.md", nil, []byte("first\n")))
	got, _ = st.textOf(t, "a.conflict.md")
	assert.Contains(t, got, "a.md, as the store changed it before this pass.")
	// Nothing of it reaches a state: the state names a concept's files alone.
	_, stood := stateOf(t, st.statePath())
	assert.False(t, stood)
}

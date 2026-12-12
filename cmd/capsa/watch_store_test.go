package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// textOf is a file of the folder, and whether it is there.
func (st *watchStand) textOf(t *testing.T, name string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(st.dir, filepath.FromSlash(name)))
	if os.IsNotExist(err) {
		return "", false
	}
	require.NoError(t, err)
	return string(data), true
}

// syncSetup is a watch's stand after its first pass — the folder's two notes went to the store — and
// counts what is sent from there.
func syncSetup(t *testing.T) *watchStand {
	t.Helper()
	st := watchSetup(t)
	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	st.door.mu.Lock()
	st.door.feeds, st.door.exports, st.door.hits = nil, nil, 0
	st.door.mu.Unlock()
	return st
}

const (
	byAgent    = "---\ntype: Document\n---\n# A\n\nChanged by an agent over MCP.\n"
	byPerson   = "---\ntype: Document\n---\n# A\n\nChanged by the person in the folder.\n"
	newInStore = "---\ntype: Document\n---\n# C\n\nStored by an agent.\n"
)

// The store → the folder, the feed first. A concept the store holds and the folder lacks is written; one
// the store changed and the folder holds as the last pass left it is written over, as an editor saves;
// a file the person changed since the last pass is theirs and goes to the store; the store's own copy of
// what the watch last sent is written nowhere, so a file the person deleted stays deleted; a concept the
// store deleted keeps its file, and under --prune takes it to .trash/; a state lost is a whole export,
// compared file by file. Nothing that came from the store is sent back.
func TestWatchTakesFromTheStore(t *testing.T) {
	t.Run("a new concept is written and not sent back", func(t *testing.T) {
		st := syncSetup(t)
		st.door.hold(t, map[string]string{"c.md": newInStore}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "watch kb: from the store 1 written, 0 left, 0 taken to .trash/\nwatch kb: 0 sent, 3 unchanged, 0 failed, ")
		got, there := st.textOf(t, "c.md")
		require.True(t, there)
		assert.Equal(t, newInStore, got)
		state, ok := stateOf(t, st.statePath())
		require.True(t, ok)
		assert.Equal(t, st.sumOf(t, "c.md"), state.Files["c.md"], "the state holds the hash of what was written")
		assert.Equal(t, int64(3), state.Cursor, "the cursor is the head of the export")
		st.close()
		hits, _, _ := st.door.kept()
		assert.Equal(t, 0, hits, "a file the store gave is not sent back")
		// The cursor of the first pass is the head before its own import: the feed is read from the start.
		assert.Equal(t, []string{"bundle=kb&limit=1000"}, st.door.feeds)
		assert.Equal(t, []string{"0"}, st.door.exports)
	})
	t.Run("the store's change is written over a file as the last pass left it", func(t *testing.T) {
		st := syncSetup(t)
		st.door.hold(t, map[string]string{"a.md": byAgent}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 1 written, 0 left")
		got, _ := st.textOf(t, "a.md")
		assert.Equal(t, byAgent, got)
		st.close()
		hits, _, _ := st.door.kept()
		assert.Equal(t, 0, hits)
	})
	t.Run("a file the person changed is left and goes to the store", func(t *testing.T) {
		st := syncSetup(t)
		st.put(t, map[string]string{"a.md": byPerson})
		st.door.hold(t, map[string]string{"a.md": byAgent}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 0 written, 1 left")
		got, _ := st.textOf(t, "a.md")
		assert.Equal(t, byPerson, got, "nothing of a person's is overwritten")
		st.close()
		hits, _, _ := st.door.kept()
		assert.Equal(t, 1, hits)
		assert.Equal(t, byPerson, st.door.lastHeld()["a.md"])
	})
	t.Run("the watch's own send is written nowhere", func(t *testing.T) {
		st := syncSetup(t)
		st.put(t, map[string]string{"a.md": ""})
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 0 written, 1 left")
		// The store changes another concept: its export does not bring the deleted file back.
		st.door.hold(t, map[string]string{"notes/b.md": "---\ntype: Document\n---\n# B\n\nEdited in the store.\n"}, nil)
		code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		_, there := st.textOf(t, "a.md")
		assert.False(t, there, "the person's delete stands")
		got, _ := st.textOf(t, "notes/b.md")
		assert.Contains(t, got, "Edited in the store.")
		st.close()
		hits, _, _ := st.door.kept()
		assert.Equal(t, 0, hits, "without --prune a file gone deprecates nothing")
	})
	t.Run("a delete in the store", func(t *testing.T) {
		st := syncSetup(t)
		st.door.hold(t, nil, []string{"notes/b"})
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 0 written, 1 left, 0 taken to .trash/")
		_, there := st.textOf(t, "notes/b.md")
		assert.True(t, there, "without --prune the file stays")
		_, trashed := st.textOf(t, ".trash/notes/b.md")
		assert.False(t, trashed)
		st.close()
		hits, _, _ := st.door.kept()
		assert.Zero(t, hits)

		st = syncSetup(t)
		st.door.hold(t, nil, []string{"notes/b"})
		code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once", "--prune")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 0 written, 0 left, 1 taken to .trash/")
		_, there = st.textOf(t, "notes/b.md")
		assert.False(t, there)
		got, trashed := st.textOf(t, ".trash/notes/b.md")
		require.True(t, trashed, "the file is in the trash, never erased")
		assert.Equal(t, watchFiles["notes/b.md"], got)
	})
	t.Run("a state lost is a whole export, file by file", func(t *testing.T) {
		st := syncSetup(t)
		require.NoError(t, os.Remove(st.statePath()))
		st.door.hold(t, map[string]string{"c.md": newInStore}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 1 written, 0 left")
		got, there := st.textOf(t, "c.md")
		require.True(t, there)
		assert.Equal(t, newInStore, got)
		st.close()
		hits, _, _ := st.door.kept()
		assert.Zero(t, hits, "a file whose bytes are the store's is not sent")
		assert.Equal(t, []string{"0"}, st.door.exports)
	})
	t.Run("the feed's refusal is the pass's", func(t *testing.T) {
		st := syncSetup(t)
		before, _ := stateOf(t, st.statePath())
		st.door.mu.Lock()
		st.door.own = 503
		st.door.mu.Unlock()
		st.door.hold(t, map[string]string{"c.md": newInStore}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitFail, code, out.stderr)
		assert.Contains(t, out.stderr, "the store's side is not answered")
		_, there := st.textOf(t, "c.md")
		assert.False(t, there)
		after, ok := stateOf(t, st.statePath())
		require.True(t, ok)
		assert.Equal(t, before, after, "the state is kept: the pass is taken again")
	})
}

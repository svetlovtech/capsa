package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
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
	st.door.feeds, st.door.exports, st.door.hits, st.door.asks = nil, nil, 0, 0
	st.door.mu.Unlock()
	return st
}

const (
	byAgent     = "---\ntype: Document\n---\n# A\n\nChanged by an agent over MCP.\n"
	byPerson    = "---\ntype: Document\n---\n# A\n\nChanged by the person in the folder.\n"
	newInStore  = "---\ntype: Document\n---\n# C\n\nStored by an agent.\n"
	lateInStore = "---\ntype: Document\n---\n# D\n\nStored by an agent, later.\n"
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
		assert.Contains(t, out.stderr, "watch kb: from the store 1 written, 0 conflicts, 0 left, 0 taken to .trash/\nwatch kb: 0 sent, 3 unchanged, 0 failed, ")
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
		assert.Contains(t, out.stderr, "from the store 1 written, 0 conflicts, 0 left")
		got, _ := st.textOf(t, "a.md")
		assert.Equal(t, byAgent, got)
		st.close()
		hits, _, _ := st.door.kept()
		assert.Equal(t, 0, hits)
	})
	t.Run("a file the person changed is a conflict: the store's beside, the folder's to the store", func(t *testing.T) {
		st := syncSetup(t)
		st.put(t, map[string]string{"a.md": byPerson})
		st.door.hold(t, map[string]string{"a.md": byAgent}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 0 written, 1 conflicts, 0 left")
		assert.Contains(t, out.stderr, "watch kb: 0 sent, 2 unchanged, 0 failed")
		got, _ := st.textOf(t, "a.md")
		assert.Equal(t, byPerson, got, "the person sees their file as they left it")
		beside, there := st.textOf(t, "a.conflict.md")
		require.True(t, there)
		assert.True(t, strings.HasPrefix(beside, watchConflictMark), "the first line is the watch's own")
		assert.Contains(t, beside, "a.md, as agent changed it at ")
		assert.True(t, strings.HasSuffix(beside, "-->\n"+byAgent), "the store's version follows the one line")
		puts := st.door.putsOf()
		require.Len(t, puts, 1, "the folder's version goes through the concept's door alone")
		assert.Equal(t, byPerson, puts[0].content)
		assert.Equal(t, 2, deref(puts[0].version), "with the version the store stands at")
		assert.Equal(t, "a.md", puts[0].name)
		st.close()
		hits, _, _ := st.door.kept()
		assert.Equal(t, 0, hits, "nothing else leaves: no archive")
		state, ok := stateOf(t, st.statePath())
		require.True(t, ok)
		assert.Equal(t, st.sumOf(t, "a.md"), state.Files["a.md"], "the state holds the person's bytes as known to the store")
	})
	t.Run("a file new on both sides is a conflict too", func(t *testing.T) {
		st := syncSetup(t)
		st.put(t, map[string]string{"c.md": "---\ntype: Document\n---\n# C\n\nWritten by the person.\n"})
		st.door.hold(t, map[string]string{"c.md": newInStore}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 0 written, 1 conflicts, 0 left")
		_, there := st.textOf(t, "c.conflict.md")
		assert.True(t, there, "the store's version is beside")
		puts := st.door.putsOf()
		require.Len(t, puts, 1)
		assert.Equal(t, 1, deref(puts[0].version))
		st.close()
	})
	t.Run("a third change is refused by the door and is the next pass's conflict", func(t *testing.T) {
		st := syncSetup(t)
		st.put(t, map[string]string{"a.md": byPerson})
		st.door.hold(t, map[string]string{"a.md": byAgent}, nil)
		before, _ := stateOf(t, st.statePath())
		st.door.mu.Lock()
		st.door.putRefuse = http.StatusConflict
		st.door.mu.Unlock()
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitFail, code, out.stderr)
		assert.Contains(t, out.stderr, "the store answers 409 for a.md — it changed again after the feed's row; no state is written")
		after, ok := stateOf(t, st.statePath())
		require.True(t, ok)
		assert.Equal(t, before, after, "the state is kept: the pass is taken again")
		got, _ := st.textOf(t, "a.md")
		assert.Equal(t, byPerson, got)
		// The door takes it on the next pass: the conflict is written again, over the watch's own file.
		st.door.mu.Lock()
		st.door.putRefuse = 0
		st.door.mu.Unlock()
		code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "1 conflicts")
		_, there := st.textOf(t, "a.conflict.md")
		assert.True(t, there)
		assert.Len(t, st.door.putsOf(), 2)
	})
	t.Run("the watch's own send is written nowhere", func(t *testing.T) {
		st := syncSetup(t)
		st.put(t, map[string]string{"a.md": ""})
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 0 written, 0 conflicts, 1 left")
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
		assert.Contains(t, out.stderr, "from the store 0 written, 0 conflicts, 1 left, 0 taken to .trash/")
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
		assert.Contains(t, out.stderr, "from the store 0 written, 0 conflicts, 0 left, 1 taken to .trash/")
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
		assert.Contains(t, out.stderr, "from the store 1 written, 0 conflicts, 0 left")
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
	t.Run("a Document's source the export carries is written under the Document's name", func(t *testing.T) {
		st := syncSetup(t)
		source := "%PDF-1.7 the file a Document's text was read from\n"
		digest := sha256.Sum256([]byte(source))
		sum := hex.EncodeToString(digest[:])
		st.door.hold(t, map[string]string{
			"d.md":                  "---\ntype: Document\nx-capsa-source-sha256: " + sum + "\n---\n# D\n\nRead from a file.\n",
			service.SourceName(sum): source,
		}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 2 written, 0 conflicts, 0 left, 0 taken to .trash/")
		got, there := st.textOf(t, "d.pdf")
		require.True(t, there, "the source is beside the Document's file, under its own name")
		assert.Equal(t, source, got)
		_, there = st.textOf(t, service.SourceName(sum))
		assert.False(t, there, "and never as an export names one")
		st.close()
	})
}

// The cursor moves when the export succeeded, and not before. A pass whose export fails after the feed named
// a change writes no state, and the watch's own cursor stands where the state's was: the pass after, on the
// same watch, reads the feed from the same place and asks the export for the same window — a change the feed
// named is not lost until the base changes again. The same holds after a base's move, when the whole export
// the 409 made the watch ask is what fails. A pass whose export is whole moves the cursor to the head the
// export named, and the pass after asks no export.
func TestWatchTakesTheStoreAgainAfterAFailedExport(t *testing.T) {
	for _, tt := range []struct {
		name string
		// refused is the ask of the export the door refuses with 503; 0 is none.
		refused int
		// moved stands for the base's move into a database of its own before the change: the export's door
		// refuses the cursor, and the watch asks the export whole.
		moved bool
	}{
		{"the export refused once: the pass after asks for the same window", 1, false},
		{"the export whole: the cursor is the head it named", 0, false},
		{"the base moved and the whole export refused once: both are asked again", 2, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st := syncSetup(t)
			// The state's cursor at a head: the store changed once, and a pass brought it.
			st.door.hold(t, map[string]string{"c.md": newInStore}, nil)
			code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
			require.Equal(t, exitOK, code, out.stderr)
			before, _ := stateOf(t, st.statePath())
			require.NotZero(t, before.Cursor, "the state's cursor stands at a head")
			if tt.moved {
				st.door.move()
			}
			// The store changes again: one row above the cursor, the move's beside it when the base moved.
			st.door.hold(t, map[string]string{"d.md": lateInStore}, nil)
			st.door.mu.Lock()
			head, since := st.door.head, strconv.FormatInt(before.Cursor, 10)
			st.door.exports = nil
			if tt.refused > 0 {
				st.door.exportDown = map[int]bool{tt.refused: true}
			}
			st.door.mu.Unlock()
			w := st.watchOf(t, false, "")
			// What one pass asks of the export: the window since the cursor, and the whole of the base
			// after the move's 409.
			asks := []string{since}
			if tt.moved {
				asks = append(asks, "")
			}

			_, err := w.pass(context.Background(), false)
			if tt.refused > 0 {
				require.Error(t, err, "the export's refusal ends the pass")
				assert.Contains(t, err.Error(), "503")
				after, ok := stateOf(t, st.statePath())
				require.True(t, ok)
				assert.Equal(t, before, after, "the state stands: the pass is taken again")
				assert.Equal(t, before.Cursor, w.state.Cursor, "and so does the watch's own cursor")
				_, there := st.textOf(t, "d.md")
				assert.False(t, there, "nothing of the refused export is written")
				assert.Equal(t, asks, st.door.exports, "the refused pass asked what it asks")
				asks = append(slices.Clone(asks), asks...)
				st.door.mu.Lock()
				st.door.exportDown = nil
				st.door.mu.Unlock()
				_, err = w.pass(context.Background(), false)
			}
			got, there := st.textOf(t, "d.md")
			assert.True(t, there, "the change the feed named is in the folder")
			assert.Equal(t, lateInStore, got)
			assert.Equal(t, asks, st.door.exports, "the export is asked again for the same window, and no other")
			require.NoError(t, err)
			state, ok := stateOf(t, st.statePath())
			require.True(t, ok)
			assert.Equal(t, head, state.Cursor, "the cursor is the head of the export")

			// The pass after: nothing changed, and no export is asked.
			_, err = w.pass(context.Background(), false)
			assert.ErrorContains(t, err, "nothing to send")
			assert.Equal(t, asks, st.door.exports, "the pass after asks no export")
			st.close()
		})
	}
}

// A base that moved into a database of its own: the export's door refuses every cursor below the move — a
// state's and a first sync's 0 alike — since what changed before the move is not in the feed it reads. The
// watch takes the store's side whole, as a lost state's: what changed before the move is written, a file
// the person changed is a conflict as anywhere, and from there the cursor stands above the move.
func TestWatchTakesTheStoreWholeAfterTheBaseMoved(t *testing.T) {
	t.Run("a state's cursor below the move: what changed before it is written", func(t *testing.T) {
		st := syncSetup(t)
		st.door.hold(t, map[string]string{"c.md": newInStore}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		before, _ := stateOf(t, st.statePath())
		require.NotZero(t, before.Cursor, "the state's cursor stands at a head")
		st.door.mu.Lock()
		st.door.exports = nil
		st.door.mu.Unlock()
		st.door.hold(t, map[string]string{"a.md": byAgent}, nil)
		st.door.move()
		code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 1 written, 0 conflicts, 0 left, 0 taken to .trash/")
		got, _ := st.textOf(t, "a.md")
		assert.Equal(t, byAgent, got)
		assert.Equal(t, []string{strconv.FormatInt(before.Cursor, 10), ""}, st.door.exports,
			"the cursor is refused; the export is asked again whole, with no cursor")
		after, ok := stateOf(t, st.statePath())
		require.True(t, ok)
		assert.Greater(t, after.Cursor, before.Cursor, "the cursor is the head of the whole export")
		// The pass after asks no export: the cursor stands above the move and nothing changed.
		st.door.mu.Lock()
		st.door.exports = nil
		st.door.mu.Unlock()
		code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Empty(t, st.door.exports)
		assert.NotContains(t, out.stderr, "from the store")
		st.close()
	})
	t.Run("a file changed on both sides is a conflict, without a row to name the change", func(t *testing.T) {
		st := syncSetup(t)
		st.door.hold(t, map[string]string{"c.md": newInStore}, nil)
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		st.put(t, map[string]string{"a.md": byPerson})
		st.door.hold(t, map[string]string{"a.md": byAgent}, nil)
		st.door.move()
		code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 0 written, 1 conflicts, 0 left")
		got, _ := st.textOf(t, "a.md")
		assert.Equal(t, byPerson, got, "the person sees their file as they left it")
		beside, there := st.textOf(t, "a.conflict.md")
		require.True(t, there)
		assert.True(t, strings.HasPrefix(beside, watchConflictMark+"a.md, as the store changed it before this pass."), "the change is before the move: no row names it")
		assert.True(t, strings.HasSuffix(beside, "-->\n"+byAgent))
		puts := st.door.putsOf()
		require.Len(t, puts, 1, "the folder's version goes through the concept's door alone")
		assert.Equal(t, byPerson, puts[0].content)
		assert.Nil(t, puts[0].version, "no row names the version the store stands at")
		st.close()
	})
	t.Run("a first sync, with no state", func(t *testing.T) {
		st := watchSetup(t)
		st.door.hold(t, map[string]string{"c.md": newInStore}, nil)
		st.door.move()
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "from the store 1 written, 0 conflicts, 0 left")
		got, there := st.textOf(t, "c.md")
		require.True(t, there)
		assert.Equal(t, newInStore, got)
		assert.Equal(t, []string{"0", ""}, st.door.exports, "the whole export's 0 is refused too; the export is asked with no cursor")
		st.close()
	})
}

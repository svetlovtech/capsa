package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Obsidian way converts the vault where the folder is, as `capsa import --from obsidian` converts it
// where the database is, and sends what it became through the plain import's door: a plain note gains
// its frontmatter and its wikilink becomes a link, index.md keeps its block, a conflict's file and
// .obsidian/ are never read. A note the adapter cannot read is left out and its path is said, and it is
// one of failed. The state keeps the hash of each note as the person wrote it.
func TestWatchFromObsidianConvertsTheVaultWhereTheFolderIs(t *testing.T) {
	st := watchSetup(t)
	st.put(t, map[string]string{
		"a.md":       "# A\n\nSee [[b]]. #tag\n",
		"notes/b.md": "---\ntype: Document\n---\n# B\n",
		"index.md":   "---\ntitle: My vault\n---\n# My vault\n",
		"bad.md":     "---\n- one\n- two\n---\n# Bad\n",
	})
	statePath := st.statePath()

	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once", "--from", "obsidian")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 4 sent, 0 unchanged, 1 failed, ")
	assert.Contains(t, out.stderr, "watch kb: bad.md was not converted\n")
	assert.NotContains(t, out.stderr, "My vault", "a content reaches no line")
	held := st.door.lastHeld()
	assert.Len(t, held, 3)
	assert.Contains(t, held["a.md"], "type: Document", "a plain note is wrapped as the import wraps it")
	assert.Contains(t, held["a.md"], "tags:", "a tag of the body goes into the frontmatter")
	assert.Contains(t, held["a.md"], "notes/b.md", "a wikilink becomes a link to the note's path")
	assert.NotContains(t, held["a.md"], "[[b]]")
	assert.Contains(t, held["index.md"], "title: My vault", "the bundle's own index keeps its block")
	assert.Contains(t, held["notes/b.md"], "type: Document\n", "a note's own frontmatter stands")
	assert.Contains(t, held["notes/b.md"], "by: process:obsidian-import", "under the adapter's own name")
	state, ok := stateOf(t, statePath)
	require.True(t, ok, "the state is written after a pass that succeeded")
	assert.Equal(t, map[string]string{
		"a.md":       st.sumOf(t, "a.md"),
		"bad.md":     st.sumOf(t, "bad.md"),
		"index.md":   st.sumOf(t, "index.md"),
		"notes/b.md": st.sumOf(t, "notes/b.md"),
	}, state.Files, "the hash is of the note as the person wrote it")

	// A note gone is a change: a link to it is left as written, so the folder goes again — and nothing
	// is deprecated without --prune.
	st.put(t, map[string]string{"notes/b.md": ""})
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once", "--from", "obsidian")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 3 unchanged, 1 failed, 1 gone, ")
	held = st.door.lastHeld()
	assert.Len(t, held, 2)
	assert.Contains(t, held["a.md"], "[[b]]", "the link to a note that is gone is left as written")
	_, back := st.textOf(t, "notes/b.md")
	assert.False(t, back, "the store's own copy of a note the person let go brings nothing back")

	// Nothing changed: no request. A dry run reports a save by its hash and converts nothing, sends nothing.
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once", "--from", "obsidian")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 3 unchanged, 0 failed, ")
	st.put(t, map[string]string{"index.md": "---\ntitle: My vault\n---\n# My vault, saved again\n"})
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--dry-run", "--from", "obsidian")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 1 sent, 2 unchanged, 0 failed, ")

	st.close()
	hits, archives, queries := st.door.kept()
	assert.Equal(t, [][]string{{"a.md", "index.md", "notes/b.md"}, {"a.md", "index.md"}}, archives,
		"what the vault became, in path order: never a conflict's file or .obsidian/")
	assert.Equal(t, 2, hits, "nothing is sent when nothing differs")
	assert.Equal(t, []string{"", ""}, queries, "without --prune the door is asked to prune nothing")
}

// The Obsidian way takes from the store as the plain way does, and a note that stands is never written
// over — no note comes back from the store as it was written. A concept the vault lacks is written and not
// sent back; a file the watch wrote is written over when the store changes it; a person's note the store
// changed is left and counted; a note changed on both sides is a conflict, and the folder's version goes
// to the store converted, with the version the store stands at.
func TestWatchFromObsidianTakesFromTheStore(t *testing.T) {
	st := watchSetup(t)
	const (
		plain  = "# First\n\nPlain, as a person writes a note.\n"
		edited = "# B\n\nChanged by the person. #tag\n"
		byA    = "---\ntype: Document\n---\n# A\n\nChanged by an agent.\n"
		byB    = "---\ntype: Document\n---\n# B\n\nChanged by an agent.\n"
		byC    = "---\ntype: Document\n---\n# C\n\nChanged by an agent.\n"
	)
	st.put(t, map[string]string{"a.md": plain, "notes/b.md": "---\ntype: Document\n---\n# B\n"})
	pass := func() (int, string) {
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once", "--from", "obsidian")
		return code, out.stderr
	}

	code, out := pass()
	require.Equal(t, exitOK, code, out)
	assert.Contains(t, out, "watch kb: 2 sent, 0 unchanged, 0 failed, ")

	// The export of the watch's own import: the store holds what the watch sent for each note. Nothing is
	// written and nothing is sent: there is no loop.
	code, out = pass()
	require.Equal(t, exitOK, code, out)
	assert.NotContains(t, out, "from the store")
	assert.Contains(t, out, "watch kb: 0 sent, 2 unchanged, 0 failed, ")

	// A concept an agent stored: written where the vault lacks it, and not sent back.
	st.door.hold(t, map[string]string{"c.md": newInStore}, nil)
	code, out = pass()
	require.Equal(t, exitOK, code, out)
	assert.Contains(t, out, "from the store 1 written, 0 conflicts, 0 left")
	assert.Contains(t, out, "watch kb: 0 sent, 3 unchanged, 0 failed, ")

	// The store changes it again: the file is the watch's own and nobody touched it — written over.
	st.door.hold(t, map[string]string{"c.md": byC}, nil)
	code, out = pass()
	require.Equal(t, exitOK, code, out)
	assert.Contains(t, out, "from the store 1 written, 0 conflicts, 0 left")
	got, _ := st.textOf(t, "c.md")
	assert.Equal(t, byC, got)

	// The store changes the concept of a person's note: the note is not reshaped. Left, and counted.
	st.door.hold(t, map[string]string{"a.md": byA}, nil)
	code, out = pass()
	require.Equal(t, exitOK, code, out)
	assert.Contains(t, out, "from the store 0 written, 0 conflicts, 1 left")
	got, _ = st.textOf(t, "a.md")
	assert.Equal(t, plain, got, "the person sees the note as they wrote it")

	// Changed on both sides: a conflict. The store's version is beside, the person's note stands, and the
	// folder's version goes to the store converted.
	st.put(t, map[string]string{"notes/b.md": edited})
	st.door.hold(t, map[string]string{"notes/b.md": byB}, nil)
	code, out = pass()
	require.Equal(t, exitOK, code, out)
	assert.Contains(t, out, "from the store 0 written, 1 conflicts, 0 left")
	assert.Contains(t, out, "watch kb: 0 sent, 3 unchanged, 0 failed, ")
	got, _ = st.textOf(t, "notes/b.md")
	assert.Equal(t, edited, got, "the person sees the note as they left it")
	beside, there := st.textOf(t, "notes/b.conflict.md")
	require.True(t, there)
	assert.True(t, strings.HasSuffix(beside, "-->\n"+byB), "the store's version follows the one line")
	puts := st.door.putsOf()
	require.Len(t, puts, 1, "the folder's version goes through the concept's door alone")
	assert.Equal(t, "notes/b.md", puts[0].name)
	assert.Equal(t, 2, deref(puts[0].version), "with the version the store stands at")
	assert.NotEqual(t, edited, puts[0].content, "the note goes as the adapter made it, not as it stands")
	assert.Contains(t, puts[0].content, "type: Document")
	assert.Contains(t, puts[0].content, "Changed by the person.")

	// Nothing more leaves: one archive since the start, and the next pass sends nothing.
	code, out = pass()
	require.Equal(t, exitOK, code, out)
	assert.NotContains(t, out, "from the store")
	assert.Contains(t, out, "watch kb: 0 sent, 3 unchanged, 0 failed, ")
	st.close()
	hits, _, _ := st.door.kept()
	assert.Equal(t, 1, hits, "the archive of the first pass alone: nothing that came from the store is sent back")
}

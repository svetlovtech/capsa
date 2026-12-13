package main

import (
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

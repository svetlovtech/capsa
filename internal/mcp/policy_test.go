package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// readOnlyFixture is a bundle imported read-only into f: a note, an open task, and an index.md
// that carries the policy.
func readOnlyFixture(t *testing.T, f *fixture) {
	t.Helper()
	files := map[string]string{
		"index.md":      "---\nokf_version: \"0.3\"\ntitle: \"KB\"\ndescription: \"The knowledge base\"\nx-capsa-write: read_only\n---\n\n# KB\n\n- [Kept](notes/kept.md)\n",
		"notes/kept.md": "---\ntype: Note\ntitle: Kept\ndescription: A kept note.\n---\n# Kept\n\nText.\n",
		"tasks/t.md":    "---\ntype: Task\ntitle: T\nstatus: open\n---\ndo it\n",
	}
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", service.ImportOptions{})
	require.NoError(t, err)
}

// A read-only bundle refuses every tool that writes with the policy and the way: the answer is the
// tool's error, and the bundle stands as imported.
func TestAReadOnlyBundleRefusesEveryToolThatWrites(t *testing.T) {
	f := newFixture(t)
	readOnlyFixture(t, f)
	e := f.endpoint(t, f.plain[tokenWriter])

	calls := []struct{ tool, args string }{
		{toolMemoryStore, `{"bundle":"kb","path":"notes/new","content":"---\ntype: Note\ntitle: New\ndescription: A note.\n---\n# New\n\nText.\n"}`},
		{toolMemoryEdit, `{"bundle":"kb","path":"notes/kept","section":"Kept","content":"Changed."}`},
		{toolMemoryRestore, `{"bundle":"kb","path":"notes/kept"}`},
		{toolTaskCreate, `{"bundle":"kb","title":"made"}`},
		{toolTaskClaim, `{"bundle":"kb","path":"tasks/t"}`},
		{toolTaskNote, `{"bundle":"kb","path":"tasks/t","text":"a note"}`},
	}
	for _, c := range calls {
		text := e.fails(c.tool, c.args)
		assert.Equal(t, "Error: "+c.tool+": capsa: bundle kb is read-only (x-capsa-write: read_only in its manifest): only capsa import writes it; change the bundle's files and import them", text)
	}

	got := e.must(toolMemoryGet, `{"bundle":"kb","path":"notes/kept"}`)
	assert.EqualValues(t, 1, got["version"], "the note stands as imported")
}

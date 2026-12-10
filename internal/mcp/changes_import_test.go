package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// memory_changes holds one row of an import that ran twice over an unchanged directory. The second
// run changed nothing, and the change feed is a log of changes.
func TestMemoryChangesHoldsOneRowOfAnUnchangedImport(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	files := map[string]string{
		"notes/a.md": "---\ntype: Note\ntitle: A\n---\n# A\n\nSee [b](b.md).\n",
		"notes/b.md": "---\ntype: Note\ntitle: B\n---\n# B\n\nB.\n",
	}
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}
	for range 2 {
		_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "twice", service.ImportOptions{})
		require.NoError(t, err)
	}

	page := e.must(toolMemoryChanges, `{"bundle":"twice","since":0}`)
	rows := page["changes"].([]any)
	require.Len(t, rows, 1, "the first run is a change; the second is not")
	kind, ok := rows[0].(map[string]any)["kind"].(string)
	require.True(t, ok)
	assert.Equal(t, "bundle.import", kind)
}

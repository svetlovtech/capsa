package service

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// An import, a relink and an export leave the rows as they stood: a concept's write does not touch its reads, and
// the way out carries none of them. The rows are read through the store's door, before and after each.
func TestImportRelinkAndExportLeaveTheRows(t *testing.T) {
	svc, repo, reader, ids := readable(t)
	_, err := svc.Search(t.Context(), reader, &Query{Text: "backup", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	before := readRows(t, repo, ids...)
	require.NotEmpty(t, before, "the search made the rows")

	dir := t.TempDir()
	files, err := svc.ExportBundle(t.Context(), "kb", dir, false)
	require.NoError(t, err)
	require.Positive(t, files)
	assert.Equal(t, before, readRows(t, repo, ids...), "an export reads a concept and counts nothing")
	for _, mark := range []string{"shown_vector", "shown_word", "shown_w", "last_opened_at", "last_shown_at", `"reads"`} {
		assert.False(t, dirHas(dir, mark), "the export carries no reads: %s is in none of its files", mark)
	}

	// The first script changed on disk since it was stored: the import writes it again.
	first := filepath.Join(dir, scriptPaths[0]+".md")
	body, err := os.ReadFile(first)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(first, append(body, '\n', 'A', ' ', 'l', 'i', 'n', 'e', ' ', 'a', 'd', 'd', 'e', 'd', '.', '\n'), 0o644))
	_, err = svc.ImportBundle(t.Context(), "import", dir, "kb", false, false)
	require.NoError(t, err)
	assert.Equal(t, before, readRows(t, repo, ids...), "an import's write leaves the rows")

	_, err = svc.relinkBundleWith(t.Context(), svc.repo, "kb", okf.Manifest{})
	require.NoError(t, err)
	assert.Equal(t, before, readRows(t, repo, ids...), "a relink's write leaves the rows")
}

// dirHas says whether any file under root holds the text.
func dirHas(root, text string) bool {
	found := false
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if found || d.IsDir() {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(body, []byte(text)) {
			found = true
		}
		return nil
	})
	return found
}

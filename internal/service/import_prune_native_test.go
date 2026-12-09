package service

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// A bundle agents write into is theirs: a prune takes back only what an import gave. A task made in capsa
// stands an import with --prune that no longer holds its file, counted kept_native and named in the log;
// a concept an import gave and a tool changed since stands too.
func TestImportPruneKeepsWhatWasWrittenInCapsa(t *testing.T) {
	client := testdb.New(t)
	repo := store.New(client)
	var logs bytes.Buffer
	svc := New(repo, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	f := serviceFixture{svc: svc, repo: repo, client: client, slug: "kb"}
	reader := token(t, svc, store.ScopeRead)
	writer := token(t, svc, store.ScopeWrite)
	root := writeFiles(t, map[string]string{
		"notes/given.md":     noteAt(0),
		"notes/edited.md":    noteAt(1),
		"tasks/from-file.md": "---\ntype: Task\ntitle: From a file\nstatus: open\n---\n# From a file\n\nDo it.\n",
	})
	_, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	made, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "Made in capsa", Body: "Do it."})
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/edited", noteAt(1)+"Changed in capsa.\n")
	require.NoError(t, err)

	// The directory loses every file the bundle changed in capsa. One concept would go, of two an import
	// gave: below the line, so the prune runs without Yes.
	for _, rel := range []string{"notes/edited.md", "tasks/from-file.md"} {
		require.NoError(t, os.Remove(filepath.Join(root, filepath.FromSlash(rel))))
	}
	logs.Reset()
	st, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true})
	require.NoError(t, err)
	assert.Equal(t, &PruneOutcome{Of: 2, Deleted: 1, KeptNative: 2}, st.Prune)
	assert.Equal(t, 1, st.Removed, "what the import gave, it took back")
	assert.Zero(t, st.ClaimedLeft, "no lease was asked")
	_, err = svc.GetConcept(t.Context(), reader, "kb", "tasks/from-file")
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.GetConcept(t.Context(), reader, "kb", made.Path)
	require.NoError(t, err, "the task made in capsa stands")
	assert.Equal(t, 2, f.get(t, "notes/edited").Version, "edited in capsa, and it stands")
	assert.Equal(t, map[string]int{"tasks/from-file": 1}, deleteRows(auditEntries(t, repo)), "a row for the one deleted, none for what stayed")
	assert.Contains(t, logs.String(), "kept concepts the prune may not take")
	assert.Contains(t, logs.String(), "notes/edited")
	assert.Contains(t, logs.String(), made.Path)
	assert.NotContains(t, logs.String(), "Changed in capsa", "identifiers only: not a byte of the file")
}

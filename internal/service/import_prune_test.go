package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// pruneLine is a tenth of the bundle, one at least.
func TestPruneLineIsATenthAtLeastOne(t *testing.T) {
	for _, tt := range []struct{ concepts, line int }{
		{0, 1}, {1, 1}, {5, 1}, {10, 1}, {11, 1}, {100, 10},
	} {
		assert.Equal(t, tt.line, pruneLine(tt.concepts), "%d concepts", tt.concepts)
	}
}

// noteAt is the file of one note of a bundle built for the prune: the number is its name.
func noteAt(i int) string {
	return fmt.Sprintf("---\ntype: Note\ntitle: Note %03d\ndescription: A note of the bundle.\n---\n# Note %03d\n\nText %03d.\n", i, i, i)
}

// notePath is where noteAt(i) stands, and the concept's path without the extension: in number order.
func notePath(i int) string { return fmt.Sprintf("notes/n%03d", i) }

// notesAre writes the notes from first up to, but not including, last into the directory, over what stands.
func notesAre(t *testing.T, root string, first, last int) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o750))
	for i := first; i < last; i++ {
		require.NoError(t, os.WriteFile(filepath.Join(root, notePath(i)+".md"), []byte(noteAt(i)), 0o600))
	}
}

// deleteRows counts the concept.delete rows of the audit log by path.
func deleteRows(entries []store.AuditEntry) map[string]int {
	rows := map[string]int{}
	for _, e := range entries {
		if e.Action == "concept.delete" {
			rows[e.Path]++
		}
	}
	return rows
}

// A prune deletes at most a tenth of the bundle without Yes. Above it nothing is deleted, the files are
// stored all the same, and the import answers ErrPruneNeedsYes with what it would have deleted; with Yes
// every one goes, each with its row.
func TestImportPruneAsksYesAboveATenth(t *testing.T) {
	f := newServiceFixture(t)
	reader := token(t, f.svc, store.ScopeRead)
	files := make(map[string]string, 100)
	for i := range 100 {
		files[notePath(i)+".md"] = noteAt(i)
	}
	root := writeFiles(t, files)
	st, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Nil(t, st.Prune, "no prune asked for: nothing in the stats")

	// The directory keeps the last 75, one of them changed: 25 would go, and the refusal names twenty.
	for i := range 25 {
		require.NoError(t, os.Remove(filepath.Join(root, notePath(i)+".md")))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, notePath(50)+".md"), []byte(noteAt(50)+"Changed.\n"), 0o600))
	st, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true})
	require.ErrorIs(t, err, ErrPruneNeedsYes, "a quarter of the bundle waits for Yes")
	require.NotNil(t, st, "the files are imported all the same")
	refused, is := errors.AsType[*PruneNeedsYesError](err)
	require.True(t, is)
	assert.EqualError(t, err, "prune would delete 25 of 100 concepts (more than a tenth): rerun with --yes to delete them")
	assert.Equal(t, &PruneOutcome{WouldDelete: 25, Of: 100, Deleted: 0, NeedsYes: true}, st.Prune)
	assert.Equal(t, 1, st.Updated, "the changed file is stored")
	assert.Equal(t, 74, st.Unchanged)
	assert.Zero(t, st.Removed)
	assert.True(t, st.Complete, "the run failed on nothing")
	named := make([]string, pruneNamed)
	for i := range named {
		named[i] = notePath(i)
	}
	assert.Equal(t, named, refused.Paths, "the first twenty, in path order")
	got, err := f.svc.GetConcept(t.Context(), reader, "kb", notePath(50))
	require.NoError(t, err)
	assert.Equal(t, 2, got.Version)
	assert.Empty(t, deleteRows(auditEntries(t, f.repo)), "nothing is deleted, so no row")

	// Fifteen are back, so ten are missing: a tenth. They go without Yes, each with its row.
	notesAre(t, root, 10, 25)
	st, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true})
	require.NoError(t, err, "a tenth of the bundle is an edit")
	assert.Equal(t, &PruneOutcome{Of: 100, Deleted: 10}, st.Prune)
	assert.Equal(t, 10, st.Removed)
	rows := deleteRows(auditEntries(t, f.repo))
	assert.Len(t, rows, 10)
	for i := range 15 {
		if i < 10 {
			assert.Equal(t, 1, rows[notePath(i)], "a row for each deleted concept")
			_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(i))
			assert.ErrorIs(t, err, store.ErrNotFound, "deleted")
			continue
		}
		_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(i))
		assert.NoError(t, err, "back in the directory, so kept")
	}

	// Eleven of those leave the directory too, of the 90 the bundle has: above the line of nine, refused
	// again; with Yes they go.
	for i := 26; i < 37; i++ {
		require.NoError(t, os.Remove(filepath.Join(root, notePath(i)+".md")))
	}
	_, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true})
	require.ErrorIs(t, err, ErrPruneNeedsYes, "eleven of ninety is above a tenth")
	st, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true, Yes: true})
	require.NoError(t, err)
	assert.Equal(t, &PruneOutcome{Of: 90, Deleted: 11}, st.Prune)
	assert.Equal(t, 11, st.Removed)
	rows = deleteRows(auditEntries(t, f.repo))
	assert.Len(t, rows, 21, "ten, and eleven with Yes: a row for each")
	for i := 26; i < 37; i++ {
		assert.Equal(t, 1, rows[notePath(i)])
		_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(i))
		assert.ErrorIs(t, err, store.ErrNotFound)
	}
	for _, kept := range []int{25, 40} {
		_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(kept))
		assert.NoError(t, err, "the 74 the directory holds stand")
	}
}

// A directory without a concept against a bundle of five is every concept: refused without Yes, and all
// five deleted with it.
func TestImportPruneOfADirectoryWithoutConcepts(t *testing.T) {
	f := newServiceFixture(t)
	reader := token(t, f.svc, store.ScopeRead)
	files := make(map[string]string, 5)
	for i := range 5 {
		files[notePath(i)+".md"] = noteAt(i)
	}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	empty := t.TempDir()

	st, err := f.svc.ImportBundleWith(t.Context(), "import", empty, "kb", ImportOptions{Prune: true})
	require.ErrorIs(t, err, ErrPruneNeedsYes, "a wrong directory is told from an edited one")
	require.NotNil(t, st)
	assert.Equal(t, &PruneOutcome{WouldDelete: 5, Of: 5, Deleted: 0, NeedsYes: true}, st.Prune)
	for i := range 5 {
		_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(i))
		require.NoError(t, err, "nothing is deleted without Yes")
	}

	st, err = f.svc.ImportBundleWith(t.Context(), "import", empty, "kb", ImportOptions{Prune: true, Yes: true})
	require.NoError(t, err)
	assert.Equal(t, &PruneOutcome{Of: 5, Deleted: 5}, st.Prune)
	assert.Equal(t, 5, st.Removed)
	assert.Len(t, deleteRows(auditEntries(t, f.repo)), 5, "a row for each")
	for i := range 5 {
		_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(i))
		assert.ErrorIs(t, err, store.ErrNotFound, "deleted with Yes")
	}
}

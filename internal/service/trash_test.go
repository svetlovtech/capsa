package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A file whose concept the prune put in the trash is written by the next import, the same file as a changed
// one: the concept is live again, at a new version. The plan of that import counts it an update, never unchanged.
func TestImportBringsAFileOfTheTrashBack(t *testing.T) {
	f := newServiceFixture(t)
	reader := token(t, f.svc, store.ScopeRead)
	files := map[string]string{notePath(0) + ".md": noteAt(0), notePath(1) + ".md": noteAt(1)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)

	// The prune takes the second back: it is in the trash, and a read answers as an unknown one.
	require.NoError(t, os.Remove(filepath.Join(root, notePath(1)+".md")))
	_, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true, Yes: true})
	require.NoError(t, err)
	_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(1))
	assert.ErrorIs(t, err, store.ErrNotFound, "in the trash")

	// The file comes back as it was: the plan says updated, the import writes it, and the concept is live.
	require.NoError(t, os.WriteFile(filepath.Join(root, notePath(1)+".md"), []byte(noteAt(1)), 0o600))
	plan, err := f.svc.PlanImport(t.Context(), root, "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{notePath(1)}, plan.Paths.Updated.Paths, "a file of the trash is an update, whatever it says")
	assert.Equal(t, []string{notePath(0)}, plan.Paths.Unchanged.Paths, "the other file says what its concept stores")
	assert.Equal(t, 1, plan.Updated)
	st, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, st.Updated)
	v, err := f.svc.GetConcept(t.Context(), reader, "kb", notePath(1))
	require.NoError(t, err, "live again")
	assert.Equal(t, 2, v.Version)
	assert.Contains(t, v.Content, "Text 001.")
	// A prune with the file back among the directory's takes nothing.
	_, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true})
	require.NoError(t, err)
	_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(1))
	assert.NoError(t, err)
}

// The restore through the service: the concept comes back as it was with its version grown, its audit row
// stands, and a path that is live is the write's conflict. The token's restriction holds as on every write.
func TestServiceRestoresAConcept(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	files := map[string]string{notePath(0) + ".md": noteAt(0), notePath(1) + ".md": noteAt(1)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(root, notePath(1)+".md")))
	_, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true, Yes: true})
	require.NoError(t, err)

	v, err := f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(1))
	require.NoError(t, err)
	assert.Equal(t, 2, v.Version)
	assert.Contains(t, v.Content, "Text 001.")
	restored := 0
	for _, e := range auditEntries(t, f.repo) {
		if e.Action == store.ActionConceptRestore && e.Path == notePath(1) {
			restored++
			assert.JSONEq(t, `{"restored": true, "changed": true, "version": 2}`, string(e.Detail))
		}
	}
	assert.Equal(t, 1, restored, "one row, in the same request")
	_, err = f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(1))
	assert.ErrorIs(t, err, store.ErrVersionConflict, "a path that is live")
	_, err = f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(9))
	assert.ErrorIs(t, err, store.ErrNotFound, "a path not in the trash")
	_, err = f.svc.RestoreConcept(t.Context(), writer, "nowhere", notePath(1))
	assert.ErrorIs(t, err, ErrNoBundle, "an unknown bundle")
}

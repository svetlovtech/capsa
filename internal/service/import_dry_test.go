package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// planned is the plan of a directory under opts, beside what the import then does with them: every count
// the plan answers is the run's — the lint and the counts of what a run leaves behind apart — and the plan
// has written no row. A prune the tenth refuses is in the plan, and is the run's error.
func planned(t *testing.T, f serviceFixture, root string, opts ImportOptions) *ImportPlan {
	t.Helper()
	rows := len(auditEntries(t, f.repo))
	plan, err := f.svc.PlanImport(t.Context(), root, "kb", opts)
	require.NoError(t, err, "a plan is a read: what the run would refuse is in it, never its error")
	assert.Len(t, auditEntries(t, f.repo), rows, "the plan writes no audit row")
	st, ierr := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", opts)
	require.NotNil(t, st)
	if plan.Prune != nil && plan.Prune.NeedsYes {
		assert.ErrorIs(t, ierr, ErrPruneNeedsYes)
	} else {
		assert.NoError(t, ierr)
	}
	plan.Lint, plan.Complete, plan.Edges, plan.Pending = ImportLint{}, false, 0, 0
	st.Lint, st.Complete, st.Edges, st.Pending = ImportLint{}, false, 0, 0
	assert.Equal(t, plan.ImportStats, *st, "the plan is the run read before it runs")
	return plan
}

// The plan is computed, never guessed: for the same directory and the same options, each count it answers
// is what the import then does — an empty store, the same directory again, files changed and gone, a prune
// and its tenth, a change made in capsa, a conflict, and the bundle's own record.
func TestPlanImportIsWhatTheImportThenDoes(t *testing.T) {
	f := newServiceFixture(t)
	files := map[string]string{"index.md": "---\ntitle: Notes\n---\n# Notes\n\nThe notes.\n"}
	for i := range 12 {
		files[notePath(i)+".md"] = noteAt(i)
	}
	root := writeFiles(t, files)
	at := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }

	plan := planned(t, f, root, ImportOptions{})
	assert.Equal(t, 12, plan.Created, "an empty store: everything would be created")
	assert.False(t, plan.Record, "the bundle is not there: its first concept makes it")

	plan = planned(t, f, root, ImportOptions{})
	assert.Equal(t, 12, plan.Unchanged, "the same directory again: nothing would change")

	// Two files changed and two gone: two of twelve is above the tenth.
	require.NoError(t, os.Remove(at(notePath(10)+".md")))
	require.NoError(t, os.Remove(at(notePath(11)+".md")))
	for _, i := range []int{0, 1} {
		require.NoError(t, os.WriteFile(at(notePath(i)+".md"), []byte(noteAt(i)+"Changed.\n"), 0o644))
	}
	plan = planned(t, f, root, ImportOptions{Prune: true})
	assert.Equal(t, 2, plan.Updated)
	assert.Equal(t, &PruneOutcome{WouldDelete: 2, Of: 12, Deleted: 0, NeedsYes: true}, plan.Prune)
	assert.Equal(t, []string{notePath(10), notePath(11)}, plan.Paths.Refused.Paths)
	assert.Empty(t, plan.Paths.Pruned.Paths)

	plan = planned(t, f, root, ImportOptions{Prune: true, Yes: true})
	assert.Equal(t, 2, plan.Removed)
	assert.Equal(t, &PruneOutcome{Of: 12, Deleted: 2}, plan.Prune)
	assert.Equal(t, []string{notePath(10), notePath(11)}, plan.Paths.Pruned.Paths)

	// Changed in capsa, the file as it was: kept.
	writer := token(t, f.svc, "write")
	_, _, err := f.svc.PutConcept(t.Context(), writer, "kb", notePath(3), noteAt(3)+"Changed in capsa.\n")
	require.NoError(t, err)
	plan = planned(t, f, root, ImportOptions{})
	assert.Equal(t, 1, plan.Kept)
	assert.Equal(t, []string{notePath(3)}, plan.Paths.Kept.Paths)

	// Both changed: a conflict, which Yes takes over what capsa holds.
	require.NoError(t, os.WriteFile(at(notePath(3)+".md"), []byte(noteAt(3)+"Changed in the file too.\n"), 0o644))
	plan = planned(t, f, root, ImportOptions{})
	assert.Equal(t, 1, plan.Conflicts)
	plan = planned(t, f, root, ImportOptions{Yes: true})
	assert.Equal(t, 1, plan.TakenConflicts)
	assert.Equal(t, 1, plan.Updated)

	// The bundle's own record: said before the run, and no longer after it.
	require.NoError(t, os.WriteFile(at("index.md"), []byte("---\ntitle: Other notes\n---\n# Notes\n\nThe notes.\n"), 0o644))
	plan = planned(t, f, root, ImportOptions{})
	assert.True(t, plan.Record)
	plan = planned(t, f, root, ImportOptions{})
	assert.False(t, plan.Record, "the run wrote what the plan said it would")
}

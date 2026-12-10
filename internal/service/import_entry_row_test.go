package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// journalBundle is a directory of a task and an entry of its journal: imported again unchanged, the
// pass makes the entry's HAS_NOTE edge again, as it makes every link an edge again.
func journalBundle(t *testing.T) string {
	t.Helper()
	return writeFiles(t, map[string]string{
		taskPathA + ".md":  "---\ntype: Task\ntitle: a\nstatus: open\n---\ndo a\n",
		entryPathA + ".md": entryFile(taskPathA, "step one"),
	})
}

// The pass's answer and the count an import makes before it measure the same edges, the LINKS ones: an
// entry's HAS_NOTE edge is none of theirs. An import that changes nothing over a bundle with a journal
// writes no row, under a prune that finds nothing to take back as without one.
func TestAnUnchangedImportOverAJournalWritesNoRow(t *testing.T) {
	svc, repo, _ := rowService(t)
	root := journalBundle(t)
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assertImportRows(t, svc, repo, 1)

	for _, prune := range []bool{false, true} {
		st, err := svc.ImportBundle(t.Context(), "import", root, "kb", prune, false)
		require.NoError(t, err)
		assert.Equal(t, 2, st.Unchanged, "nothing is stored again")
		assert.Zero(t, st.Edges, "no LINKS edge: the entry's HAS_NOTE edge is none of the count")
		assertImportRows(t, svc, repo, 1)
	}
}

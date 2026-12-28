package service

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// linkedNotes is a directory of two notes, the first linking to the second: imported twice, the
// second run stores nothing and finds the link an edge already.
func linkedNotes(t *testing.T) string {
	t.Helper()
	return writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n# A\n\nSee [b](b.md).\n",
		fileNameB: "---\ntype: Note\ntitle: B\n---\n# B\n\nB.\n",
	})
}

// rowService is a service over the binary's store, with its database open
// beside it: a test reaches the rows the store wrote and drops what stands
// behind the store's answers.
func rowService(t *testing.T) (*Service, store.Store) {
	t.Helper()
	svc, repo, _ := faultService(t)
	return svc, repo
}

// linkRefuser is a store whose relink pass fails when armed: every other read
// and write goes through to the store it wraps — the pass alone.
type linkRefuser struct {
	store.Store
	on atomic.Bool
}

func (r *linkRefuser) RelinkBundle(ctx context.Context, slug, path string, linksOf func(store.RelinkSource) ([]store.LinkInput, error), opts ...store.SendOption) (int, error) {
	if r.on.Load() {
		return 0, errors.New("refused: the relink")
	}
	return r.Store.RelinkBundle(ctx, slug, path, linksOf, opts...)
}

// assertImportRows holds the number of kb's import rows: in the audit log, and in the change feed
// from its beginning, which is what memory_changes reads.
func assertImportRows(t *testing.T, svc *Service, repo store.Store, want int) {
	t.Helper()
	logged := 0
	for _, a := range auditEntries(t, repo) {
		if a.Action == auditBundleImport {
			logged++
		}
	}
	assert.Equal(t, want, logged, "rows of bundle.import in the audit log")
	since := int64(0)
	page, err := svc.Changes(t.Context(), systemToken("cli:import"), &since, "kb", MaxChangesLimit)
	require.NoError(t, err)
	fed := 0
	for _, c := range page.Changes { //nolint:gocritic // rangeValCopy: a page's rows read by value, 136 bytes a row; the loop writes through none
		if c.Kind == auditBundleImport {
			fed++
		}
	}
	assert.Equal(t, want, fed, "rows of bundle.import in the change feed")
}

// The change feed is a log of changes. A run that stores nothing, finds every link an edge already
// and has nothing to prune writes no row. A stored file, the bundle's own record and a prune that
// took a concept are changes, and each is a row.
func TestAnImportThatChangesNothingWritesNoRow(t *testing.T) {
	svc, repo := rowService(t)
	root := linkedNotes(t)
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assertImportRows(t, svc, repo, 1)

	// The same directory again, and again under a prune that finds nothing to take back.
	for _, prune := range []bool{false, true} {
		st, err := svc.ImportBundle(t.Context(), "import", root, "kb", prune, false)
		require.NoError(t, err)
		want := ImportStats{Concepts: 2, Unchanged: 2, Edges: 1, Pending: st.Pending, Lint: st.Lint, Complete: true}
		if prune {
			want.Prune = &pruneOutcome{Of: 2}
		}
		assert.Equal(t, want, *st, "the numbers are what any run prints")
		assertImportRows(t, svc, repo, 1)
	}

	// A changed file.
	require.NoError(t, os.WriteFile(filepath.Join(root, fileNameB), []byte("---\ntype: Note\ntitle: B\n---\n# B\n\nChanged.\n"), 0o600))
	st, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Updated)
	assertImportRows(t, svc, repo, 2)

	// The bundle's own record: index.md says a title the bundle does not carry.
	require.NoError(t, os.WriteFile(filepath.Join(root, fileNameIndex), []byte("---\ntitle: KB\n---\n\n# KB\n"), 0o600))
	st, err = svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Zero(t, st.changed(), "no concept was stored")
	b, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	assert.Equal(t, "KB", b.Title, "the record says what the file says")
	assertImportRows(t, svc, repo, 3)

	// The record again: a manifest index.md states. No note names the mapped field, so no edge comes of it.
	require.NoError(t, os.WriteFile(filepath.Join(root, fileNameIndex), []byte("---\ntitle: KB\n"+aboutManifest+"---\n\n# KB\n"), 0o600))
	st, err = svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Zero(t, st.changed())
	assertImportRows(t, svc, repo, 4)

	// A prune that took a concept back.
	require.NoError(t, os.Remove(filepath.Join(root, fileNameB)))
	st, err = svc.ImportBundle(t.Context(), "import", root, "kb", true, false)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Removed)
	assertImportRows(t, svc, repo, 5)
}

// A bundle whose edges were lost is linked again by the next import, unchanged as its directory is:
// a link that became an edge is a change, and its row is written.
func TestAnImportThatMakesALostEdgeAgainWritesARow(t *testing.T) {
	svc, repo, db := faultService(t)
	root := linkedNotes(t)
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assertImportRows(t, svc, repo, 1)
	b, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	// The bundle's edges are dropped behind the store's back, as a lost
	// relink leaves them: the next import finds the link and makes the edge
	// again.
	_, err = db.ExecContext(t.Context(),
		`DELETE FROM links WHERE src_id IN (SELECT id FROM concepts WHERE bundle_id = $1)`, b.ID)
	require.NoError(t, err)
	n, err := repo.CountLinks(t.Context(), b.ID)
	require.NoError(t, err)
	assert.Zero(t, n, "the edges are gone")

	st, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Zero(t, st.changed(), "no concept was stored")
	assert.Equal(t, 1, st.Edges, "the link is an edge again")
	assertImportRows(t, svc, repo, 2)
	n, err = repo.CountLinks(t.Context(), b.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

// A run that fails before it writes anything writes no row: what stands is the last run's, whose
// row is there. One that fails after a write keeps its row, complete:false.
func TestAnImportThatFailsBeforeAnyWriteWritesNoRow(t *testing.T) {
	_, repo, _ := faultService(t)
	lr := &linkRefuser{Store: repo}
	svc := New(lr, nil, slog.New(slog.DiscardHandler), Config{})
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n# A\n\nA.\n",
		fileNameB: "---\ntype: Note\ntitle: B\n---\n# B\n\nB.\n",
	})
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assertImportRows(t, svc, lr, 1)

	// Nothing changed in the directory: the run stores nothing, and the pass
	// that follows the files fails. Nothing was written before it, so no row
	// stands beside the first run's.
	lr.on.Store(true)
	st, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.Error(t, err, "the run fails on the pass")
	require.NotNil(t, st)
	assert.Zero(t, st.changed())
	assertImportRows(t, svc, lr, 1)
}

// An import that changes nothing between two exports of a delta leaves the delta as it was: no
// row names the whole bundle, and no file is written.
func TestAnUnchangedImportLeavesADeltaExportEmpty(t *testing.T) {
	svc, _ := newService(t, nil)
	src, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", src, "smoke", false, false)
	require.NoError(t, err)
	mirror := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "smoke", mirror, false)
	require.NoError(t, err)
	next, err := svc.FeedHead(t.Context(), "smoke")
	require.NoError(t, err)

	_, err = svc.ImportBundle(t.Context(), "import", src, "smoke", false, false)
	require.NoError(t, err)
	before := mtimesOf(t, mirror)
	d, err := svc.ExportBundleSince(t.Context(), "smoke", mirror, next, true)
	require.NoError(t, err)
	assert.Equal(t, exportDelta{Since: next, Cursor: next}, *d, "an empty window: the import is no row")
	for rel, at := range before {
		assert.Equal(t, at, modTime(t, filepath.Join(mirror, rel)), "%s is not written", rel)
	}
}

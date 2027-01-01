package service

import (
	"context"
	"encoding/json"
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

// importCut is where a cuttingStore ends an import's context.
type importCut uint8

const (
	// afterTheFiles ends it as the table of the acronyms is asked for — once the files are stored, before the
	// pass and the row. The request goes to the store under a context already ended, and the run fails there.
	afterTheFiles importCut = iota
	// beforeTheRow ends it as the pass that follows the files answers its last request: the run's row is next.
	beforeTheRow
)

// cuttingStore is a store that ends the import's context where its cut says: the caller's end — a client of
// the HTTP door that left, a shutdown, a deadline — landing after a write is in. Every other read and write
// goes through to the store it wraps.
type cuttingStore struct {
	store.Store
	cut importCut
	end context.CancelFunc
}

// PutAcronyms is asked for once the files are stored, before the pass and the row.
func (c *cuttingStore) PutAcronyms(ctx context.Context, bundleID, path string, version int, pairs []store.AcronymPair) (int, error) {
	if c.cut == afterTheFiles {
		c.end()
	}
	return c.Store.PutAcronyms(ctx, bundleID, path, version, pairs)
}

// CountPendingChunks is the pass's last request: the run's row follows it.
func (c *cuttingStore) CountPendingChunks(ctx context.Context, bundleID, model string) (int, error) {
	n, err := c.Store.CountPendingChunks(ctx, bundleID, model)
	if c.cut == beforeTheRow {
		c.end()
	}
	return n, err
}

// A run whose context ends after a write landed keeps what it wrote, and its row stands: the change feed is
// how what a run stored is learned, and no later command writes the row back — the same command finds the
// files stored and writes none. A run that fails after its files are stored answers the context's error with
// complete:false, and its row says so; a run that did all its work and lost its caller between the pass and
// the row answers no error, and its row says complete:true. Each for a base the run makes and for one an
// earlier import stored.
func TestAnImportCancelledAfterAWriteWritesItsRow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored bool
		cut    importCut
		// created and updated are what the run stored; rows, how many of the import's rows stand after it.
		created, updated, rows int
	}{
		{name: "a base the run makes, its context ended after the files", cut: afterTheFiles, created: 3, rows: 1},
		{name: "a stored base, its context ended after the files", stored: true, cut: afterTheFiles, updated: 1, rows: 2},
		{name: "a base the run makes, its context ended before the row", cut: beforeTheRow, created: 3, rows: 1},
		{name: "a stored base, its context ended before the row", stored: true, cut: beforeTheRow, updated: 1, rows: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, _ := faultService(t)
			root := writeFiles(t, map[string]string{
				fileNameA: "---\ntype: Note\ntitle: A\n---\n# A\n\nA.\n",
				fileNameB: "---\ntype: Note\ntitle: B\n---\n# B\n\nB.\n",
				"c.md":    "---\ntype: Note\ntitle: C\n---\n# C\n\nC.\n",
			})
			if tc.stored {
				_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
				require.NoError(t, err)
				assertImportRows(t, svc, repo, 1)
				// The first file changed: the run stores it again, an update.
				require.NoError(t, writeFile(root, fileNameA, "---\ntype: Note\ntitle: A\n---\n# A\n\nChanged.\n"))
			}

			cs := &cuttingStore{Store: repo, cut: tc.cut}
			cutting := New(cs, nil, svc.logger, svc.cfg)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cs.end = cancel

			st, err := cutting.ImportBundle(ctx, "import", root, "kb", false, false)
			require.NotNil(t, st, "what was stored comes back with the answer")
			if tc.cut == afterTheFiles {
				require.ErrorIs(t, err, context.Canceled, "the run fails on its context's end")
				assert.False(t, st.Complete)
			} else {
				require.NoError(t, err, "the run's work was done: its caller alone ended")
				assert.True(t, st.Complete)
			}
			assert.Equal(t, tc.created, st.Created)
			assert.Equal(t, tc.updated, st.Updated)

			// What the run wrote stands: the three files, the first as its new version where it changed.
			reader := token(t, svc, store.ScopeRead)
			for _, p := range []string{"a", "b", "c"} {
				v, err := svc.GetConcept(t.Context(), reader, "kb", p)
				require.NoError(t, err, "%s is stored", p)
				want := 1
				if p == "a" && tc.updated == 1 {
					want = 2
				}
				assert.Equal(t, want, v.Version, p)
			}
			assertImportRows(t, cutting, repo, tc.rows)

			// The last of the import's rows says what its run did, and whether the run is complete.
			entries := auditEntries(t, repo)
			var last *store.AuditEntry
			for i := range entries {
				if entries[i].Action == auditBundleImport && (last == nil || entries[i].ID > last.ID) {
					last = &entries[i]
				}
			}
			require.NotNil(t, last, "the run's row stands")
			var detail struct {
				Complete bool `json:"complete"`
				Created  int  `json:"created"`
				Updated  int  `json:"updated"`
			}
			require.NoError(t, json.Unmarshal(last.Detail, &detail))
			assert.Equal(t, tc.cut == beforeTheRow, detail.Complete, "the row says whether its run is complete")
			assert.Equal(t, tc.created, detail.Created)
			assert.Equal(t, tc.updated, detail.Updated)
		})
	}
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

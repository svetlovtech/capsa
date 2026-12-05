package service

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// writeFile lays one file into a bundle directory that writeFiles made.
func writeFile(root, rel, content string) error {
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(content), 0o644)
}

// An import is a sequence of requests, not one transaction (ANSWERS.md,
// "an import is not atomic"): a run that fails leaves what it wrote, its
// audit row says so with the counts, the stats come back with the error,
// and the same command again finishes the work — the late link of an edge
// into a path it stores with it. The prune runs only after every write
// succeeded, so a failed run never prunes. The failure here is the door's:
// a request whose body carries one concept's marker word is refused before
// it leaves — where a refused row used to take the whole transaction back.
func TestImportStopsAndIsFinishedByTheNext(t *testing.T) {
	svc, repo, gun := faultService(t, nil)
	svc.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	reader := token(t, svc, store.ScopeRead)
	const stop = "STOP-IMPORT-7c1"
	root := writeFiles(t, map[string]string{
		"a.md":         "---\ntype: Note\ntitle: A\n---\n# A\n\nThe first concept links to [b](b.md).\n",
		"sub/index.md": "---\nokf_version: \"0.3\"\n---\n# Not reserved here\n",
	})

	// The first run goes through whole: one concept — index.md is reserved
	// in any directory — its chunk pending, and no edge: nothing to link to.
	st, err := svc.ImportBundle(t.Context(), "import", root, "atomic", false, false)
	require.NoError(t, err)
	assert.True(t, st.Complete)
	assert.Equal(t, 1, st.Created)

	// A concept of the bundle the directory does not hold: prune's work to
	// remove, once every write of a run succeeded.
	_, _, err = svc.PutConcept(t.Context(), token(t, svc, store.ScopeWrite), "atomic", "notes/extra", "---\ntype: Note\n---\n# Extra\n\nIn the bundle, not in the directory.\n")
	require.NoError(t, err)

	// The directory gains b, whose body carries the marker word, and a
	// changes. The run writes a, is refused on b, and stops: no prune, no
	// relink, a row that says so.
	require.NoError(t, writeFile(root, "a.md", "---\ntype: Note\ntitle: A\n---\n# A\n\nChanged, and still linking [b](b.md).\n"))
	require.NoError(t, writeFile(root, "b.md", "---\ntype: Note\ntitle: B\n---\n# B\n\nThe second concept carries the stop word "+stop+".\n"))
	gun.refuse([]string{stop})
	st, err = svc.ImportBundle(t.Context(), "import", root, "atomic", true, false)
	require.Error(t, err, "the import fails on b's write")
	require.NotNil(t, st, "what was stored comes back with the error")
	assert.False(t, st.Complete, "the run says it is not complete")
	assert.Equal(t, 1, st.Updated, "a is in, as its new version")
	assert.Zero(t, st.Created)
	assert.Zero(t, st.Removed, "the prune never ran")
	assert.Zero(t, st.Edges, "the relink never ran")
	gun.allow()

	got := mustGet(t, svc, reader, "atomic", "a")
	assert.Equal(t, 2, got.Version, "a's write stands, changed as the directory says")
	assert.Contains(t, got.Content, "Changed")
	assert.Empty(t, got.Neighbors, "b is not stored: the link waits for the run that finishes the work")
	_, err = svc.GetConcept(t.Context(), reader, "atomic", "notes/extra")
	require.NoError(t, err, "a failed run never prunes")
	row := mustAudit(t, repo, "bundle.import", root)
	assert.Equal(t, false, mustKey(t, row.Detail, "complete"), "the failed run's row says so")
	assert.EqualValues(t, 1, mustKey(t, row.Detail, "updated"))
	assert.Nil(t, auditOf(auditEntries(t, repo), "concept.delete", "notes/extra"), "no delete row: the prune did not run")

	// The same command again, the fault gone: the work is finished. a is
	// unchanged now, b lands, the link a held for b appears, and the prune
	// takes extra.
	st, err = svc.ImportBundle(t.Context(), "import", root, "atomic", true, false)
	require.NoError(t, err)
	assert.True(t, st.Complete)
	assert.Equal(t, ImportStats{Concepts: 2, Created: 1, Unchanged: 1, Removed: 1, Edges: 1, Pending: st.Pending, Lint: st.Lint, Complete: true}, *st,
		"b written, extra pruned, a → b linked")
	assert.Equal(t, 1, mustGet(t, svc, reader, "atomic", "b").Version, "b is in, as the directory has it")
	require.Len(t, mustGet(t, svc, reader, "atomic", "a").Neighbors, 1, "the late link, with the run that finished the work")
	assert.Equal(t, "b", mustGet(t, svc, reader, "atomic", "a").Neighbors[0].Path)
	_, err = svc.GetConcept(t.Context(), reader, "atomic", "notes/extra")
	assert.ErrorIs(t, err, store.ErrNotFound, "the prune ran, after every write succeeded")
	assert.NotNil(t, auditOf(auditEntries(t, repo), "concept.delete", "notes/extra"))
	row = mustAudit(t, repo, "bundle.import", root)
	assert.Equal(t, true, mustKey(t, row.Detail, "complete"))
	assert.Equal(t, "import", row.Actor)
}

// A bundle this run was to create and stored nothing into is not there: the
// write that would have made it and the concept ride one request, and the
// request never landed. No bundle, no row, and the stats say nothing was
// stored.
func TestImportThatStoresNothingCreatesNothing(t *testing.T) {
	svc, repo, gun := faultService(t, nil)
	svc.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	const stop = "STOP-IMPORT-7c1"
	root := writeFiles(t, map[string]string{
		"a.md": "---\ntype: Note\ntitle: A\n---\n# A\n\nCarrying " + stop + " from the first line.\n",
	})
	gun.refuse([]string{stop})
	st, err := svc.ImportBundle(t.Context(), "import", root, "fresh", false, false)
	require.Error(t, err)
	require.NotNil(t, st)
	assert.Zero(t, st.Created, "nothing was stored")
	_, err = svc.bundle(t.Context(), "fresh")
	assert.ErrorIs(t, err, ErrNoBundle, "the write that would have created it never landed")
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	assert.Empty(t, bundles)
	for _, a := range auditEntries(t, repo) {
		assert.NotEqual(t, "bundle.import", a.Action, "no row for an import that did not happen")
	}
}

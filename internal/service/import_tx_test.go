package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// An import is one transaction. A failure on its last concept — here a
// constraint that refuses one chunk — takes the whole import back: no
// concept, no chunks, no edges, no bundle created on the way, no audit row.
// Before, the concepts before the failing one stayed in the database, with
// an import that reported an error and a bundle that was half there.
func TestImportIsOneTransaction(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	reader := token(t, svc, store.ScopeRead)
	root := writeFiles(t, map[string]string{
		"a.md":         "---\ntype: Note\ntitle: A\n---\n# A\n\nThe first concept links to [b](b.md).\n",
		"b.md":         "---\ntype: Note\ntitle: B\n---\n# B\n\nThe second concept carries the stop word STOP-IMPORT-7c1.\n",
		"sub/index.md": "---\nokf_version: \"0.3\"\n---\n# Not reserved here\n",
	})
	_, err := f.pool.Exec(context.Background(), `ALTER TABLE memory_chunks ADD CONSTRAINT refuse_stop CHECK (text NOT LIKE '%STOP-IMPORT-7c1%')`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), `ALTER TABLE memory_chunks DROP CONSTRAINT refuse_stop`)
	})

	st, err := svc.ImportBundle(t.Context(), "import", root, "atomic", false, false)
	require.Error(t, err, "the import fails on its last concept's chunk")
	assert.Nil(t, st)
	_, err = svc.bundle(t.Context(), "atomic")
	assert.ErrorIs(t, err, ErrNoBundle, "not even the bundle is left")
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	assert.Empty(t, bundles)
	for _, a := range auditEntries(t, f.repo) {
		assert.NotEqual(t, "bundle.import", a.Action, "no row for an import that did not happen")
	}

	// With the constraint gone the same import goes through whole.
	_, err = f.pool.Exec(context.Background(), `ALTER TABLE memory_chunks DROP CONSTRAINT refuse_stop`)
	require.NoError(t, err)
	st, err = svc.ImportBundle(t.Context(), "import", root, "atomic", false, false)
	require.NoError(t, err)
	// Two concepts — index.md is reserved in any directory — with their
	// chunks pending; what the linter made of the directory is its count.
	assert.Equal(t, ImportStats{Concepts: 2, Created: 2, Edges: 1, Pending: 2, Lint: st.Lint}, *st)
	assert.Len(t, mustGet(t, svc, reader, "atomic", "a").Neighbors, 1)
	assert.Equal(t, "import", mustAudit(t, f.repo, "bundle.import", root).Actor)
}

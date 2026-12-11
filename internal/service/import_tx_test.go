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

// An import is a sequence of requests, not one transaction: a run that fails leaves what it wrote,
// its audit row says so with the counts, the stats come back with the error, and the same command
// again finishes the work — the late link of an edge into a path it stores with it. The prune runs only
// after every write succeeded, so a failed run never prunes. The failure here is the transport's: a
// request whose body carries one concept's marker word is refused before it leaves.
func TestImportStopsAndIsFinishedByTheNext(t *testing.T) {
	svc, repo, db := faultService(t)
	svc.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	reader := token(t, svc, store.ScopeRead)
	const stop = "STOP-IMPORT-7c1"
	root := writeFiles(t, map[string]string{
		fileNameA:      "---\ntype: Note\ntitle: A\n---\n# A\n\nThe first concept links to [b](b.md).\n",
		"sub/index.md": "---\nokf_version: \"0.3\"\n---\n# Not reserved here\n",
	})

	// The first run goes through whole: one concept — index.md is reserved
	// in any directory — its chunk pending, and no edge: nothing to link to.
	st, err := svc.ImportBundle(t.Context(), "import", root, "atomic", false, false)
	require.NoError(t, err)
	assert.True(t, st.Complete)
	assert.Equal(t, 1, st.Created)

	// A concept written in capsa that the directory does not hold: the prune
	// takes back only what an import gave, so this one stays.
	_, _, err = svc.PutConcept(t.Context(), token(t, svc, store.ScopeWrite), "atomic", "notes/extra", "---\ntype: Note\n---\n# Extra\n\nIn the bundle, not in the directory.\n")
	require.NoError(t, err)

	// The directory gains b, whose body carries the marker word, and a
	// changes. The writes go through, the prune finds nothing of the last
	// import's to take, the relink makes the link the files name, and the
	// run's own row — the sequence's one awaited write — is refused: the run
	// fails and says it is not complete.
	require.NoError(t, writeFile(root, fileNameA, "---\ntype: Note\ntitle: A\n---\n# A\n\nChanged, and still linking [b](b.md).\n"))
	require.NoError(t, writeFile(root, "b.md", "---\ntype: Note\ntitle: B\n---\n# B\n\nThe second concept carries the stop word "+stop+".\n"))
	refuseAuditWhen(t, db, `NEW.action = 'bundle.import'`)
	st, err = svc.ImportBundle(t.Context(), "import", root, "atomic", true, false)
	require.Error(t, err, "the run's row could not be written")
	require.NotNil(t, st, "what was stored comes back with the error")
	assert.False(t, st.Complete, "the run says it is not complete")
	assert.Equal(t, 1, st.Updated, "a is in, as its new version")
	assert.Equal(t, 1, st.Created, "b is in, as the directory has it")
	assert.Zero(t, st.Removed, "the prune takes only what the import gave")
	assert.Equal(t, 1, st.Edges, "the relink made the link the files name")
	allowAudit(t, db)

	got := mustGet(t, svc, reader, "atomic", "a")
	assert.Equal(t, 2, got.Version, "a's write stands, changed as the directory says")
	assert.Contains(t, got.Content, "Changed")
	require.Len(t, got.Neighbors, 1, "the link the run's relink made stands with what it stored")
	assert.Equal(t, 1, mustGet(t, svc, reader, "atomic", "b").Version, "b stands as the directory has it")
	_, err = svc.GetConcept(t.Context(), reader, "atomic", "notes/extra")
	require.NoError(t, err, "a failed run never prunes what it did not give")
	imports := 0
	for _, a := range auditEntries(t, repo) {
		if a.Action == "bundle.import" {
			imports++
		}
	}
	assert.Equal(t, 1, imports, "the refused run wrote no row; the first run's stands")

	// The same command again, the fault gone: the record is finished. a and
	// b are unchanged, the link is already there, and the prune leaves extra
	// as written in capsa.
	st, err = svc.ImportBundle(t.Context(), "import", root, "atomic", true, false)
	require.NoError(t, err)
	assert.True(t, st.Complete)
	assert.Equal(t, ImportStats{Concepts: 2, Created: 0, Unchanged: 2, Edges: 1, Pending: st.Pending, Lint: st.Lint, Complete: true,
		Prune: &PruneOutcome{Of: 2, KeptNative: 1}}, *st, "a and b unchanged, extra kept as written in capsa, a → b linked")
	assert.Equal(t, 1, mustGet(t, svc, reader, "atomic", "b").Version, "b is in, as the directory has it")
	require.Len(t, mustGet(t, svc, reader, "atomic", "a").Neighbors, 1, "the late link, with the run that finished the work")
	assert.Equal(t, "b", mustGet(t, svc, reader, "atomic", "a").Neighbors[0].Path)
	_, err = svc.GetConcept(t.Context(), reader, "atomic", "notes/extra")
	require.NoError(t, err, "the prune ran after every write succeeded, and what was written in capsa stands")
	assert.Nil(t, auditOf(auditEntries(t, repo), "concept.delete", "notes/extra"))
	row := mustAudit(t, repo, "bundle.import", root)
	assert.Equal(t, true, mustKey(t, row.Detail, "complete"))
	assert.Equal(t, "import", row.Actor)
}

// A bundle this run was to create and stored nothing into is not there:
// the graph's walk made the bundle and the concept ride one request with
// its audit row, so refusing the rows refused the write; on PostgreSQL a
// concept write carries no audit row and the run's own row is the one
// awaited write, so no fault of this shape exists. PGS22 carries the
// pin's name and the reason.

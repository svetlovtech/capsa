package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The import makes the table of the acronyms of what it stored: the pairs a concept's text holds stand after the
// run, and a write of the concept that no longer holds them takes them back. A concept the import kept is left
// as it stands.
func TestAnImportMakesTheAcronymsTable(t *testing.T) {
	svc, repo := rowService(t)
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n# A\n\nThe Model Context Protocol (MCP) is a standard.\n",
		fileNameB: "---\ntype: Note\ntitle: B\n---\n# B\n\nWHO (World Health Organization) and nothing more.\n",
	})
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	forms, err := repo.LongForms(t.Context(), nil, []string{"mcp", "who"})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"mcp": {"Model Context Protocol"}, "who": {"World Health Organization"}}, forms)
	head, err := repo.AuditHead(t.Context())
	require.NoError(t, err)

	// The same directory again: nothing changes, the table stands, no row is written.
	_, err = svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	forms, err = repo.LongForms(t.Context(), nil, []string{"mcp", "who"})
	require.NoError(t, err)
	assert.Len(t, forms, 2)
	after, err := repo.AuditHead(t.Context())
	require.NoError(t, err)
	assert.Equal(t, head, after, "the table's write is no change: the feed's head stands")

	// A file that no longer holds a pair: its write takes the row back.
	require.NoError(t, os.WriteFile(filepath.Join(root, fileNameA), []byte("---\ntype: Note\ntitle: A\n---\n# A\n\nNo acronym here.\n"), 0o600))
	_, err = svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	forms, err = repo.LongForms(t.Context(), nil, []string{"mcp", "who"})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"who": {"World Health Organization"}}, forms)
}

// A re-import that changes nothing and fails in the table of the acronyms: the run stands incomplete, its document
// says so, and — having changed nothing — it writes no row.
func TestAnImportThatFailsInTheAcronymsIsIncomplete(t *testing.T) {
	svc, repo, db := faultService(t)
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n# A\n\nThe Model Context Protocol (MCP) is a standard.\n",
	})
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	head, err := repo.AuditHead(t.Context())
	require.NoError(t, err)

	refuseReadOf(t, db, "acronyms")
	st, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.Error(t, err, "the table's write fails")
	require.NotNil(t, st)
	assert.False(t, st.Complete, "the document says the run did not end")
	assert.Equal(t, 1, st.Unchanged, "the concept itself was stored as it stood")
	after, err := repo.AuditHead(t.Context())
	require.NoError(t, err)
	assert.Equal(t, head, after, "a run that changed nothing writes no row")
}

// A first import's bundle is a draft until a concept made it: the pairs go under the bundle that stands — another
// request's, when it created the slug first — never under the draft's own id.
func TestTheAcronymsOfAFirstImportGoUnderTheStoredBundle(t *testing.T) {
	svc, repo, _ := faultService(t)
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n# A\n\nThe Model Context Protocol (MCP) is a standard.\n",
	})
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	stored, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	rows, err := repo.ListConceptContents(t.Context(), "kb")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	_, err = repo.PutAcronyms(t.Context(), stored.ID, rows[0].Path, rows[0].Version, nil)
	require.NoError(t, err)

	// The run a first import is: a draft with an id of its own, and its concept stored — under the bundle that
	// stands, another request's here.
	draft := &store.Bundle{ID: "a-drafts-own-id", Slug: "kb"}
	require.True(t, fresh(draft))
	r := &importRun{s: svc, slug: "kb", bundle: draft, repo: repo}
	c := &okf.Concept{ID: rows[0].Path, Title: "A", Body: "The Model Context Protocol (MCP) is a standard."}
	require.NoError(t, r.storeAcronyms(t.Context(), []writtenConcept{{c: c, version: rows[0].Version}}))
	forms, err := repo.LongForms(t.Context(), []string{stored.ID}, []string{"mcp"})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"mcp": {"Model Context Protocol"}}, forms, "the pairs stand under the bundle that stands")
}

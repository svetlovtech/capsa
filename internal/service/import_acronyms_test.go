package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The order of a search never reads a concept's reads. The two statements are built in the files of the search
// alone, so no literal of those files names the table: a thousand reads move no rank. This is a unit test: it reads
// the source and starts no server.
func TestTheSearchesNameNoReads(t *testing.T) {
	files, err := filepath.Glob("search*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	const table = "concept_reads"
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(parsed, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			assert.NotContains(t, strings.ToLower(lit.Value), table, "%s: a search's statement names the table of a concept's reads", name)
			return true
		})
	}
	// The files read are the two searches' own: the guard would pass on an empty set of another naming.
	names := strings.Join(files, " ")
	assert.Contains(t, names, "search.go")
}

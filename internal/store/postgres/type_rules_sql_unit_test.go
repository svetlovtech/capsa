package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The store's reads name no type and no status of their own: the ten files whose statements take the store's lists
// carry no string literal of 'Task', 'draft', 'stable' or 'deprecated', and no selector okf.TaskType or
// okf.StatusDraft, StatusStable or StatusDeprecated — the table of the types' rules names them, once (store.TypeRules),
// and the lists built from it at the open cross as parameters. This is a unit test: it reads the source and starts
// no server. The files read are named, so a guard on an empty set would not pass: the test asserts each was parsed.
func TestTheReadsNameNoTypeAndNoStatusOfTheirOwn(t *testing.T) {
	files := []string{
		"filter.go", "grep.go", "search.go", "listings.go", "reads.go", "review.go", "tree.go", "near.go",
		"freshness.go", "recent.go", "trends.go", "reads_weekly.go",
	}
	literals := []string{`'task'`, `'draft'`, `'stable'`, `'deprecated'`}
	selectors := []string{"okf.TaskType", "okf.StatusDraft", "okf.StatusStable", "okf.StatusDeprecated"}
	parsed := 0
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		parsed++
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.BasicLit:
				if v.Kind == token.STRING {
					lower := strings.ToLower(v.Value)
					for _, lit := range literals {
						assert.NotContains(t, lower, lit, "%s: a statement names a type or a status — the table's lists do", name)
					}
				}
			case *ast.SelectorExpr:
				if x, ok := v.X.(*ast.Ident); ok && x.Name == "okf" {
					for _, sel := range selectors {
						assert.NotEqual(t, sel, "okf."+v.Sel.Name, "%s: a read names the type or a status — the table's lists do", name)
					}
				}
			}
			return true
		})
	}
	assert.Len(t, files, parsed, "every file read")
}

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The CLI opens a database through one door, cli.openStore, and never by hand. In the package's own files — the
// tests aside, which name the doors by design — the configuration's door (NewStore) is asked by root.go, where
// openStore stands, and by init_database.go alone; the store's own doors (postgres.Open, postgres.New,
// postgres.Backup, postgres.Restore) by backup.go and init_database.go alone: the written exceptions, which hand
// an address where a store would bring a schema, and no file names the pool with the server's notices. A new one
// needs the owner's word and a line here. This is a unit test: it reads the source and starts no server. Every
// file of the package is read, and each file a door may be named by is required among them, so a guard on an
// empty set does not pass.
func TestTheCLIOpensAStoreThroughOneDoor(t *testing.T) {
	names, err := filepath.Glob("*.go")
	require.NoError(t, err)
	files := slices.DeleteFunc(names, func(name string) bool { return strings.HasSuffix(name, "_test.go") })
	require.NotEmpty(t, files, "the package's own files")

	named := map[string][]string{} // a selector's name: the files that name it outside a comment
	withNotices := ""
	parsed := 0
	for _, name := range files {
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		if strings.Contains(string(src), "OpenWithNotices") {
			withNotices = name
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		require.NoError(t, err)
		parsed++
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, _ := sel.X.(*ast.Ident)
			// The configuration's door is read by its name alone, on any configuration; a door of the store's
			// package by the package's name. Nothing else is read.
			if sel.Sel.Name != "NewStore" && (pkg == nil || pkg.Name != "postgres") {
				return true
			}
			if !slices.Contains(named[sel.Sel.Name], name) {
				named[sel.Sel.Name] = append(named[sel.Sel.Name], name) // a file once, however many times it asks
			}
			return true
		})
	}
	assert.Len(t, files, parsed, "every file read")
	for _, name := range []string{"root.go", "eval.go", "serve.go", "backup.go", "init_database.go"} {
		assert.Contains(t, files, name, "a file a door is asked of or may be named by is read")
	}

	assert.ElementsMatch(t, []string{"init_database.go", "root.go"}, named["NewStore"],
		"the configuration's door: openStore's own line, and the init's template")
	assert.ElementsMatch(t, []string{"init_database.go"}, named["Open"], "pools for DDL: the init's alone")
	assert.ElementsMatch(t, []string{"init_database.go"}, named["New"], "the ledger as the role: the init's alone")
	assert.ElementsMatch(t, []string{"backup.go"}, named["Backup"], "the archive's door reads a ledger as it stands")
	assert.ElementsMatch(t, []string{"backup.go"}, named["Restore"], "the archive's door writes into an empty database")
	assert.Empty(t, withNotices, "no command opens the pool with the server's notices: the door's alone")
}

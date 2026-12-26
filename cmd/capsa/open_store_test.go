package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The CLI opens a database through one door, cli.openStore, and never by hand. In the package's own files — the
// tests aside, which name the doors by design — the configuration's door (NewStore) is asked by root.go, where
// openStore stands, and by init_database.go alone; the store's own doors (postgres.Open, postgres.New,
// postgres.Backup, postgres.Restore) by backup.go and init_database.go alone: the written exceptions, which hand
// an address where a store would bring a schema, and no file names the pool with the server's notices. The
// store's package is read by the bindings a file's imports give it — its own name, or another — and never by one
// name assumed for every file: a door asked under another name is seen, and a dot import, which a selector never
// shows, is refused. A new one needs the owner's word and a line here. This is a unit test: it reads the source and
// starts no server. Every file of the package is read, and each file a door may be named by is required among
// them, so a guard on an empty set does not pass.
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
		bindings, intoOwnScope := bindingsOf(f)
		assert.False(t, intoOwnScope, "%s: the store's package is imported into the file's own scope — a door asked by a bare name is seen by no selector", name)
		for _, door := range askedIn(f, bindings) {
			if !slices.Contains(named[door], name) {
				named[door] = append(named[door], name) // a file once, however many times it asks
			}
		}
	}
	assert.Len(t, files, parsed, "every file read")
	for _, name := range []string{"root.go", "eval.go", "serve.go", "backup.go", "init_database.go"} {
		assert.Contains(t, files, name, "a file a door is asked of or may be named by is read")
	}

	assert.ElementsMatch(t, []string{"init_database.go", "root.go"}, named["NewStore"],
		"the configuration's door: openStore's own line, and the init's template")
	assert.ElementsMatch(t, []string{"init_database.go"}, named["Open"], "pools for DDL: the init's alone")
	assert.ElementsMatch(t, []string{"init_database.go"}, named["New"], "the ledger as the role: the init's alone")
	assert.ElementsMatch(t, []string{"backup.go"}, named["BackupWith"], "the archive's door reads a ledger as it stands")
	assert.ElementsMatch(t, []string{"backup.go"}, named["Restore"], "the archive's door writes into an empty database")
	assert.Empty(t, withNotices, "no command opens the pool with the server's notices: the door's alone")
}

// storePath is the store's package: the doors the CLI asks by its written exceptions alone.
const storePath = "github.com/svetlovtech/capsa/internal/store/postgres"

// bindingsOf answers the names a file's imports give the store's package, and whether the file imports the
// package into its own scope (a dot import: a door is then asked by a bare name, which no selector shows). An
// import that names none binds the package under its path's last element — the assertions on the written
// exceptions hold that reading: a package named otherwise in its clause fails them, never passes unseen. A
// blank import binds nothing: no door is asked through it.
func bindingsOf(f *ast.File) (names []string, intoOwnScope bool) {
	for _, imp := range f.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil || impPath != storePath {
			continue
		}
		switch {
		case imp.Name == nil:
			names = append(names, path.Base(storePath))
		case imp.Name.Name == ".":
			intoOwnScope = true
		case imp.Name.Name == "_":
		default:
			names = append(names, imp.Name.Name)
		}
	}
	return names, intoOwnScope
}

// askedIn answers the doors a file names outside a comment, a name once however many times the file asks it:
// a selector on the store's package under any of the file's bindings for it, and NewStore on any configuration.
func askedIn(f *ast.File, bindings []string) []string {
	var asked []string
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, _ := sel.X.(*ast.Ident)
		// The configuration's door is read by its name alone, on any configuration; a door of the store's
		// package by the file's binding. Nothing else is read.
		if sel.Sel.Name != "NewStore" && (pkg == nil || !slices.Contains(bindings, pkg.Name)) {
			return true
		}
		if !slices.Contains(asked, sel.Sel.Name) {
			asked = append(asked, sel.Sel.Name)
		}
		return true
	})
	return asked
}

// The store's package is read by the bindings a file's imports give it, never by one name assumed for every
// file: an import under another name is seen as its own is, a package of the same name under another path is not
// the store's, and a dot import — the one binding a selector cannot show — is named for the test to refuse.
// This is a unit test: the sources are strings, and nothing is compiled.
func TestTheDoorsOfTheStoreAreReadByTheFilesBinding(t *testing.T) {
	const store = `"github.com/svetlovtech/capsa/internal/store/postgres"`
	tests := []struct {
		name         string
		src          string
		bindings     []string
		intoOwnScope bool
		asked        []string
	}{
		{
			name:     "its own name",
			src:      "package main\nimport " + store + "\nfunc f() { postgres.Open(a); postgres.New(b); postgres.Open(c) }\n",
			bindings: []string{"postgres"},
			asked:    []string{"Open", "New"},
		},
		{
			name:     "another name",
			src:      "package main\nimport pg " + store + "\nfunc f() { pg.Open(a) }\n",
			bindings: []string{"pg"},
			asked:    []string{"Open"},
		},
		{
			name:         "into the file's own scope",
			src:          "package main\nimport . " + store + "\nfunc f() { Open(a) }\n",
			intoOwnScope: true,
		},
		{
			name: "a blank import",
			src:  "package main\nimport _ " + store + "\nfunc f() { postgres.Open(a) }\n",
		},
		{
			name: "another package of the same name",
			src:  "package main\nimport \"example.com/other/postgres\"\nfunc f() { postgres.Open(a) }\n",
		},
		{
			name:  "the configuration's door on any receiver",
			src:   "package main\nfunc f() { cfg.NewStore(a); c.cfg.NewStore(b); x.NewStore(c) }\n",
			asked: []string{"NewStore"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := parser.ParseFile(token.NewFileSet(), "fixture.go", tt.src, 0)
			require.NoError(t, err)
			bindings, intoOwnScope := bindingsOf(f)
			assert.Equal(t, tt.bindings, bindings, "the bindings")
			assert.Equal(t, tt.intoOwnScope, intoOwnScope, "imported into the file's own scope")
			assert.Equal(t, tt.asked, askedIn(f, bindings), "the doors asked")
		})
	}
}

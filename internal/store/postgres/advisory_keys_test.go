package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every advisory lock of the store takes its key from one table, lockKeys: two locks on one key are one lock,
// and what each was to keep apart stands behind the other — a run that moves bases took the adoption's, and a
// vector's write at the home waited for a move, a dry run's alike.
//
// What fails here: two rows on one number; a number outside its family's range, the two families apart from each
// other; a row whose key no lock operation takes — its declaration is no use: a lock operation is a call that
// carries the statement of an advisory lock, or a call of a function of the package whose body holds one; and a
// key declared in another form, whatever the form — an identifier ending in Lock that is no row's name. The
// identifiers are read from the package's sources, a file of tests apart, whatever declared them: a constant, a
// variable, a conversion.
func TestAdvisoryLockKeysAreApart(t *testing.T) {
	// The table: one name and one number to a lock, each inside its family.
	require.True(t, ledgerKeys.hi < storeKeys.lo, "the ledger's number is no member of the family beside it")
	byNumber, byName := map[int64]string{}, map[string]bool{}
	for _, row := range lockKeys {
		if other, taken := byNumber[row.key]; taken {
			t.Errorf("%s takes the key of %s: %d", row.name, other, row.key)
		}
		byNumber[row.key] = row.name
		byName[row.name] = true
		assert.NotEmpty(t, row.holds, "%s says what it keeps apart", row.name)
		if row.key < row.family.lo || row.key > row.family.hi {
			t.Errorf("%s takes %d, outside the range of its family, the %s's", row.name, row.key, row.family.name)
		}
	}

	// The sources: every identifier ending in Lock is a row's name, and every row's key is taken by a lock operation.
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	var sources []*ast.File
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		sources = append(sources, parsed)
	}
	operations := lockFunctions(sources)
	used := map[string]bool{}
	for _, file := range sources {
		ast.Inspect(file, func(n ast.Node) bool {
			ident, ok := n.(*ast.Ident)
			if !ok || !strings.HasSuffix(ident.Name, "Lock") {
				return true
			}
			if !byName[ident.Name] {
				t.Errorf("%s ends in Lock and is no row of lockKeys: a key declared in another form", ident.Name)
			}
			return true
		})
		maps.Copy(used, keysTaken(file, operations))
	}
	for _, row := range lockKeys {
		assert.True(t, used[row.name], "%s is a row of lockKeys, and no lock operation takes its key: the row's declaration is no use", row.name)
		assert.Equal(t, row.key, keyOf(row.name), "the code reads the row's number")
	}
}

// lockFunctions answers the functions of the sources whose body carries the statement of an advisory lock, by name:
// a key handed to one of them is taken.
func lockFunctions(sources []*ast.File) map[string]bool {
	names := map[string]bool{}
	for _, file := range sources {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			holds := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && carriesLock(call) {
					holds = true
				}
				return !holds
			})
			if holds {
				names[fn.Name.Name] = true
			}
		}
	}
	return names
}

// keysTaken answers the identifiers handed to the lock operations of a node: a call that carries the statement
// of an advisory lock, or calls by name a function that holds one.
func keysTaken(node ast.Node, operations map[string]bool) map[string]bool {
	taken := map[string]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var callee string
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			callee = fun.Name
		case *ast.SelectorExpr:
			callee = fun.Sel.Name
		}
		if !carriesLock(call) && !operations[callee] {
			return true
		}
		for _, arg := range call.Args {
			if ident, ok := arg.(*ast.Ident); ok {
				taken[ident.Name] = true
			}
		}
		return true
	})
	return taken
}

// carriesLock says whether a call carries the statement of an advisory lock: a string literal naming one.
func carriesLock(call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING && strings.Contains(lit.Value, "advisory") {
			return true
		}
	}
	return false
}

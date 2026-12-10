package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

var errorType = reflect.TypeOf((*error)(nil)).Elem()

// familyStubs pins one family's stubs against its file: the names are exactly the methods stub_<family>.go
// declares, and each that answers an error answers ErrNotBuilt, naming itself. No server is needed, since a
// stub touches no database.
func familyStubs(t *testing.T, family string, names []string) {
	t.Helper()
	declared := stubbedIn(t, "stub_"+family+".go")
	require.ElementsMatch(t, names, declared, "stub_%s.go and the list beside it differ", family)
	typ := reflect.TypeOf(&Store{})
	for _, name := range names {
		m, ok := typ.MethodByName(name)
		require.True(t, ok, "%s is not a method of *Store", name)
		args := make([]reflect.Value, 0, m.Type.NumIn())
		for i := range m.Type.NumIn() {
			if m.Type.IsVariadic() && i == m.Type.NumIn()-1 {
				break
			}
			args = append(args, reflect.Zero(m.Type.In(i)))
		}
		out := m.Func.Call(args)
		if len(out) == 0 {
			continue
		}
		last := out[len(out)-1]
		if !last.Type().Implements(errorType) {
			continue
		}
		err, _ := last.Interface().(error)
		require.ErrorIs(t, err, ErrNotBuilt)
		require.ErrorContains(t, err, name)
	}
}

// stubbedIn names the methods of *Store a file of the package declares.
func stubbedIn(t *testing.T, file string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	require.NoError(t, err)
	var names []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil {
			continue
		}
		names = append(names, fn.Name.Name)
	}
	return names
}

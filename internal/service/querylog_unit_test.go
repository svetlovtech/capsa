package service

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The query log holds what its eight methods read, and never the service. In querylog.go and querylog_misses.go the
// type queryLog is declared once, as a struct no field of which is Service; the two files declare one interface
// alone, of the one method of the one cross — the service's feedBundle, read on the field bundles of the type's
// receiver, once —; no body of the eight names a value svc, and each of the three fields is read on the receiver of
// the method that reads it. Eight methods stand on *queryLog, and on *Service the six exported names alone, each one
// statement calling its own name on the service's queryLog. New makes the query log over the store and the logger it
// was given, behind the service itself. A unit test: it reads the source and starts no server. The two files are
// named and each is asserted parsed, so a guard on an empty set would not pass.
func TestTheQueryLogHoldsWhatItReads(t *testing.T) {
	const on = "queryLog"
	files := []string{"querylog.go", "querylog_misses.go"}
	forwarded := []string{"FoldQueryLog", "PruneQueryLog", "Queries", "QueryByID", "QueryMisses", "RecentQueries"}
	// The call that crosses into another family: the field it is read on and the interface of that field
	// (crosses_unit_test.go).
	crosses := map[string]cross{"feedBundle": {"bundles", "bundleFilterer"}}
	structs, interfaces, throughField := map[string]int{}, map[string]int{}, map[string]int{}
	methods, onService, read := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var held []string
	parsed, declared := 0, 0
	for _, name := range files {
		f, err := parser.ParseFile(gotoken.NewFileSet(), name, nil, 0)
		require.NoError(t, err, "%s parsed", name)
		parsed++
		walkDeclarations(t, name, f, []string{on}, crosses, structs, interfaces)
		walkBodies(t, name, f, on, crosses, throughField)
		// Every interface of the two files is counted here, not the cross's alone: a second door would be one too
		// many, and the walks count what a cross names.
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if ok && gd.Tok == gotoken.TYPE {
				for _, spec := range gd.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					if _, isIface := ts.Type.(*ast.InterfaceType); isIface {
						declared++
					}
					st, isStruct := ts.Type.(*ast.StructType)
					if !isStruct || ts.Name.Name != on {
						continue
					}
					for _, field := range st.Fields.List {
						for _, n := range field.Names {
							held = append(held, n.Name)
						}
					}
				}
				continue
			}
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil {
				continue
			}
			// A method declared through a pointer is the family's or the service's; a helper on a value of its own
			// type (the misses' missWindow.of) is neither and is not read.
			if _, isPointer := fd.Recv.List[0].Type.(*ast.StarExpr); !isPointer {
				continue
			}
			name := fd.Name.Name
			switch typ := receiverType(fd); typ {
			case "Service":
				onService[name] = true
				assertForwarded(t, fd, on)
			case on:
				methods[name] = true
				owner := fd.Recv.List[0].Names[0].Name
				assert.Equal(t, "q", owner, "%s takes the receiver q", name)
				for _, r := range fieldReads(fd.Body, held) {
					read[r.sel] = true
					assert.Equal(t, owner, r.x, "%s reads %s on its own receiver", name, r.sel)
				}
			default:
				t.Fatalf("%s takes *%s or *Service, never another receiver", name, on)
			}
		}
	}
	assert.Equal(t, len(files), parsed, "the two files parsed")
	slices.Sort(held)
	fields := []string{"bundles", "logger", "repo"}
	assert.Equal(t, fields, held, "the query log holds the three fields alone: no field leads into another family")
	assert.Equal(t, map[string]int{on: 1}, structs, "the type, declared once as a struct, and no field of it the service")
	assert.Equal(t, map[string]int{"bundleFilterer": 1}, interfaces, "the interface of the one cross, of its one method")
	assert.Equal(t, 1, declared, "the two files declare one interface alone: a second door to the service would be one too many")
	assert.Equal(t, map[string]int{"feedBundle": 1}, throughField, "the cross is read once, on the field of its interface")
	assert.Equal(t, []string{"FoldQueryLog", "PruneQueryLog", "Queries", "QueryByID", "QueryMisses", "RecentQueries",
		"foldQueryLogAt", "missNames"}, slices.Sorted(maps.Keys(methods)), "the query log's eight methods on the query log")
	assert.Equal(t, forwarded, slices.Sorted(maps.Keys(onService)), "on the service, in the two files: the six names alone")
	assert.Equal(t, fields, slices.Sorted(maps.Keys(read)), "the three fields are read, and on the query log alone")

	// New makes the query log over what the service was given, and the service itself stands behind the cross.
	svc := New(&countedStore{}, nil, nil, Config{})
	require.NotNil(t, svc.queryLog, "New makes the query log")
	assert.Same(t, svc.logger, svc.queryLog.logger, "New feeds the query log the logger, after its default")
	assert.Same(t, svc.repo, svc.queryLog.repo, "New feeds the query log the service's store")
	assert.Same(t, svc, svc.queryLog.bundles, "the service itself is what the cross's field holds")
	_, has := reflect.TypeFor[Service]().FieldByName("queryLog")
	assert.True(t, has, "the service holds the query log")
}

// fieldReads names every read of one of fields in a body: the value it is read on, by its name, and the field. A
// field read on anything but a name — a call's answer, an index — is not read on the receiver, and is named with
// its owner empty.
func fieldReads(body *ast.BlockStmt, fields []string) []struct{ x, sel string } {
	var out []struct{ x, sel string }
	ast.Inspect(body, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || !slices.Contains(fields, sel.Sel.Name) {
			return true
		}
		owner, _ := sel.X.(*ast.Ident)
		x := ""
		if owner != nil {
			x = owner.Name
		}
		out = append(out, struct{ x, sel string }{x, sel.Sel.Name})
		return true
	})
	return out
}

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

// The journal holds what its nine methods read, and never the service: in journal.go the type journal is declared
// once, as a struct no field of which is Service, and none of its methods names a value svc — each of its four fields
// is read on its own receiver, and no method of it crosses into another family. Nine methods stand on *journal, and
// on *Service the eight exported names alone, each one statement calling its own name on the service's journal. New
// makes the journal, and the service holds neither of the two counters. A unit test: it reads the source and starts
// no server. The file is named and asserted parsed, so a guard on an empty set would not pass.
func TestTheJournalHoldsWhatItReads(t *testing.T) {
	const (
		file = "journal.go"
		on   = "journal"
	)
	forwarded := []string{"AnswerBytes", "FoldJournal", "Journal", "JournalLost", "JournalPage", "JournalPageOf", "PruneJournal", "TokenUsed"}
	f, err := parser.ParseFile(gotoken.NewFileSet(), file, nil, 0)
	require.NoError(t, err, "the file parsed")

	structs := map[string]int{}
	walkDeclarations(t, file, f, []string{on}, nil, structs, map[string]int{})
	walkBodies(t, file, f, on, nil, map[string]int{})
	assert.Equal(t, map[string]int{on: 1}, structs, "the type, declared once as a struct, and no field of it the service")
	// The file declares no interface of its own, and the type holds four fields alone: a call into another family
	// has no field to go through. Both are counted here, not by the walks, which count what a cross names.
	declared, held := 0, []string{}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != gotoken.TYPE {
			continue
		}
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
				for _, name := range field.Names {
					held = append(held, name.Name)
				}
			}
		}
	}
	assert.Zero(t, declared, "the file declares no interface: the one door to the store is the store's own")
	fields := []string{"journalLost", "logger", "repo", "tokenUse"}
	slices.Sort(held)
	assert.Equal(t, fields, held, "the journal holds the four fields alone: no field leads into another family")

	// Each of the journal's fields is read by its methods, and each read is on the receiver of the method.
	methods, read := map[string]bool{}, map[string]bool{}
	onService := map[string]bool{}
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Recv == nil {
			continue
		}
		switch receiverType(fd) {
		case on:
			methods[fd.Name.Name] = true
			recv := fd.Recv.List[0].Names[0].Name
			assert.Equal(t, "j", recv, "%s takes the receiver j", fd.Name.Name)
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				owner, ok := sel.X.(*ast.Ident)
				if !ok || !slices.Contains(fields, sel.Sel.Name) {
					return true
				}
				read[sel.Sel.Name] = true
				assert.Equal(t, recv, owner.Name, "%s reads %s on its own receiver", fd.Name.Name, sel.Sel.Name)
				return true
			})
		case "Service":
			onService[fd.Name.Name] = true
			assertForwarded(t, fd, on)
		default:
			t.Fatalf("%s takes *%s or *Service, never another receiver", fd.Name.Name, on)
		}
	}
	assert.Equal(t, []string{"AnswerBytes", "FoldJournal", "Journal", "JournalLost", "JournalPage", "JournalPageOf",
		"PruneJournal", "TokenUsed", "journalPageIn"}, slices.Sorted(maps.Keys(methods)), "the journal's nine methods on the journal")
	assert.Equal(t, forwarded, slices.Sorted(maps.Keys(onService)), "on the service, in the file: the eight names alone")
	assert.Equal(t, fields, slices.Sorted(maps.Keys(read)), "the four fields are read, and on the journal alone")

	// New makes the journal over what the service was given, and the two counters are the journal's alone.
	repo := &countedStore{}
	svc := New(repo, nil, nil, Config{})
	require.NotNil(t, svc.journal, "New makes the journal")
	assert.Same(t, svc.logger, svc.journal.logger, "New feeds the journal the logger, after its default")
	assert.Same(t, svc.repo, svc.journal.repo, "New feeds the journal the service's store")
	service := reflect.TypeFor[Service]()
	for _, gone := range []string{"journalLost", "tokenUse"} {
		_, has := service.FieldByName(gone)
		assert.False(t, has, "the service holds no field %s: the counter is the journal's", gone)
	}
}

// assertForwarded reads a method of the service as a forwarder to the type on: one statement, calling the method's
// own name on the service's field of that type, each parameter in its position.
func assertForwarded(t *testing.T, fd *ast.FuncDecl, on string) {
	t.Helper()
	name := fd.Name.Name
	require.Len(t, fd.Body.List, 1, "%s is one statement", name)
	var call *ast.CallExpr
	switch stmt := fd.Body.List[0].(type) {
	case *ast.ReturnStmt:
		require.Len(t, stmt.Results, 1, "%s returns one value: the answer of the method it forwards to", name)
		call, _ = stmt.Results[0].(*ast.CallExpr)
	case *ast.ExprStmt:
		call, _ = stmt.X.(*ast.CallExpr)
	default:
		t.Fatalf("%s is a return or a call, never %T", name, stmt)
	}
	require.NotNil(t, call, "%s is one call", name)
	require.NotNil(t, fd.Type.Params, "%s takes what it forwards", name)
	var given []string
	for _, field := range fd.Type.Params.List {
		for _, name := range field.Names {
			given = append(given, name.Name)
		}
	}
	require.Len(t, call.Args, len(given), "%s forwards every parameter it takes", name)
	for i, want := range given {
		arg, isIdent := call.Args[i].(*ast.Ident)
		require.True(t, isIdent, "%s forwards the parameter %s as it was given", name, want)
		assert.Equal(t, want, arg.Name, "%s forwards %s in its position", name, want)
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	require.True(t, ok, "%s calls a method on a field", name)
	assert.Equal(t, name, sel.Sel.Name, "%s forwards to its own name", name)
	field, ok := sel.X.(*ast.SelectorExpr)
	require.True(t, ok, "%s is called on a field of the service", name)
	assert.Equal(t, on, field.Sel.Name, "%s is called on the service's %s", name, on)
	recv, ok := field.X.(*ast.Ident)
	require.True(t, ok, "the %s is the receiver's own field", on)
	assert.Equal(t, fd.Recv.List[0].Names[0].Name, recv.Name, "%s forwards through its receiver's %s", name, on)
}

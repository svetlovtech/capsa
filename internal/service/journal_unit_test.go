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

// The journal holds what its seven methods read, and never the service: in journal.go the type journal is declared
// once, as a struct no field of which is Service, and none of its methods names a value svc — each of its four fields
// is read on its own receiver, and no method of it crosses into another family. Seven methods stand on *journal, and
// on *Service the six exported names alone, each one statement calling its own name on the service's journal. New
// makes the journal, and the service holds neither of the two counters. A unit test: it reads the source and starts
// no server. The file is named and asserted parsed, so a guard on an empty set would not pass.
func TestTheJournalHoldsWhatItReads(t *testing.T) {
	const (
		file = "journal.go"
		on   = "journal"
	)
	forwarded := []string{"Journal", "JournalLost", "JournalPage", "JournalPageOf", "PruneJournal", "TokenUsed"}
	f, err := parser.ParseFile(gotoken.NewFileSet(), file, nil, 0)
	require.NoError(t, err, "the file parsed")

	structs, interfaces, throughField := map[string]int{}, map[string]int{}, map[string]int{}
	walkDeclarations(t, file, f, []string{on}, nil, structs, interfaces)
	walkBodies(t, file, f, on, nil, throughField)
	assert.Equal(t, map[string]int{on: 1}, structs, "the type, declared once as a struct, and no field of it the service")
	assert.Empty(t, interfaces, "no interface is declared for a call of the journal")
	assert.Empty(t, throughField, "no call of the journal crosses into another family")

	// Each of the journal's fields is read by its methods, and each read is on the receiver of the method.
	fields := []string{"journalLost", "logger", "repo", "tokenUse"}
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
		}
	}
	assert.Equal(t, []string{"Journal", "JournalLost", "JournalPage", "JournalPageOf", "PruneJournal", "TokenUsed",
		"journalPageIn"}, slices.Sorted(maps.Keys(methods)), "the journal's seven methods on the journal")
	assert.Equal(t, forwarded, slices.Sorted(maps.Keys(onService)), "on the service, in the file: the six names alone")
	assert.Equal(t, fields, slices.Sorted(maps.Keys(read)), "the four fields are read, and on the journal alone")

	// New makes the journal over what the service was given, and the two counters are the journal's alone.
	svc := New(nil, nil, nil, Config{})
	require.NotNil(t, svc.journal, "New makes the journal")
	assert.Same(t, svc.logger, svc.journal.logger, "New feeds the journal the logger, after its default")
	assert.Equal(t, svc.repo, svc.journal.repo, "New feeds the journal the service's store")
	service := reflect.TypeFor[Service]()
	for _, gone := range []string{"journalLost", "tokenUse"} {
		_, has := service.FieldByName(gone)
		assert.False(t, has, "the service holds no field %s: the counter is the journal's", gone)
	}
}

// assertForwarded reads a method of the service as a forwarder to the type on: one statement, calling the method's
// own name on the service's field of that type.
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

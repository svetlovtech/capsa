package service

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The console's login stands on a type of its own: each of the 21 bodies is a method of *console, and on *Service
// each of their 16 exported names is ONE statement — a return of one call through the service's field — and none
// of the other 5 is declared. A body grown back into the service and a forwarder grown into a body are both
// refused here. This is a unit test: it reads the source and starts no server. The files are named, so a guard on
// an empty set would not pass: the test asserts each was parsed.
func TestTheConsoleLoginStandsOnATypeOfItsOwn(t *testing.T) {
	const console = "console"
	exported := []string{"Login", "AddUser", "AddUserAs", "SetUserRole", "SetUserBundles", "UserGrants", "ListUsers",
		"SetUserPassword", "SetUserDisabled", "AssertEnvAdmin", "ExpireSessions", "SessionToken", "SessionOn",
		"HoldsGroup", "UserOfSession", "Logout"}
	moved := map[string]bool{}
	for _, m := range append(exported, "auditRefused", "isEnvAdmin", "grantsBySlug", "userByLogin", "publicUser") {
		moved[m] = true
	}
	files := []string{"users.go", "session.go"}
	declared, onOwn, through := 0, map[string]bool{}, map[string]bool{}
	parsed := 0
	for _, name := range files {
		f, err := parser.ParseFile(gotoken.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		parsed++
		for _, decl := range f.Decls {
			if gd, ok := decl.(*ast.GenDecl); ok && gd.Tok == gotoken.TYPE {
				for _, spec := range gd.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name.Name == console {
						declared++
					}
				}
			}
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) != 1 || !moved[fd.Name.Name] {
				continue
			}
			star, ok := fd.Recv.List[0].Type.(*ast.StarExpr)
			require.True(t, ok, "%s: %s is declared on a pointer", name, fd.Name.Name)
			id, ok := star.X.(*ast.Ident)
			require.True(t, ok, "%s: %s is declared on a named type", name, fd.Name.Name)
			switch id.Name {
			case console:
				onOwn[fd.Name.Name] = true
			case "Service":
				assert.True(t, fd.Name.IsExported(), "%s: %s is declared on *Service — its body left for %s", name, fd.Name.Name, console)
				require.Len(t, fd.Body.List, 1, "%s: %s on *Service is one statement", name, fd.Name.Name)
				ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
				require.True(t, ok, "%s: %s on *Service returns", name, fd.Name.Name)
				require.Len(t, ret.Results, 1, "%s: %s on *Service returns one call", name, fd.Name.Name)
				call, ok := ret.Results[0].(*ast.CallExpr)
				require.True(t, ok, "%s: %s on *Service calls", name, fd.Name.Name)
				sel, ok := call.Fun.(*ast.SelectorExpr)
				require.True(t, ok, "%s: %s on *Service calls a method", name, fd.Name.Name)
				field, ok := sel.X.(*ast.SelectorExpr)
				require.True(t, ok, "%s: %s on *Service calls through a field", name, fd.Name.Name)
				svc, ok := field.X.(*ast.Ident)
				require.True(t, ok, "%s: %s on *Service calls through the receiver's field", name, fd.Name.Name)
				assert.Equal(t, "s."+console+"."+fd.Name.Name, svc.Name+"."+field.Sel.Name+"."+sel.Sel.Name, name)
				through[fd.Name.Name] = true
			}
		}
	}
	assert.Len(t, files, parsed, "every file read")
	assert.Equal(t, 1, declared, "the type is declared once")
	assert.Len(t, moved, 21)
	for m := range moved {
		assert.True(t, onOwn[m], "%s is a method of *%s", m, console)
	}
	assert.ElementsMatch(t, exported, sortedKeys(through), "the forwarders on *Service")
}

// sortedKeys names a map's keys in order, for a comparison that does not depend on a map's walk.
func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

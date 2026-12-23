package service

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The console's login and the agent tokens hold what they read, and never the service: no field of either type
// is *Service, no body of their five files names a value svc, and each of the five calls that cross into another
// family is read on a field whose type is an interface of that one method — declared once, beside the body that
// reads it, and satisfied by *Service, by *tokens or by *console, as New feeds them (service.go). The one field
// set after a construction — the console's groups, which are the tokens — is left set by New. This is a unit
// test: it reads the source and starts no server. The five files are named and each is asserted parsed, so a
// guard on an empty set would not pass.
func TestTheLoginAndTheTokensHoldWhatTheyRead(t *testing.T) {
	const console, tokens = "console", "tokens"
	// A call that crosses: the field it is read on and the interface of that field.
	type cross struct{ field, iface string }
	crosses := map[string]cross{
		"ListBundles":  {"bundles", "bundleLister"},
		"ToolGroups":   {"groups", "groupSource"},
		"bundle":       {"bundles", "bundleResolver"},
		"userByLogin":  {"accounts", "accountReader"},
		"validWebhook": {"rule", "webhookRule"},
	}
	files := []string{"users.go", "session.go", "tokens.go", "token_mint.go", "token_webhook.go"}
	structs, interfaces, throughField := map[string]int{}, map[string]int{}, map[string]int{}
	parsed := 0
	for _, name := range files {
		f, err := parser.ParseFile(gotoken.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		parsed++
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
				switch ty := ts.Type.(type) {
				case *ast.StructType:
					if ts.Name.Name != console && ts.Name.Name != tokens {
						continue
					}
					structs[ts.Name.Name]++
					for _, field := range ty.Fields.List {
						assert.NotEqual(t, "Service", typeName(field.Type), "%s: %s holds what it reads, never the service", name, ts.Name.Name)
					}
				case *ast.InterfaceType:
					for call, c := range crosses {
						if ts.Name.Name != c.iface {
							continue
						}
						interfaces[c.iface]++
						require.Len(t, ty.Methods.List, 1, "%s: %s is the one method its reader reads", name, c.iface)
						require.Len(t, ty.Methods.List[0].Names, 1, "%s: %s names a method", name, c.iface)
						assert.Equal(t, call, ty.Methods.List[0].Names[0].Name, "%s: %s's method", name, c.iface)
					}
				}
			}
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || fd.Recv.List == nil || len(fd.Recv.List) != 1 || len(fd.Recv.List[0].Names) != 1 {
				continue
			}
			recv := fd.Recv.List[0].Names[0].Name
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.Ident:
					assert.NotEqual(t, "svc", v.Name, "%s: no value named svc — the types hold what they read", name)
				case *ast.CallExpr:
					call, ok := v.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					c, isCross := crosses[call.Sel.Name]
					if !isCross {
						return true
					}
					field, isField := call.X.(*ast.SelectorExpr)
					if !isField {
						// The type's own method, on its receiver.
						owner, isIdent := call.X.(*ast.Ident)
						assert.True(t, isIdent && owner.Name == recv, "%s: %s is called on the receiver or on a field", name, call.Sel.Name)
						return true
					}
					owner, ok := field.X.(*ast.Ident)
					require.True(t, ok && owner.Name == recv, "%s: %s is read on a field of the type", name, call.Sel.Name)
					assert.Equal(t, c.field, field.Sel.Name, "%s: %s is read on the field of its interface", name, call.Sel.Name)
					throughField[call.Sel.Name]++
				}
				return true
			})
		}
	}
	assert.Equal(t, len(files), parsed, "the five files parsed")
	assert.Equal(t, map[string]int{console: 1, tokens: 1}, structs, "the two types, each declared once")
	assert.Equal(t, map[string]int{"bundleLister": 1, "groupSource": 1, "bundleResolver": 1, "accountReader": 1, "webhookRule": 1},
		interfaces, "the five interfaces, each declared once")
	assert.Equal(t, map[string]int{"ListBundles": 1, "ToolGroups": 1, "bundle": 1, "userByLogin": 1, "validWebhook": 1},
		throughField, "each call that crosses is read on the field of its interface, once")

	// New closes the cycle — the console reads the tokens for the groups, the tokens read the console for an
	// account — and leaves the one field set after a construction set.
	svc := New(nil, nil, nil, Config{})
	require.NotNil(t, svc.Console(), "New makes the console's login")
	require.NotNil(t, svc.Tokens(), "New makes the agent tokens")
	assert.Same(t, svc.Tokens(), svc.Console().groups, "New leaves the console's groups set to the tokens")
}

// typeName names a field's type as it is written: an identifier, a pointer to one, or a package's.
func typeName(expr ast.Expr) string {
	switch ty := expr.(type) {
	case *ast.Ident:
		return ty.Name
	case *ast.StarExpr:
		return typeName(ty.X)
	case *ast.SelectorExpr:
		return ty.Sel.Name
	}
	return ""
}

package service

import (
	"go/ast"
	gotoken "go/token"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The guards of what a type holds walk the files of its family by two walks, written once here: the declarations
// of the type and of the interfaces of its crosses, and the bodies of its methods. A test that reads the source
// starts no server.

// cross is a call that crosses into another family: the field it is read on and the interface of that field.
type cross struct{ field, iface string }

// walkDeclarations reads a file's type declarations for the types named in types. Each is counted in structs, as it
// is declared, and none of its fields is Service — a type holds what it reads, never the service. Each interface a
// cross names is counted in interfaces and is one method: the one its reader reads.
func walkDeclarations(t *testing.T, name string, f *ast.File, types []string, crosses map[string]cross, structs, interfaces map[string]int) {
	t.Helper()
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
				if !slices.Contains(types, ts.Name.Name) {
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
}

// walkBodies reads a file's methods: every one with a receiver, or only those on the type on names when it is
// named. It refuses an identifier named svc — the type holds what it reads, never the service — and reads each
// call a cross names on a field of the receiver, whose type is that call's interface, never on the receiver. The
// calls met are counted in throughField.
func walkBodies(t *testing.T, name string, f *ast.File, on string, crosses map[string]cross, throughField map[string]int) {
	t.Helper()
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Recv == nil || fd.Recv.List == nil || len(fd.Recv.List) != 1 || len(fd.Recv.List[0].Names) != 1 {
			continue
		}
		if on != "" && receiverType(fd) != on {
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

// receiverType names the type a method is declared on through a pointer, "" when its receiver is of another shape.
func receiverType(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) != 1 {
		return ""
	}
	star, ok := fd.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return ""
	}
	id, ok := star.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return id.Name
}

package service

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The console's login and the agent tokens stand on two types of their own: each of the 44 bodies is a method of
// *console or of *tokens, none of their names is declared on *Service, and the service answers each type by one
// accessor — a door calls a method on the value and never names the type. A body grown back into the service and a
// forwarder grown again are both refused here. This is a unit test: it reads the source and starts no server. Every
// file of the package is read, the tests' aside, so a guard on an empty set would not pass: each is asserted parsed.
func TestTheLoginAndTheTokensStandOnTypesOfTheirOwn(t *testing.T) {
	const console, tokens = "console", "tokens"
	entries, readErr := os.ReadDir(".")
	require.NoError(t, readErr)
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			files = append(files, name)
		}
	}
	require.NotEmpty(t, files, "the files of the package")
	family := map[string]string{
		// The console's login.
		"Login": console, "AddUser": console, "AddUserAs": console, "SetUserRole": console,
		"SetUserBundles": console, "UserGrants": console, "ListUsers": console, "SetUserPassword": console,
		"SetUserDisabled": console, "AssertEnvAdmin": console, "ExpireSessions": console, "SessionToken": console,
		"SessionOn": console, "HoldsGroup": console, "UserOfSession": console, "Logout": console,
		// The agent tokens.
		"CreateToken": tokens, "ToolGroups": tokens, "CreateTokenWithGroups": tokens,
		"CreateTokenWithExpiry": tokens, "Authenticate": tokens, "ListTokens": tokens, "ListTokensAs": tokens,
		"RevokeToken": tokens, "RevokeTokenAs": tokens, "RevokeTokenByName": tokens, "MintToken": tokens,
		"SetTokenWebhookAs": tokens, "ClearTokenWebhookAs": tokens,
		// The two families' own, never on the service.
		"auditRefused": console, "isEnvAdmin": console, "grantsBySlug": console, "userByLogin": console,
		"publicUser": console, "mintInstalled": tokens, "readTokenRequest": tokens, "tokenExpiry": tokens,
		"mintUnderName": tokens, "tokenBundles": tokens, "revokedUnderName": tokens, "readMint": tokens,
		"mintForAccount": tokens, "tokenWebhook": tokens, "attachWebhook": tokens,
	}
	declared := map[string]int{}
	onOwn := map[string]bool{}
	parsed := 0
	for _, name := range files {
		f, err := parser.ParseFile(gotoken.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		parsed++
		for _, decl := range f.Decls {
			if gd, ok := decl.(*ast.GenDecl); ok && gd.Tok == gotoken.TYPE {
				for _, spec := range gd.Specs {
					if ts := spec.(*ast.TypeSpec); ts.Name.Name == console || ts.Name.Name == tokens {
						declared[ts.Name.Name]++
					}
				}
			}
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) != 1 || family[fd.Name.Name] == "" {
				continue
			}
			recv, ok := fd.Recv.List[0].Type.(*ast.StarExpr)
			require.True(t, ok, "%s: %s is declared on a pointer", name, fd.Name.Name)
			id, ok := recv.X.(*ast.Ident)
			require.True(t, ok, "%s: %s is declared on a named type", name, fd.Name.Name)
			if id.Name == family[fd.Name.Name] {
				onOwn[fd.Name.Name] = true
				continue
			}
			t.Errorf("%s: %s is declared on *%s — a body of *%s's, never elsewhere", name, fd.Name.Name, id.Name,
				family[fd.Name.Name])
		}
	}
	assert.Len(t, files, parsed, "every file read")
	assert.Equal(t, map[string]int{console: 1, tokens: 1}, declared, "each type is declared once")
	assert.Len(t, family, 44)
	for method, typ := range family {
		assert.True(t, onOwn[method], "%s is a method of *%s", method, typ)
	}
	assertAccessors(t)
}

// assertAccessors reads service.go: Console and Tokens are each declared once on *Service and are one statement after
// at most a nil guard — the family's field of the receiver. A door takes the value by them and names neither type.
func assertAccessors(t *testing.T) {
	t.Helper()
	f, err := parser.ParseFile(gotoken.NewFileSet(), "service.go", nil, 0)
	require.NoError(t, err)
	seen := map[string]bool{}
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || (fd.Name.Name != "Console" && fd.Name.Name != "Tokens") {
			continue
		}
		require.NotNil(t, fd.Recv, "service.go: %s is a method", fd.Name.Name)
		require.Len(t, fd.Recv.List, 1, "service.go: %s has one receiver", fd.Name.Name)
		recv, ok := fd.Recv.List[0].Type.(*ast.StarExpr)
		require.True(t, ok, "service.go: %s is declared on a pointer", fd.Name.Name)
		id, ok := recv.X.(*ast.Ident)
		require.True(t, ok, "service.go: %s is declared on a named type", fd.Name.Name)
		assert.Equal(t, "Service", id.Name, "service.go: %s is declared on *Service", fd.Name.Name)
		body := fd.Body.List
		if len(body) == 2 {
			// A nil guard may stand first: a nil service answers nil (TestRouteTable mounts a table with no service).
			guard, ok := body[0].(*ast.IfStmt)
			require.True(t, ok, "service.go: %s begins with a nil guard or returns", fd.Name.Name)
			bin, ok := guard.Cond.(*ast.BinaryExpr)
			require.True(t, ok && bin.Op == gotoken.EQL, "service.go: %s compares with ==", fd.Name.Name)
			lhs, lok := bin.X.(*ast.Ident)
			rhs, rok := bin.Y.(*ast.Ident)
			require.True(t, lok && rok && lhs.Name == "s" && rhs.Name == "nil", "service.go: %s reads s == nil", fd.Name.Name)
			require.Len(t, guard.Body.List, 1, "service.go: %s guards one statement", fd.Name.Name)
			nilRet, ok := guard.Body.List[0].(*ast.ReturnStmt)
			require.True(t, ok, "service.go: %s returns in its guard", fd.Name.Name)
			require.Len(t, nilRet.Results, 1, "service.go: %s returns one value in its guard", fd.Name.Name)
			nilID, ok := nilRet.Results[0].(*ast.Ident)
			require.True(t, ok && nilID.Name == "nil", "service.go: %s returns nil in its guard", fd.Name.Name)
			body = body[1:]
		}
		require.Len(t, body, 1, "service.go: %s is one statement after its nil guard", fd.Name.Name)
		ret, ok := body[0].(*ast.ReturnStmt)
		require.True(t, ok, "service.go: %s returns", fd.Name.Name)
		require.Len(t, ret.Results, 1, "service.go: %s returns one value", fd.Name.Name)
		sel, ok := ret.Results[0].(*ast.SelectorExpr)
		require.True(t, ok, "service.go: %s returns a field", fd.Name.Name)
		svc, ok := sel.X.(*ast.Ident)
		require.True(t, ok, "service.go: %s returns a field of the receiver", fd.Name.Name)
		assert.Equal(t, "s", svc.Name)
		assert.Equal(t, strings.ToLower(fd.Name.Name), sel.Sel.Name, "service.go: %s returns its family's field", fd.Name.Name)
		seen[fd.Name.Name] = true
	}
	assert.Equal(t, map[string]bool{"Console": true, "Tokens": true}, seen, "the two accessors on *Service")
}

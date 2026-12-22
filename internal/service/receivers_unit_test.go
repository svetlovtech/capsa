package service

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The console's login and the agent tokens stand on two types of their own: each of the 44 bodies is a method of
// *console or of *tokens, and on *Service each of their 29 exported names is ONE statement — a call through the
// service's field — and none of the other 15 is declared. A body grown back into the service and a forwarder
// grown into a body are both refused here. This is a unit test: it reads the source and starts no server. The
// files are named, so a guard on an empty set would not pass: the test asserts each was parsed.
func TestTheLoginAndTheTokensStandOnTypesOfTheirOwn(t *testing.T) {
	const console, tokens = "console", "tokens"
	files := []string{"users.go", "session.go", "tokens.go", "token_mint.go", "token_webhook.go"}
	family := map[string]string{
		// The console's login: exported, reached through the service.
		"Login": console, "AddUser": console, "AddUserAs": console, "SetUserRole": console,
		"SetUserBundles": console, "UserGrants": console, "ListUsers": console, "SetUserPassword": console,
		"SetUserDisabled": console, "AssertEnvAdmin": console, "ExpireSessions": console, "SessionToken": console,
		"SessionOn": console, "HoldsGroup": console, "UserOfSession": console, "Logout": console,
		// The agent tokens: exported, reached through the service.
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
	onOwn, forwarded := map[string]bool{}, map[string]bool{}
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
			switch typ := id.Name; {
			case typ == family[fd.Name.Name]:
				onOwn[fd.Name.Name] = true
			case typ != "Service" || family[fd.Name.Name] == "":
				continue
			case fd.Name.IsExported():
				assert.Len(t, fd.Body.List, 1, "%s: %s on *Service is one statement", name, fd.Name.Name)
				ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
				require.True(t, ok, "%s: %s on *Service returns", name, fd.Name.Name)
				require.Len(t, ret.Results, 1, "%s: %s on *Service returns one call", name, fd.Name.Name)
				call, ok := ret.Results[0].(*ast.CallExpr)
				require.True(t, ok, "%s: %s on *Service calls", name, fd.Name.Name)
				sel, ok := call.Fun.(*ast.SelectorExpr)
				require.True(t, ok, "%s: %s on *Service calls a method", name, fd.Name.Name)
				through, ok := sel.X.(*ast.SelectorExpr)
				require.True(t, ok, "%s: %s on *Service calls through a field", name, fd.Name.Name)
				svc, ok := through.X.(*ast.Ident)
				require.True(t, ok, "%s: %s on *Service calls through a field of the receiver", name, fd.Name.Name)
				assert.Equal(t, "s", svc.Name, name)
				assert.Equal(t, family[fd.Name.Name], through.Sel.Name, "%s: %s is reached through its family's field", name, fd.Name.Name)
				assert.Equal(t, fd.Name.Name, sel.Sel.Name, name)
				forwarded[fd.Name.Name] = true
			default:
				t.Errorf("%s: %s is declared on *Service — its body left for %s", name, fd.Name.Name, family[fd.Name.Name])
			}
		}
	}
	assert.Len(t, files, parsed, "every file read")
	assert.Equal(t, map[string]int{console: 1, tokens: 1}, declared, "each type is declared once")
	assert.Len(t, family, 44)
	for method, typ := range family {
		assert.True(t, onOwn[method], "%s is a method of *%s", method, typ)
		if ast.IsExported(method) {
			assert.True(t, forwarded[method], "%s is reached through *Service", method)
		}
	}
	assert.Len(t, forwarded, 29, "the forwarders on *Service")
	assertAccessors(t)
}

// assertAccessors reads service.go: Console and Tokens are each declared once on *Service and are ONE statement — the
// family's field of the receiver. A door takes the value by them and names neither type.
func assertAccessors(t *testing.T) {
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
		require.Len(t, fd.Body.List, 1, "service.go: %s is one statement", fd.Name.Name)
		ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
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

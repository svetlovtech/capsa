package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pluginConsoleLine is a line of the console alone that a plugin mounts through OnConsole, as
// internal/ext/tasks/routes.go writes it.
var pluginConsoleLine = regexp.MustCompile(`(?m)^\s*api\.OnConsole\(`)

// scopesSentence is the sentence of the Tokens' scopes on the routes of /api/admin that take a scope beside
// admin, its count captured: it is a bearer's count — the lines a token takes by the scope they name — and
// never the console's in all.
var scopesSentence = regexp.MustCompile(`([a-z-]+) of its routes take besides the scope they name`)

// consoleLine is a line of the table of routes written through consoleOnly: its method, its
// pattern and the modifiers chained after it.
type consoleLine struct {
	method, pattern string
	modifiers       []string
}

// tableLines answers the elements of the table of routes as the syntax tree holds them: the
// literal of []route that (*Handler).routes opens in v1.go and what it appends to it after.
func tableLines(t *testing.T) []ast.Expr {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), "v1.go", nil, 0)
	require.NoError(t, err)
	var routes *ast.FuncDecl
	for _, d := range parsed.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == "routes" {
			routes = f
		}
	}
	require.NotNil(t, routes, "v1.go: (*Handler).routes builds the table of routes")
	var lines []ast.Expr
	ofTable := func(e ast.Expr) bool {
		if name, ok := e.(*ast.Ident); ok {
			return name.Name == "table"
		}
		return false
	}
	ast.Inspect(routes.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if len(n.Rhs) != 1 {
				return true
			}
			if lit, ok := n.Rhs[0].(*ast.CompositeLit); ok {
				if array, ok := lit.Type.(*ast.ArrayType); ok {
					if elt, ok := array.Elt.(*ast.Ident); ok && elt.Name == "route" {
						lines = append(lines, lit.Elts...)
					}
				}
				return false
			}
		case *ast.CallExpr:
			if name, ok := n.Fun.(*ast.Ident); ok && name.Name == "append" && len(n.Args) > 1 && ofTable(n.Args[0]) {
				lines = append(lines, n.Args[1:]...)
			}
		}
		return true
	})
	require.NotEmpty(t, lines, "v1.go: the table of routes is not empty")
	return lines
}

// stringOf is an argument of a line as it was written, a literal's quotes away.
func stringOf(e ast.Expr) string {
	text := types.ExprString(e)
	if unquoted, err := strconv.Unquote(text); err == nil {
		return unquoted
	}
	return text
}

// asConsoleLine reads an element of the table written through consoleOnly(…), with the modifiers
// chained after it; an element written any other way answers false.
func asConsoleLine(elt ast.Expr) (consoleLine, bool) {
	call, ok := elt.(*ast.CallExpr)
	if !ok {
		return consoleLine{}, false
	}
	var line consoleLine
	for {
		switch f := call.Fun.(type) {
		case *ast.Ident:
			if f.Name != "consoleOnly" || len(call.Args) < 2 {
				return consoleLine{}, false
			}
			line.method, line.pattern = stringOf(call.Args[0]), stringOf(call.Args[1])
			return line, true
		case *ast.SelectorExpr:
			line.modifiers = append([]string{f.Sel.Name}, line.modifiers...)
			inner, ok := f.X.(*ast.CallExpr)
			if !ok {
				return consoleLine{}, false
			}
			call = inner
		default:
			return consoleLine{}, false
		}
	}
}

// written sorts the lines as method and pattern, to compare them with a page's list.
func written(lines []consoleLine) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, l.method+" "+l.pattern)
	}
	slices.Sort(out)
	return out
}

// says holds a phrase of a page: its absence names the phrase, never the page.
func says(t *testing.T, page, phrase, what string) {
	t.Helper()
	require.True(t, strings.Contains(page, phrase), "SECURITY.md: %s — the page does not say %q", what, phrase)
}

// words prints a number as a page does, in words up to ninety-nine.
func words(n int) string {
	units := []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}
	teens := []string{"ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	tens := []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
	switch {
	case n < 10:
		return units[n]
	case n < 20:
		return teens[n-10]
	case n < 100:
		if n%10 == 0 {
			return tens[n/10]
		}
		return tens[n/10] + "-" + units[n%10]
	}
	return strconv.Itoa(n)
}

// SECURITY.md counts the lines of the console alone as the table writes them and the tasks'
// plugin mounts them, and names the lines a bearer takes by the admin scope alone: a line moved
// to a bearer of a lesser scope, or another number in the page, is red here. The sentence of the
// scopes counts what a bearer takes by the scope they name, never the console's in all. Files
// alone: no server, no configuration.
func TestSecurityPageCountsTheConsoleLines(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "SECURITY.md"))
	require.NoError(t, err)
	page := strings.ToLower(strings.Join(strings.Fields(string(raw)), " "))

	var lines, owners, adminBearer []consoleLine
	for _, elt := range tableLines(t) {
		line, ok := asConsoleLine(elt)
		if !ok {
			continue
		}
		lines = append(lines, line)
		if slices.Contains(line.modifiers, "byOwner") {
			owners = append(owners, line)
		}
		if slices.Contains(line.modifiers, "byAdminBearer") {
			adminBearer = append(adminBearer, line)
		}
	}
	tasksRaw, err := os.ReadFile(filepath.Join("..", "ext", "tasks", "routes.go"))
	require.NoError(t, err)
	ofPlugin := len(pluginConsoleLine.FindAllString(string(tasksRaw), -1))
	require.NotZero(t, ofPlugin, "internal/ext/tasks/routes.go mounts no line through OnConsole")

	t.Logf("the table's console lines %d, of an owner %d, the admin bearer's %d, the plugin's %d", len(lines), len(owners), len(adminBearer), ofPlugin)

	inAll := len(lines) + ofPlugin
	byAdminAlone := len(owners) + len(adminBearer)
	// The sentence of the scopes is held by its number alone, wherever the page puts it: the console's
	// total written there says a bearer of read or write reaches the journal and the six of an owner.
	said := scopesSentence.FindAllStringSubmatch(page, -1)
	require.Len(t, said, 1, "SECURITY.md: the sentence of the scopes is written once")
	require.Equal(t, words(inAll-byAdminAlone), said[0][1],
		"SECURITY.md: the sentence of the scopes counts the lines a bearer takes by the scope they name, never the console's in all")
	says(t, page, "the console's "+words(byAdminAlone)+" others a bearer takes by the `admin` scope alone",
		"in the sentence of the scopes, the console's lines a bearer takes by admin alone")
	says(t, page, words(inAll)+" routes of `/api/admin`, never on `/api/v1` — "+
		words(len(lines))+" the table of `internal/api/v1.go` writes and "+words(ofPlugin)+" the tasks' plugin mounts",
		"the console's lines, the table's and the plugin's")
	says(t, page, words(inAll-byAdminAlone)+" a bearer reaches with the scope they name",
		"the console's lines a bearer reaches by the scope they name")
	says(t, page, "the console's "+words(inAll-byAdminAlone)+" lines alone",
		"what a token with read and write and no admin reaches of /api/admin")
	says(t, page, "the "+words(byAdminAlone)+" others a bearer of",
		"the console's lines a bearer of read or write alone never reaches")
	says(t, page, words(len(owners))+" of a base under an owner's hand",
		"the lines of a base under an owner's hand")

	// The promise, pinned: a bearer of read or write alone reaches none of an owner's six nor the
	// journal — both are the admin scope's to a bearer.
	require.Equal(t, []string{
		"DELETE /bundles/{slug}",
		"DELETE /bundles/{slug}/members/{login}",
		"GET /bundles/{slug}/members",
		"GET /bundles/{slug}/tokens",
		"PATCH /bundles/{slug}",
		"PUT /bundles/{slug}/members/{login}",
	}, written(owners), "the lines of a base under an owner's hand are byOwner: a bearer takes them by the admin scope alone")
	require.Equal(t, []string{"GET /journal"}, written(adminBearer),
		"the journal is byAdminBearer: a bearer takes it by the admin scope alone")
}

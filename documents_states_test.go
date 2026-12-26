package capsa

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
)

// The pages say what stands and what does not. A route a page counts or
// names is a row of the table of routes, read as its file writes it; a file a
// page says is built is in the tree; what a page says is not built, the table
// has not. Files alone: no server, no configuration.
const (
	apiRoutesFile = "internal/api/v1.go"
	apiUsersFile  = "internal/api/users.go"
	filesPage     = "docs/files.md"
	rolesPage     = "docs/roles.md"
)

// apiRoute is a row of the table of routes as v1.go writes it: the method, the
// pattern, the handler, and whether it is a line of an owner of the base it
// names.
type apiRoute struct {
	method, pattern, handler string
	owner                    bool
}

// apiRoutes reads the rows of the table of routes: a call of one of its
// constructors that names a handler of `h`; a call wrapped in `byOwner()` is
// an owner's line.
func apiRoutes(t *testing.T) []apiRoute {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), apiRoutesFile, nil, 0)
	require.NoError(t, err)
	constructors := map[string]bool{
		"adminOnly": true, "consoleOnly": true, "both": true, "v1Only": true,
		"openRoute": true, "forAnySession": true,
	}
	owners := map[*ast.CallExpr]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "byOwner" {
			if inner, ok := sel.X.(*ast.CallExpr); ok {
				owners[inner] = true
			}
		}
		return true
	})
	var rows []apiRoute
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 3 {
			return true
		}
		name, ok := call.Fun.(*ast.Ident)
		if !ok || !constructors[name.Name] {
			return true
		}
		method, methodOK := call.Args[0].(*ast.BasicLit)
		pattern, patternOK := call.Args[1].(*ast.BasicLit)
		if !methodOK || !patternOK || method.Kind != token.STRING || pattern.Kind != token.STRING {
			return true
		}
		row := apiRoute{owner: owners[call]}
		row.method, _ = strconv.Unquote(method.Value)
		row.pattern, _ = strconv.Unquote(pattern.Value)
		for _, arg := range call.Args {
			if sel, ok := arg.(*ast.SelectorExpr); ok && sel.Sel != nil {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "h" {
					row.handler = sel.Sel.Name
				}
			}
		}
		if row.handler == "" {
			return true
		}
		rows = append(rows, row)
		return true
	})
	require.NotEmpty(t, rows, "%s: no row of the table of routes", apiRoutesFile)
	return rows
}

// handlerMethods are the names of the methods of Handler a file declares.
func handlerMethods(t *testing.T, path string) map[string]bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	require.NoError(t, err)
	names := map[string]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || fn.Name == nil {
			continue
		}
		names[fn.Name.Name] = true
	}
	require.NotEmpty(t, names, "%s: no method of the handler", path)
	return names
}

// pageText is a page as it stands.
func pageText(t *testing.T, page string) string {
	t.Helper()
	raw, err := os.ReadFile(page)
	require.NoError(t, err)
	return string(raw)
}

// TestPagesCountTheRoutesOfUsersAndOwners holds the counts the pages give of
// the users' routes and of an owner's lines to the table's own: the users'
// are the rows whose handlers users.go declares, an owner's the lines wrapped
// in byOwner().
func TestPagesCountTheRoutesOfUsersAndOwners(t *testing.T) {
	users := handlerMethods(t, apiUsersFile)
	var ofUsers, ofOwners int
	for _, row := range apiRoutes(t) {
		if users[row.handler] {
			ofUsers++
		}
		if row.owner {
			ofOwners++
		}
	}
	require.NotZero(t, ofUsers, "no row of the users")
	cases := []struct {
		page          string
		before, after string
		want          int
	}{
		{"AGENTS.md", "`users.go` (the ", " routes of the users", ofUsers},
		{"AGENTS.md", "`owner.go` (the ", " lines of an owner of a base", ofOwners},
		{rolesPage, "yes: the ", " routes under `/api/admin/users`", ofUsers},
		{rolesPage, "the journal, the users' ", " routes, the plugins'", ofUsers},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s %s‹n›%s", c.page, c.before, c.after), func(t *testing.T) {
			holdCount(t, c.page, c.before, c.after, c.want)
		})
	}
}

// pageRoute is a route a page writes in one span of backticks — `GET /path`.
var pageRoute = regexp.MustCompile("`(GET|POST|PUT|PATCH|DELETE) ([^`]+)`")

// routeElsewhere is a route the page of the roles names that the table of
// routes does not hold, with the name it is mounted under: the session's own
// stands in the bearer's list of the loopback-only routes, and login.go
// mounts it from there.
var routeElsewhere = map[string]string{"GET /me": "RouteMe"}

// asTheTableWrites is a page's path as the table writes it: a door's prefix
// away, the query away, an ellipsis as the three dots of a pattern.
func asTheTableWrites(page string) string {
	p := strings.ReplaceAll(page, "…", "...")
	for _, door := range []string{"/api/admin", "/api/v1"} {
		p = strings.TrimPrefix(p, door)
	}
	if query := strings.Index(p, "?"); query >= 0 {
		p = p[:query]
	}
	return p
}

// TestPagesNameTheRoutesTheySayAreBuilt holds every route the page of the
// roles writes in backticks to the table of routes: a row of that method,
// whose pattern is the page's — a path the page begins with an ellipsis is
// read by its end.
func TestPagesNameTheRoutesTheySayAreBuilt(t *testing.T) {
	rows := apiRoutes(t)
	named := pageRoute.FindAllStringSubmatch(pageText(t, rolesPage), -1)
	require.NotZero(t, len(named), "%s: no route in backticks", rolesPage)
	for _, m := range named {
		method, path := m[1], asTheTableWrites(m[2])
		t.Run(method+" "+path, func(t *testing.T) {
			for _, row := range rows {
				if row.method != method {
					continue
				}
				// A catch-all's parameter is read without its dots — `{path...}` is `{path}` — on both sides.
				rowPattern, pagePath := strings.ReplaceAll(row.pattern, "...}", "}"), strings.ReplaceAll(path, "...}", "}")
				if strings.HasPrefix(pagePath, ".../") && strings.HasSuffix(rowPattern, pagePath[3:]) {
					return
				}
				if rowPattern == pagePath {
					return
				}
			}
			if name, ok := routeElsewhere[method+" "+path]; ok {
				mounted := false
				for _, r := range bearer.LoopbackRoutes() {
					if r.Method == method && strings.HasSuffix(r.Pattern, path) {
						mounted = true
					}
				}
				require.True(t, mounted, "the bearer's loopback routes hold no %s %s, as the page names it", method, path)
				require.True(t, strings.Contains(pageText(t, "internal/api/login.go"), "bearer."+name),
					"internal/api/login.go does not mount bearer.%s", name)
				return
			}
			var have []string
			for _, row := range rows {
				if row.method == method {
					have = append(have, row.pattern)
				}
			}
			t.Fatalf("%s names %s %s: no row of the table of routes among %s", rolesPage, method, path, strings.Join(have, ", "))
		})
	}
}

// TestPagesSayWhatTheTableHasNot holds what the page of the roles says is not
// built to the table of routes: a member leaves a base on their own hand —
// every row of the members is an owner's line; the server's configuration in
// the console — no row names it.
func TestPagesSayWhatTheTableHasNot(t *testing.T) {
	page := pageText(t, rolesPage)
	rows := apiRoutes(t)

	for _, fragment := range []string{
		"**not built**: a member's own hand",
		"**Not built:** a member leaves a base on their own hand",
	} {
		require.Contains(t, page, fragment, "%s: the sentence of a member's leaving", rolesPage)
	}
	members := 0
	for _, row := range rows {
		if !strings.Contains(row.pattern, "/members") {
			continue
		}
		members++
		require.True(t, row.owner, "%s %s: a row of the members that is not an owner's line — the page says a member's own hand is not built", row.method, row.pattern)
	}
	require.NotZero(t, members, "%s: no row of the members", apiRoutesFile)

	require.Contains(t, page, "through the files on the server; **not built** in the console", "%s: the sentence of the configuration", rolesPage)
	for _, row := range rows {
		require.False(t, strings.Contains(row.pattern, "config"), "%s %s: a row of the configuration — the page says it is not built", row.method, row.pattern)
	}
}

// backtickedFile is a span of backticks that names a file of the tree: a
// name of Go or SQL with its directories or without them, or a directory
// under internal. A route, a setting, an identifier and a command do not
// match.
var backtickedFile = regexp.MustCompile("`" + `([A-Za-z0-9_.\-]+(?:/[A-Za-z0-9_.\-]+)*\.(?:go|sql)|internal/[A-Za-z0-9_./\-]+)` + "`")

// treeHas says whether the tree holds a file: a name with a slash stands
// from the root; a bare name is looked for by its base, the tree walked once.
func treeHas(t *testing.T, name string, bases map[string]bool) bool {
	t.Helper()
	if strings.Contains(name, "/") {
		_, err := os.Stat(name)
		return err == nil
	}
	return bases[name]
}

// treeFileBases are the base names of the tree's files — `.git` and the
// console's installed modules aside.
func treeFileBases(t *testing.T) map[string]bool {
	t.Helper()
	bases := map[string]bool{}
	require.NoError(t, filepath.WalkDir(".", func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		bases[d.Name()] = true
		return nil
	}))
	return bases
}

// section is the text of a page from its heading to the next heading of any
// level, or the page's end.
func section(t *testing.T, page, heading string) string {
	t.Helper()
	_, rest, found := strings.Cut(pageText(t, page), heading)
	require.True(t, found, "%s: the heading %q", page, heading)
	if next := strings.Index(rest, "\n#"); next >= 0 {
		rest = rest[:next]
	}
	return rest
}

// TestPagesNameTheFilesThatStand holds every file the page of the files says
// is built to the tree: the state block of its preamble, and the steps of §8
// — which the security page says names each piece and its files.
func TestPagesNameTheFilesThatStand(t *testing.T) {
	bases := treeFileBases(t)
	blocks := []struct{ name, text string }{
		{"the state block", section(t, filesPage, "**§8's first half is built.**")},
		{"the steps", section(t, filesPage, "### 8. The steps")},
	}
	for _, b := range blocks {
		named := backtickedFile.FindAllStringSubmatch(b.text, -1)
		require.NotZero(t, len(named), "%s: %s names no file", filesPage, b.name)
		for _, m := range named {
			t.Run(b.name+" "+m[1], func(t *testing.T) {
				require.True(t, treeHas(t, m[1], bases), "%s names the file %s: the tree does not hold it", filesPage, m[1])
			})
		}
	}

	security := strings.Join(strings.Fields(pageText(t, "SECURITY.md")), " ")
	require.Contains(t, security, "Both are built — the asset and its file stores, the sources and their connections; §8 of the page names each piece and its files",
		"SECURITY.md: the sentence of what is built, held by the files of the steps above")
}

var (
	// envRead is a setting a file of the harness reads.
	envRead = regexp.MustCompile(`os\.(?:Getenv|LookupEnv)\("([A-Z_]+)"\)`)
	// preloaded is the list of the libraries a server the harness starts carries.
	preloaded = regexp.MustCompile("shared_preload_libraries=([a-z_,]+)")
)

// TestPagesCountWhatTheHarnessHolds holds the counts the contributing page
// gives of the test harness to the harness's own: the settings it reads to
// find a server, and the libraries a server it starts carries.
func TestPagesCountWhatTheHarnessHolds(t *testing.T) {
	sources, err := filepath.Glob("internal/testdb/*.go")
	require.NoError(t, err)
	names, libraries := map[string]bool{}, 0
	for _, path := range sources {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		raw := pageText(t, path)
		for _, m := range envRead.FindAllStringSubmatch(raw, -1) {
			names[m[1]] = true
		}
		if m := preloaded.FindStringSubmatch(raw); m != nil {
			libraries = len(strings.Split(m[1], ","))
		}
	}
	require.NotZero(t, len(names), "internal/testdb reads no setting of a server")
	require.NotZero(t, libraries, "internal/testdb names no library a server carries")

	page := pageText(t, "CONTRIBUTING.md")
	for name := range names {
		require.Contains(t, page, "`"+name+"`", "CONTRIBUTING.md does not name the setting %s the harness reads", name)
	}
	cases := []struct {
		before, after string
		want          int
	}{
		{"empty database of its own. ", " ways to name the server", len(names)},
		{"A server the harness starts carries the ", " libraries, auto_explain", libraries},
	}
	for _, c := range cases {
		holdCount(t, "CONTRIBUTING.md", c.before, c.after, c.want)
	}
}

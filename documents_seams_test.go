package capsa

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/sdk"
)

// The tree holds what a page counts: the rows the Tasks plugin gives the
// routes' table, the files of the service's task family, the modules of the
// console, the offers of the Host, the routes of the loopback. A page's
// number is read between two fragments of its sentence and set against the
// tree's count — a row added and the page's number not moved fails here.
// Files alone: no server, no configuration.
const (
	tasksRoutesFile = "internal/ext/tasks/routes.go"
	serviceDir      = "internal/service"
	consoleSrcDir   = "internal/adminui/ui/src"
)

// pageCountDigits is a count a page writes with its digits.
var pageCountDigits = regexp.MustCompile(`^\d+$`)

// pageCountSaid reads the count a page writes between two fragments of one
// sentence — a number in words or with its digits.
func pageCountSaid(t *testing.T, page, before, after string) string {
	t.Helper()
	raw, err := os.ReadFile(page)
	require.NoError(t, err)
	said := regexp.MustCompile(regexp.QuoteMeta(before) + `(\d+|[A-Za-z]+)` + regexp.QuoteMeta(after))
	m := said.FindStringSubmatch(string(raw))
	require.NotNil(t, m, "%s: no count between %q and %q", page, before, after)
	return m[1]
}

// holdCount fails when the count a page writes between two fragments of one
// sentence is not n's.
func holdCount(t *testing.T, page, before, after string, n int) {
	t.Helper()
	said := pageCountSaid(t, page, before, after)
	if pageCountDigits.MatchString(said) {
		require.Equal(t, strconv.Itoa(n), said, "%s: the count between %q and %q, as the tree holds it", page, before, after)
		return
	}
	require.True(t, strings.EqualFold(said, smallNumber(n)),
		"%s: the page says %q between %q and %q; the tree holds %d", page, said, before, after, n)
}

// tasksRoutes counts the rows the Tasks plugin gives the routes' table, as
// its file writes them: a call of OnBoth is a row of both doors, a call of
// OnConsole a row of the console's alone.
func tasksRoutes(t *testing.T) (both, console int) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), tasksRoutesFile, nil, 0)
	require.NoError(t, err)
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "OnBoth":
			both++
		case "OnConsole":
			console++
		}
		return true
	})
	require.NotZero(t, both+console, "%s: no row of the routes' table", tasksRoutesFile)
	return both, console
}

// serviceTaskStemsUnder are the stems of the task family's files a directory
// holds — `task_*.go`, its tests aside — in name order. The tests read the
// tree by this glob: a new file of the family is found by it, entered
// nowhere.
func serviceTaskStemsUnder(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "task_*.go"))
	require.NoError(t, err)
	files := make([]string, 0, len(matches))
	for _, m := range matches {
		if !strings.HasSuffix(m, "_test.go") {
			files = append(files, strings.TrimSuffix(filepath.Base(m), ".go"))
		}
	}
	sort.Strings(files)
	return files
}

// serviceTaskFiles are the stems of the service's task family — `task_*.go`,
// its tests aside — in name order.
func serviceTaskFiles(t *testing.T) []string {
	t.Helper()
	return serviceTaskStemsUnder(t, serviceDir)
}

// varStrings reads a package-level `var <name> = []string{...}` a Go file of
// the tree holds: the one place a list is entered, read by every test that
// counts it.
func varStrings(t *testing.T, file, name string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	require.NoError(t, err)
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || value.Values == nil {
				continue
			}
			for _, id := range value.Names {
				if id.Name != name {
					continue
				}
				composite, ok := value.Values[0].(*ast.CompositeLit)
				require.True(t, ok, "%s: %s holds a list of strings", file, name)
				items := make([]string, 0, len(composite.Elts))
				for _, elt := range composite.Elts {
					lit, ok := elt.(*ast.BasicLit)
					require.True(t, ok, "%s: %s holds a list of strings", file, name)
					items = append(items, strings.Trim(lit.Value, `"`))
				}
				require.NotEmpty(t, items, "%s: %s holds no item", file, name)
				return items
			}
		}
	}
	require.FailNow(t, "%s holds no var %s", file, name)
	return nil
}

// storeReadFiles are the store's read files whose statements take the two
// lists of the types' rules — the list
// internal/store/postgres/type_rules_sql_unit_test.go holds, read from the
// tree so that test and this one count the same files, entered once.
func storeReadFiles(t *testing.T) []string {
	t.Helper()
	return varStrings(t, filepath.Join("internal", "store", "postgres", "type_rules_sql_unit_test.go"), "readsFiles")
}

// consoleDataModules counts the console's `*-data.js` modules under its sources.
func consoleDataModules(t *testing.T) (n int) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(consoleSrcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, "-data.js") {
			n++
		}
		return nil
	}))
	return n
}

// sortedCopy is a copy of a list in name order: a page's list is read as a
// set, its order the page's own.
func sortedCopy(names []string) []string {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	return sorted
}

// hostOffers are the names of the Host's methods — the offers a plugin is
// handed — in name order.
func hostOffers() []string {
	typ := reflect.TypeFor[sdk.Host]()
	offers := make([]string, 0, typ.NumMethod())
	for method := range typ.Methods() {
		offers = append(offers, method.Name)
	}
	sort.Strings(offers)
	return offers
}

// TestPagesCountWhatTheTreeHolds holds every count a page gives of what the
// tree holds to the tree's own.
func TestPagesCountWhatTheTreeHolds(t *testing.T) {
	both, console := tasksRoutes(t)
	taskFiles := serviceTaskFiles(t)

	cases := []struct {
		page          string
		before, after string
		want          int
	}{
		{"docs/plugins-contract.md", "`:458`); ", " routes under", both + console},
		{"docs/plugins-contract.md", "The tasks' ", " rows are the", both + console},
		{"docs/plugins-contract.md", ". ", " rows are the plugin's", both + console},
		{"AGENTS.md", "the tasks' ", " are (`internal/ext/tasks/", both + console},
		{"AGENTS.md", "its ", " rows behind `api.Routes`", both + console},
		{"AGENTS.md", "`api.Routes` — ", " `OnBoth`", both},
		{"AGENTS.md", "`OnBoth`, ", " `OnConsole`", console},
		{"docs/plugins-contract.md", "`internal/service`: ", " `task_*.go` (`", len(taskFiles)},
		{"docs/plugins-contract.md", "beside `tasks.go` — ", " files (`git ls-tree`)", len(taskFiles) + 1},
		// §1.4's count is the store's: the files the store's read test names
		// (type_rules_sql_unit_test.go) — the statements that take the two
		// lists of the types' rules — read from that test's own list, not
		// the service's task files plus one, which only stood equal to it.
		{"docs/plugins-contract.md", "holds the ", " files to it", len(storeReadFiles(t))},
		{"docs/plugins-contract.md", "module (", " to-day)", consoleDataModules(t)},
		{"AGENTS.md", "`Host` (the ", " offers — ", len(hostOffers())},
		{"AGENTS.md", "`LoopbackRoutes` (the ", " loopback-only routes", len(bearer.LoopbackRoutes())},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s %s‹n›%s", c.page, c.before, c.after), func(t *testing.T) {
			holdCount(t, c.page, c.before, c.after, c.want)
		})
	}
}

// TestPagesNameTheHostsOffers holds the offers AGENTS.md names under its count
// to the Host's methods: as many, and the same names.
func TestPagesNameTheHostsOffers(t *testing.T) {
	raw, err := os.ReadFile("AGENTS.md")
	require.NoError(t, err)
	_, rest, found := strings.Cut(string(raw), "`Host` (the ")
	require.True(t, found, "AGENTS.md: the Host's parenthesis")
	_, listed, found := strings.Cut(rest, " offers — `")
	require.True(t, found, "AGENTS.md: the offers' list")
	listed, _, found = strings.Cut(listed, "` — each with its invariant")
	require.True(t, found, "AGENTS.md: the end of the offers' list")
	require.Equal(t, hostOffers(), sortedCopy(strings.Split(listed, "`, `")), "AGENTS.md: the offers, beside the Host's methods")
}

// TestPagesNameTheServicesTaskFiles holds the files the contract's page lists
// under its count to the service's: the same stems, in name order.
func TestPagesNameTheServicesTaskFiles(t *testing.T) {
	raw, err := os.ReadFile("docs/plugins-contract.md")
	require.NoError(t, err)
	_, listed, found := strings.Cut(string(raw), " `task_*.go` (`")
	require.True(t, found, "docs/plugins-contract.md: the task files' list")
	listed, _, found = strings.Cut(listed, "`) beside `tasks.go`")
	require.True(t, found, "docs/plugins-contract.md: the end of the task files' list")
	require.Equal(t, serviceTaskFiles(t), strings.Split(listed, "`, `"), "docs/plugins-contract.md: the task files")
}

// TestTheTaskGlobFindsANewFile holds the glob itself over a directory of its
// own: a new task file of the family is found by it, its test and a stranger
// are not.
func TestTheTaskGlobFindsANewFile(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"task_new.go", "task_new_test.go", "other.go", "task.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("package x\n"), 0o600))
	}
	require.Equal(t, []string{"task_new"}, serviceTaskStemsUnder(t, dir))
}

// TestVarStringsReadsTheList holds the var reader to a file of its own: the
// list a package-level var holds is read whole, and a file without it is
// refused.
func TestVarStringsReadsTheList(t *testing.T) {
	file := filepath.Join(t.TempDir(), "list_test.go")
	require.NoError(t, os.WriteFile(file, []byte("package x\n\nvar names = []string{\"a.go\", \"b.go\"}\n"), 0o600))
	require.Equal(t, []string{"a.go", "b.go"}, varStrings(t, file, "names"))
}

// seamNamed is an identifier the contract's page names in the file that
// holds it: the fragment as the page writes it, the file, and the name. The
// seams' table is read by its identifiers — a seam renamed in the tree and
// not in the page fails here.
var seamNamed = []struct{ fragment, file, name string }{
	{"the table is `toolLines` in `internal/mcp/tools_table.go`", "internal/mcp/tools_table.go", "toolLines"},
	{"the list is `allPasses` in `worker.go`", "worker.go", "allPasses"},
	{"`store.TypeRules` in `internal/store/type_rules.go`", "internal/store/type_rules.go", "TypeRules"},
	{"routes_seam.go:12` (`Route`)", "internal/api/routes_seam.go", "Route"},
	{"(`Route`), `:20` (`Routes`)", "internal/api/routes_seam.go", "Routes"},
	{"`:20` (`Routes`), `:27-35` (`OnBoth`", "internal/api/routes_seam.go", "OnBoth"},
	{"`:27-35` (`OnBoth`, `OnConsole`)", "internal/api/routes_seam.go", "OnConsole"},
	{"(`OnBoth`, `OnConsole`), `:43-51` (`Doc`)", "internal/api/routes_seam.go", "Doc"},
	{"passes.go:22-41` (`Pass`)", "internal/worker/passes.go", "Pass"},
	{"(`Pass`), `:45-54` (`Place`)", "internal/worker/passes.go", "Place"},
	{"`:45-54` (`Place`), `:69-77` (`NewJanitor`", "internal/worker/passes.go", "NewJanitor"},
	{"(`NewJanitor`, `NewStartPass`)", "internal/worker/passes.go", "NewStartPass"},
	{"(`NewJanitor`, `NewStartPass`), `:85-99` (`Door`)", "internal/worker/passes.go", "Door"},
	{"(`Door`), `:105-107` (`Passes`)", "internal/worker/passes.go", "Passes"},
}

// declaration is a line of a Go file that declares a name: a func, a var, a
// const, a type — a method or an interface's method among them.
// declarationOf is the expression of a Go file's line that declares name: a
// func, a var, a const, a type — a method or an interface's method among them.
func declarationOf(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^(?:func|var|const|type)\b[^\n]*\b` + name + `\b`)
}

// TestPagesNameTheSeamsInTheirFiles holds every identifier the contract's
// page names to the file it names it in: the page carries the fragment, and
// the file declares the name.
func TestPagesNameTheSeamsInTheirFiles(t *testing.T) {
	raw, err := os.ReadFile("docs/plugins-contract.md")
	require.NoError(t, err)
	for _, s := range seamNamed {
		t.Run(s.file+" "+s.name, func(t *testing.T) {
			require.True(t, strings.Contains(string(raw), s.fragment),
				"docs/plugins-contract.md names %s of %s as %q", s.name, s.file, s.fragment)
			source, err := os.ReadFile(s.file)
			require.NoError(t, err)
			require.True(t, declarationOf(s.name).Match(source),
				"%s declares %s", s.file, s.name)
		})
	}
}

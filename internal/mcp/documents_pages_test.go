package mcp

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pagesNamingTools are the pages that say what the product has: a tool they
// name is a tool of the catalog, every group on. A page that names one the
// catalog has not sends an agent to call what is not there.
var pagesNamingTools = []string{
	"README.md",
	"AGENTS.md",
	"CONTRIBUTING.md",
	"SECURITY.md",
	"docs/files.md",
	"docs/roles.md",
	"docs/plugins-contract.md",
	"docs/plugins.md",
	"docs/mcp.md",
	"docs/tasks.md",
}

// pageNamesNotTools is a name shaped like a tool that the tree holds as
// something else, with the file that holds it — a table, a column. A name
// goes here only with its place, which the test reads. The service's task
// files are not entered: the test derives them from the tree by the same
// glob the root's document test runs, so a new file of the task family is
// entered nowhere.
var pageNamesNotTools = map[string]string{
	"task_notes":  "internal/store/postgres/migrations/0001_store_tables.sql",
	"okf_version": "internal/store/postgres/migrations/0001_store_tables.sql",
}

// serviceTaskStems are the stems of the service's task family — `task_*.go`
// under internal/service, its tests aside — the same files the root's
// documents test reads by the same glob.
func serviceTaskStems(t *testing.T) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join("..", "service", "task_*.go"))
	require.NoError(t, err)
	stems := make([]string, 0, len(matches))
	for _, m := range matches {
		if !strings.HasSuffix(m, "_test.go") {
			stems = append(stems, strings.TrimSuffix(filepath.Base(m), ".go"))
		}
	}
	sort.Strings(stems)
	return stems
}

// pageNamesRefused is a tool a page names as refused — never built. The
// catalog has it not, and the test holds that too.
var pageNamesRefused = []string{"memory_file_put"}

// pageTool is a name shaped like a tool with what stands beside it. A file of
// the tree is not a tool: `task_notes.go`, `service/task_caller.go` and
// `memory_store.go` keep their dots and their slashes beside the name.
var pageTool = regexp.MustCompile(`([A-Za-z0-9_./-]*)((?:memory|task|okf)_[a-z_]+)([A-Za-z0-9_.]*)`)

// pageTools is every name shaped like a tool in a page, a file's name aside.
func pageTools(text string) (found []string) {
	for _, m := range pageTool.FindAllStringSubmatch(text, -1) {
		if m[1] == "" && m[3] == "" {
			found = append(found, m[2])
		}
	}
	return found
}

// TestPagesNameTheCatalogsTools holds the pages that say what the product has
// to the catalog: a tool a page names is in it.
func TestPagesNameTheCatalogsTools(t *testing.T) {
	tools, _ := listedTools(t, allScopes, []string{GroupMemory, GroupTasks, GroupLint, GroupLiteral})
	require.NotEmpty(t, tools.Tools)
	known := map[string]bool{}
	for _, tool := range tools.Tools {
		known[tool.Name] = true
	}
	for name, place := range pageNamesNotTools {
		if strings.HasSuffix(place, ".go") {
			_, err := os.Stat(filepath.Join("..", "..", place))
			require.NoError(t, err, "%s: the file a page names by its stem", place)
			require.Equal(t, name+".go", filepath.Base(place), "a file is named here by its stem")
		} else {
			require.True(t, strings.Contains(document(t, place), name), "%s does not hold %s: the name is no longer what the map says", place, name)
		}
		require.False(t, known[name], "%s is a tool of the catalog: it leaves pageNamesNotTools", name)
	}
	notTools := make(map[string]string, len(pageNamesNotTools))
	maps.Copy(notTools, pageNamesNotTools)
	// A stem of the service's task family is exempt as a file unless the
	// catalog holds a tool of the same name: a page naming that bare means
	// the tool, which is why the hand list never entered task_create,
	// task_claim or task_list.
	for _, stem := range serviceTaskStems(t) {
		if notTools[stem] == "" && !known[stem] {
			notTools[stem] = "internal/service/" + stem + ".go"
		}
	}

	refused := map[string]bool{}
	for _, name := range pageNamesRefused {
		refused[name] = true
	}
	named := map[string]bool{}
	var unknown []string
	for _, path := range pagesNamingTools {
		for i, line := range strings.Split(document(t, path), "\n") {
			for _, name := range pageTools(line) {
				named[name] = true
				if !known[name] && notTools[name] == "" && !refused[name] {
					unknown = append(unknown, fmt.Sprintf("%s:%d %s", path, i+1, name))
				}
			}
		}
	}
	require.NotEmpty(t, named, "no page names a tool: the pattern no longer finds them")
	require.Empty(t, unknown, "a page names what is not a tool of the catalog:\n%s", strings.Join(unknown, "\n"))
	for _, name := range pageNamesRefused {
		require.True(t, named[name], "no page names %s: it leaves pageNamesRefused", name)
		require.False(t, known[name], "%s is a tool of the catalog: a page says it is refused", name)
	}

	// The rule itself: a file's name is not a tool's, and a name beside a
	// backtick, a bracket or a space is.
	for _, c := range []struct{ text, want string }{
		{"through memory_store", "memory_store"},
		{"`memory_file(path)` and okf_lint:", "memory_file okf_lint"},
		{"`internal/service/task_caller.go`, `task_notes.go`", ""},
		{"`memory_store.go` and `memory_list)`", "memory_list"},
	} {
		require.Equal(t, c.want, strings.Join(pageTools(c.text), " "), c.text)
	}
}

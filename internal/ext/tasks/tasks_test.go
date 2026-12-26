package tasks

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/api"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
	"github.com/svetlovtech/capsa/sdk/sdctest"
)

// The plugin goes through the contract's suite against its fake Host — what a plugin's own test runs
// (docs/plugins-contract.md §3).
func TestTheTasksPluginConforms(t *testing.T) {
	sdctest.Conform(t, New())
}

// The plugin's routes are seventeen rows for the door it is handed — a zero door's, whose handlers are
// method values and never a call — as the admin API lists them.
func TestTheTasksRoutesAreSeventeenRowsForTheDoor(t *testing.T) {
	assert.Len(t, New().Routes(&api.Handler{}), 17)
}

// The plugin's one rule is the Task's, and it is the core's rule spelled again: the table of the types'
// rules keeps the core's first, and the two are equal field by field.
func TestTheTasksRuleIsTheCoresRule(t *testing.T) {
	want := sdk.TypeRule{
		Type:     okf.TaskType,
		Statuses: []string{okf.TaskOpen, okf.TaskInProgress, okf.TaskDone, okf.TaskFailed, okf.TaskCancelled},
		Current:  false,
		Leased:   true,
	}
	rules := New().Rules()
	require.Len(t, rules, 1)
	assert.Equal(t, want, rules[0])

	core := store.TypeRules()
	require.Len(t, core, 1, "the table holds the core's rule alone: a type named twice keeps its first")
	assert.Equal(t, core[0], rules[0], "the plugin's rule is the core's, spelled again")
}

// The answer is a fresh slice at every call: a caller that changes one answer reaches neither the
// plugin's next answer nor the core's rule.
func TestTheTasksRuleIsAFreshSliceAtEveryCall(t *testing.T) {
	first, second := New().Rules(), New().Rules()
	require.Len(t, first, 1)
	require.Len(t, second, 1)
	assert.Equal(t, first, second)
	first[0].Statuses[0] = "changed"
	first[0].Type = "changed"
	assert.Equal(t, okf.TaskOpen, second[0].Statuses[0])
	assert.Equal(t, okf.TaskType, second[0].Type)
	assert.Equal(t, okf.TaskType, New().Rules()[0].Type)
}

// The package imports alone what its contract allows a plugin: the sdk, okf, the doors that mount its
// tools, its routes and its passes, the store's types, the SDK a handler's signature is written in and — while
// the domain stands there — the service; never a sibling plugin — read from the files
// imports as they stand in the tree: the day the sdk becomes a module of its own, a plugin built on
// it takes nothing of the core's along.
func TestTheTasksPluginImportsAloneWhatItsContractAllows(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	allowed := []string{"github.com/svetlovtech/capsa/sdk", "github.com/svetlovtech/capsa/okf", "github.com/svetlovtech/capsa/internal/mcp",
		"github.com/svetlovtech/capsa/internal/api", "github.com/svetlovtech/capsa/internal/worker", "github.com/svetlovtech/capsa/internal/service",
		"github.com/svetlovtech/capsa/internal/store",
		"github.com/modelcontextprotocol/go-sdk/mcp"} // the SDK: a handler's signature and its tool are the SDK's
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		require.NoError(t, err, f)
		for _, imp := range parsed.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			std := !strings.Contains(strings.SplitN(path, "/", 2)[0], ".")
			assert.True(t, std || slices.Contains(allowed, path), "%s imports %s", f, path)
		}
	}
}

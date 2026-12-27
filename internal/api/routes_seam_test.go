package api

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
)

// tasksPairs is the tasks' rows as the admin API lists them: the seventeen method-pattern pairs of the
// tasks plugin, the table's order.
var tasksPairs = []string{
	"GET /bundles/{slug}/tasks",
	"GET /bundles/{slug}/tasks/board",
	"POST /bundles/{slug}/tasks/move",
	"GET /bundles/{slug}/tasks/edit",
	"POST /bundles/{slug}/tasks/edit",
	"POST /bundles/{slug}/tasks",
	"POST /bundles/{slug}/tasks/claim",
	"POST /bundles/{slug}/tasks/claim-next",
	"POST /bundles/{slug}/tasks/renew",
	"POST /bundles/{slug}/tasks/complete",
	"POST /bundles/{slug}/tasks/fail",
	"POST /bundles/{slug}/tasks/receipt",
	"POST /bundles/{slug}/tasks/release",
	"POST /bundles/{slug}/tasks/cancel",
	"POST /bundles/{slug}/tasks/reopen",
	"POST /bundles/{slug}/tasks/reorder",
	"GET /bundles/{slug}/tasks/notes",
	"POST /bundles/{slug}/tasks/notes",
}

// tasksPaths is the paths the twelve both-API lines of the tasks mount on /api/v1 — the document's: ten,
// two of them carrying a GET and a POST.
var tasksPaths = []string{
	"/api/v1/bundles/{slug}/tasks",
	"/api/v1/bundles/{slug}/tasks/claim",
	"/api/v1/bundles/{slug}/tasks/claim-next",
	"/api/v1/bundles/{slug}/tasks/renew",
	"/api/v1/bundles/{slug}/tasks/complete",
	"/api/v1/bundles/{slug}/tasks/fail",
	"/api/v1/bundles/{slug}/tasks/receipt",
	"/api/v1/bundles/{slug}/tasks/release",
	"/api/v1/bundles/{slug}/tasks/cancel",
	"/api/v1/bundles/{slug}/tasks/reopen",
	"/api/v1/bundles/{slug}/tasks/notes",
}

// tasksSpan is where the tasks' rows stand in the table: the index of the first and of the last.
func tasksSpan(t *testing.T, rows []route) (first, last int) {
	t.Helper()
	first, last = -1, -1
	for i, rt := range rows {
		if rt.group != plugin.GroupTasks {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	return first, last
}

// The tasks' rows are the plugin's: after the attach the entry answers Routes, and the table holds its
// rows at their place — every line between the review's last and the tokens' first — in the order the
// admin API always listed them, each under the tasks group, the handlers the door's own.
func TestTheTasksRowsAreThePluginsAtTheirPlace(t *testing.T) {
	ext, ok := plugin.Extension(plugin.Tasks.ID)
	require.True(t, ok, "the Tasks plugin is attached (main_test.go)")
	_, ok = ext.(Routes)
	require.True(t, ok, "the entry answers Routes")

	rows := (&Handler{}).routes()
	have := make([]string, 0, len(rows))
	for _, rt := range rows {
		if rt.group == plugin.GroupTasks {
			have = append(have, rt.method+" "+rt.pattern)
		}
	}
	assert.Equal(t, tasksPairs, have, "eighteen rows, in the table's order")

	first, last := tasksSpan(t, rows)
	require.GreaterOrEqual(t, first, 1, "the review's lines stand before")
	require.Less(t, last+1, len(rows), "the tokens' lines stand after")
	assert.Equal(t, len(tasksPairs), last-first+1, "the rows stand together: no other line between them")
	assert.Equal(t, "DELETE /bundles/{slug}/review/seen", rows[first-1].method+" "+rows[first-1].pattern)
	assert.Equal(t, "GET /tokens", rows[last+1].method+" "+rows[last+1].pattern)

	var both, console int
	for _, rt := range rows[first : last+1] {
		assert.NotNil(t, rt.h, "%s %s names the door's handler", rt.method, rt.pattern)
		assert.True(t, rt.admin, "every tasks line is on the admin API")
		assert.False(t, rt.planned)
		switch {
		case rt.v1:
			both++
			require.NotNil(t, rt.doc, "a line of /api/v1 carries its document")
			assert.Equal(t, "tasks", rt.doc.kind)
		case rt.console:
			console++
		default:
			t.Fatalf("%s %s: neither on /api/v1 nor the console's", rt.method, rt.pattern)
		}
	}
	assert.Equal(t, 13, both, "thirteen on both APIs")
	assert.Equal(t, 5, console, "five on the console alone")
	assert.Equal(t, store.ScopeRead, rows[first].scope, "a listing is a read")
}

// The entry detached — a plugin whose code carries none — the table holds no line of the tasks' group,
// the review's unmark followed by the tokens' listing, and the document none of their paths nor
// their tag: the rows are the plugin's, and gone with it. The attach stands again at the cleanup.
func TestTheTasksRowsLeaveTheTableWithTheEntry(t *testing.T) {
	ext, ok := plugin.Extension(plugin.Tasks.ID)
	require.True(t, ok, "the Tasks plugin is attached (main_test.go)")
	require.NoError(t, plugin.Attach(plugin.Tasks.ID, nil))
	t.Cleanup(func() { require.NoError(t, plugin.Attach(plugin.Tasks.ID, ext)) })

	rows := (&Handler{}).routes()
	first, last := tasksSpan(t, rows)
	assert.Equal(t, -1, first, "no line of the tasks' group")
	assert.Equal(t, -1, last)
	have := make([]string, 0, len(rows))
	for _, rt := range rows {
		assert.False(t, strings.HasPrefix(rt.pattern, "/bundles/{slug}/tasks"), "%s %s: a tasks line", rt.method, rt.pattern)
		have = append(have, rt.method+" "+rt.pattern)
	}
	require.Contains(t, have, "DELETE /bundles/{slug}/review/seen", "the review's unmark stands in the table without the plugin")
	for i, line := range have {
		if line == "DELETE /bundles/{slug}/review/seen" {
			assert.Equal(t, "GET /tokens", have[i+1], "the tokens' listing follows the review at once")
		}
	}

	doc, err := openAPIDocument(rows)
	require.NoError(t, err)
	got, err := marshalDocument(doc)
	require.NoError(t, err)
	var view struct {
		Tags []struct {
			Name string `yaml:"name"`
		} `yaml:"tags"`
		Paths map[string]any `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(got, &view))
	for _, tag := range view.Tags {
		assert.NotEqual(t, "tasks", tag.Name, "a tag is the first appearance of its kind: none, without its lines")
	}
	for _, path := range tasksPaths {
		assert.NotContains(t, view.Paths, path)
	}
}

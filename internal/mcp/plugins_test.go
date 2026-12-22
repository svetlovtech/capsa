package mcp

import (
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The registry names the tasks group by the server's own name: the plugin's door closes on the
// group its tools stand under.
func TestTheTasksPluginOwnsTheTasksGroup(t *testing.T) {
	assert.Equal(t, GroupTasks, plugin.Tasks.Group)
}

// Through the setting itself: a configuration that names no plugin leaves the catalog as the console's hand
// does above — no tool of the tasks', an unknown tool, the agreement without their rule, no such group — and
// the console cannot turn them on.
func TestAPluginOffByConfigurationLeavesTheCatalog(t *testing.T) {
	f := newFixture(t)
	f.svc = service.New(f.repo, embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{Plugins: []string{}})
	f.srv = New(f.svc, &Options{Version: testVersion, Wake: f.wake})
	e := f.endpoint(t, f.plain[tokenAdmin])

	for _, name := range mustNames(t, e) {
		assert.False(t, strings.HasPrefix(name, "task_"), name)
	}
	status, unknown := e.rpc("tools/call", `{"name":"`+toolTaskCreate+`","arguments":{}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, -32602, unknown.Error.Code, "an unknown tool, as a group CAPSA_TOOLS leaves out")
	_, got := e.rpc("server/discover", "")
	require.False(t, got.Result.IsError)
	assert.Contains(t, got.Result.Instructions, "by seven rules")
	assert.NotContains(t, got.Result.Instructions, "task_")
	who := e.must(toolMemoryWhoami, `{}`)
	groups, ok := who["tool_groups"].([]any)
	require.True(t, ok)
	for _, group := range groups {
		assert.NotEqual(t, GroupTasks, group)
	}
	_, err := f.svc.SetPlugin(t.Context(), "admin:ada", plugin.Tasks.ID, true)
	assert.ErrorIs(t, err, service.ErrPluginFixed, "the console's hand is refused")
}

// A plugin off is a feature gone from the catalog: none of its tools is listed and a call to one is
// an unknown tool, the agreement (server/discover's answer) loses the rule that names them and
// memory_whoami names no such group. On again, in the same process, the catalog is what it was.
func TestAPluginOffLeavesTheCatalog(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenAdmin])
	before := mustNames(t, e)
	isTask := func(name string) bool { return strings.HasPrefix(name, "task_") }
	assert.Contains(t, before, toolTaskCreate)

	_, err := f.svc.SetPlugin(t.Context(), "admin:ada", plugin.Tasks.ID, false)
	require.NoError(t, err)

	off := mustNames(t, e)
	assert.Equal(t, slices.DeleteFunc(slices.Clone(before), isTask), off, "every tool but the tasks'")
	status, unknown := e.rpc("tools/call", `{"name":"`+toolTaskCreate+`","arguments":{}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, -32602, unknown.Error.Code, "an unknown tool, as a group CAPSA_TOOLS leaves out")
	assert.Contains(t, unknown.Error.Message, "unknown tool")
	// The rule that names task_create stands only where the tool is in the catalog.
	_, withoutTasks := e.rpc("server/discover", "")
	require.False(t, withoutTasks.Result.IsError)
	assert.Contains(t, withoutTasks.Result.Instructions, "by seven rules")
	assert.NotContains(t, withoutTasks.Result.Instructions, "task_")
	who := e.must(toolMemoryWhoami, `{}`)
	groups, ok := who["tool_groups"].([]any)
	require.True(t, ok)
	for _, group := range groups {
		assert.NotEqual(t, GroupTasks, group, "memory_whoami names no group whose plugin is off")
	}

	_, err = f.svc.SetPlugin(t.Context(), "admin:ada", plugin.Tasks.ID, true)
	require.NoError(t, err)
	assert.Equal(t, before, mustNames(t, e), "the tools are back")
	_, five := e.rpc("server/discover", "")
	assert.Equal(t, agreement(true, true), five.Result.Instructions, "the rule that names task_create is back")
}

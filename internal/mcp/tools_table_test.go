package mcp

import (
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
)

// The table is one row a tool: every gated tool is one row, no row names a scope by both its bit
// and its string, a plugin's rows are rows too and none is a built-in's, and memory_whoami stands
// apart — the one tool that is not gated.
func TestTheToolsTableIsOneRowATool(t *testing.T) {
	lines := (&Server{}).toolLines()
	seen := map[string]bool{}
	for _, line := range lines {
		require.False(t, seen[line.tool.Name], "%s is one row", line.tool.Name)
		seen[line.tool.Name] = true
		require.Contains(t, []string{groupMemory, GroupLiteral, groupLint, GroupTasks}, line.group, line.tool.Name)
		require.Contains(t, []scopes{scRead, scWrite}, line.scope, line.tool.Name)
		require.Contains(t, []string{store.ScopeRead, store.ScopeWrite}, line.scope.name(), line.tool.Name)
		require.NotNil(t, line.register, line.tool.Name)
	}
	for _, tool := range pluginTools() {
		require.False(t, seen[tool.Name], "%s is one row, and not a built-in's", tool.Name)
		seen[tool.Name] = true
	}
	for _, tool := range everyTool() {
		if tool == whoamiTool {
			require.False(t, seen[tool.Name], "memory_whoami is not gated: it stands after the table")
			continue
		}
		require.True(t, seen[tool.Name], "%s has a row", tool.Name)
	}
	// Twenty-one gated tools of the built-ins: eighteen of memory, one of literal, two of lint — the tasks'
	// five are the Tasks plugin's rows.
	require.Len(t, lines, 21)
}

// pluginTools are the tools of every registered plugin that gives a group, in the order of the table.
func pluginTools() []*gomcp.Tool {
	var tools []*gomcp.Tool
	for _, entry := range plugin.All {
		ext, ok := entry.Ext.(ToolGroup)
		if !ok {
			continue
		}
		for _, line := range ext.Tools(nil) {
			tools = append(tools, line.tool)
		}
	}
	return tools
}

// The Tasks plugin's rows are the five the built-ins' table ended with, in its order, under the tasks
// group, with the scopes they had and never a core tool's flag.
func TestTheTasksPluginAnswersItsFiveRows(t *testing.T) {
	ext, ok := plugin.Extension(plugin.Tasks.ID)
	require.True(t, ok)
	group, ok := ext.(ToolGroup)
	require.True(t, ok, "the Tasks entry gives a tool group")
	lines := group.Tools(nil)
	require.Len(t, lines, 5)
	for i, want := range []struct {
		name  string
		scope scopes
	}{{toolTaskList, scRead}, {toolTaskClaim, scWrite}, {toolTaskCreate, scWrite}, {toolTaskUpdate, scWrite}, {toolTaskNote, scWrite}} {
		require.Equal(t, want.name, lines[i].tool.Name)
		assert.Equal(t, GroupTasks, lines[i].group, want.name)
		assert.Equal(t, want.scope, lines[i].scope, want.name)
		assert.False(t, lines[i].core, want.name)
		require.NotNil(t, lines[i].register, want.name)
	}
}

// A scope's bit and its string meet in one place: the string derives from the bit, and a set of
// none derives nothing.
func TestAScopesNameIsItsBits(t *testing.T) {
	require.Equal(t, store.ScopeRead, scRead.name())
	require.Equal(t, store.ScopeWrite, scWrite.name())
	require.Equal(t, scopes(0), scopesOf(nil))
	require.Equal(t, scRead, scopesOf(&store.Token{Scopes: []string{store.ScopeRead, store.ScopeAdmin}}))
	require.Equal(t, scRead|scWrite, scopesOf(&store.Token{Scopes: []string{store.ScopeWrite, store.ScopeRead}}))
}

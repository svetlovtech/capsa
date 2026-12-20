package mcp

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The table is one row a tool: every gated tool is one row, no row names a scope by both its bit
// and its string, and memory_whoami stands apart — the one tool that is not gated.
func TestTheToolsTableIsOneRowATool(t *testing.T) {
	lines := (&Server{}).toolLines()
	seen := map[string]bool{}
	for _, line := range lines {
		require.False(t, seen[line.tool.Name], "%s is one row", line.tool.Name)
		seen[line.tool.Name] = true
		require.Contains(t, []string{GroupMemory, GroupLiteral, GroupLint, GroupTasks}, line.group, line.tool.Name)
		require.Contains(t, []scopes{scRead, scWrite}, line.scope, line.tool.Name)
		require.Contains(t, []string{store.ScopeRead, store.ScopeWrite}, line.scope.name(), line.tool.Name)
		require.NotNil(t, line.register, line.tool.Name)
	}
	for _, tool := range everyTool() {
		if tool == whoamiTool {
			require.False(t, seen[tool.Name], "memory_whoami is not gated: it stands after the table")
			continue
		}
		require.True(t, seen[tool.Name], "%s has a row", tool.Name)
	}
	// Twenty-two gated tools: fourteen of memory, one of literal, two of lint, five of tasks.
	require.Len(t, lines, 22)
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

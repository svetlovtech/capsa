package mcp

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/metrics"
)

// seriesOf reads a body of the text format: each series' value by its whole name, labels included. A comment, a
// HELP and a TYPE line are skipped.
func seriesOf(t *testing.T, body string) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	for line := range strings.SplitSeq(strings.TrimSuffix(body, "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(line, " ")
		require.True(t, found, "a value on the line %q", line)
		v, err := strconv.ParseFloat(value, 64)
		require.NoError(t, err, "the value on the line %q", line)
		out[name] = v
	}
	return out
}

// Every call that reaches a tool's handler is counted by the tool's name alone; a call refused before its handler is
// none. The label takes the catalog's names, and nothing of a call stands in a body.
func TestToolCallsAreCountedByTheirName(t *testing.T) {
	f := newFixture(t)
	admin := f.endpoint(t, f.plain[tokenAdmin])
	reader := f.endpoint(t, f.plain[tokenReader])
	const text = "a query nobody scrapes"
	const (
		search = `capsa_mcp_tool_calls_total{tool="memory_search"}`
		put    = `capsa_mcp_tool_calls_total{tool="memory_store"}`
		create = `capsa_mcp_tool_calls_total{tool="task_create"}`
		whoami = `capsa_mcp_tool_calls_total{tool="memory_whoami"}`
	)
	before := seriesOf(t, string(metrics.Default().Body()))
	// The registry is the process's: a server another test made, with the literal group on, has declared its tool
	// there too. So a name in the label is a name of the whole catalog, as a server with every group lists it. And
	// a plugin's tool a test's server declared stays there after the test, as the count of its call does: a series
	// that stood before this test's calls is not this test's to read.
	whole := mustNames(t, f.served(t, New(f.svc, &Options{Version: testVersion, Groups: groupNames}), f.plain[tokenAdmin]))
	assert.Len(t, whole, len(everyTool())+2, "every group on: the whole catalog, memory_grep beside the rest, memory_start after memory_whoami")
	admin.must(toolMemorySearch, `{"query":"`+text+`"}`)
	admin.must(toolMemorySearch, `{"query":"`+text+`"}`)
	// A call refused before its handler is no call of the tool: the reader has no write scope.
	assert.Contains(t, reader.fails(toolTaskCreate, `{"bundle":"ops","path":"tasks/x","title":"t"}`), `no "write" scope`)
	assert.Contains(t, reader.fails(toolMemoryStore, `{"content":"x"}`), `no "write" scope`)
	admin.must(toolMemoryWhoami, `{}`)
	after := seriesOf(t, string(metrics.Default().Body()))

	assert.InDelta(t, 2.0, after[search]-before[search], 0, "two searches")
	assert.InDelta(t, 1.0, after[whoami]-before[whoami], 0, "one call of another tool")
	assert.InDelta(t, 0.0, after[put]-before[put], 0, "a call refused for its scope")
	assert.InDelta(t, 0.0, after[create]-before[create], 0, "a call refused for its scope")
	for name := range after {
		assert.NotContains(t, name, text, "a query never stands in a series")
		if _, another := before[name]; another {
			continue // a series that stood before is another test's: the registry is the process's
		}
		if value, found := strings.CutPrefix(name, `capsa_mcp_tool_calls_total{tool="`); found {
			tool, _, _ := strings.Cut(value, `"`)
			assert.Contains(t, whole, tool, "the label is a name of the catalog")
		}
	}
}

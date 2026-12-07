package mcp

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The errors as an agent reads them (MCP1f): every capsa's own error ends
// with what to do next and says what was looked for — a slug and a path,
// never content. The call in, the text out, one row per shape; the last two
// are texts an agent was seen obeying (MCP1b): they do not move.

func TestErrorsSayWhatToDoNext(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\nA note.\n")
	f.put(t, "beta", "a", "---\ntype: Note\n---\nbeta\n")
	f.put(t, opsBundle, "tasks/third", "---\ntype: Task\ntitle: Third\n---\nThree.\n")
	reader := f.endpoint(t, f.plain[tokenReader])
	writer := f.endpoint(t, f.plain[tokenWriter])
	one, _, err := f.svc.CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)

	const paths = "memory_search or memory_list shows the paths of ops"
	for _, row := range []struct {
		name, tool, args, want string
		by                     *endpoint
	}{
		{"a name for a path", toolMemoryGet, `{"bundle":"ops","path":"Beacon"}`,
			"Error: memory_get: not found: ops/Beacon; " + paths, reader},
		{"a wrong path form", toolMemoryGet, `{"bundle":"ops","path":" Notes/Beacon.md "}`,
			"Error: memory_get: not found: ops/Notes/Beacon; " + paths, reader},
		{"an edit of a missing path", toolMemoryEdit, `{"bundle":"ops","path":"notes/ghost","section":"X","content":"x"}`,
			"Error: memory_edit: not found: ops/notes/ghost; " + paths, writer},
		{"a deprecate of a missing path", toolMemoryDeprecate, `{"bundle":"ops","path":"notes/ghost"}`,
			"Error: memory_deprecate: not found: ops/notes/ghost; " + paths, writer},
		{"a task this token does not hold", toolTaskUpdate, `{"bundle":"ops","path":"tasks/third","action":"complete"}`,
			"Error: task_update: ops/tasks/third is not claimed by this token; task_claim it first", writer},
		{"a task that is not there", toolTaskUpdate, `{"bundle":"ops","path":"tasks/ghost","action":"release"}`,
			"Error: task_update: not found: ops/tasks/ghost; task_list shows the tasks of ops", writer},
		{"an unknown bundle", toolMemorySearch, `{"query":"x","bundle":"ghost"}`,
			"Error: memory_search: capsa: bundle not found: ghost; memory_whoami lists the bundles this token may read", reader},
		{"a bundle the token may not read: as unknown", toolMemoryGet, `{"bundle":"beta","path":"a"}`,
			"Error: memory_get: capsa: bundle not found: beta; memory_whoami lists the bundles this token may read", f.endpoint(t, one)},
		{"stays: a version conflict", toolMemoryStore, `{"bundle":"ops","path":"notes/beacon","content":"---\ntype: Note\n---\nB.\n","expected_version":0}`,
			"Error: memory_store: notes/beacon exists, at version 1; memory_get it, then memory_store it with expected_version 1 — or another path", writer},
		{"stays: a token without the scope", toolMemoryStore, `{"bundle":"ops","path":"notes/x","content":"---\ntype: Note\n---\nX.\n"}`,
			`Error: this token (reader) has no "write" scope`, reader},
	} {
		t.Run(row.name, func(t *testing.T) {
			assert.Equal(t, row.want, row.by.fails(row.tool, row.args))
		})
	}
}

// TestBoundLimitSaysDefaultAndRange: the schema's refusal is the SDK's own —
// the one answer a wrong limit gets, with no tool name and in the SDK's
// words — so the description of every bounded limit says the default and the
// range instead; no second validation path wraps it.
func TestBoundLimitSaysDefaultAndRange(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\n---\nA note.\n")
	e := f.endpoint(t, f.plain[tokenReader])
	_, env := e.rpc("tools/list", "")
	properties := map[string]map[string]any{}
	for _, tool := range env.Result.Tools {
		properties[tool.Name] = tool.InputSchema["properties"].(map[string]any)
	}
	for tool, top := range map[string]string{
		toolMemorySearch: "50", toolMemoryList: "500", toolMemoryChanges: "500", toolTaskList: "200", toolMemoryInbox: "100",
	} {
		limit, ok := properties[tool][keyLimit].(map[string]any)
		require.True(t, ok, "%s takes a limit", tool)
		description, _ := limit[keyDescription].(string)
		assert.EqualValues(t, 1, limit["minimum"], tool)
		assert.Contains(t, description, "1 to "+top, "%s's limit says its range", tool)
		assert.Contains(t, description, "default", "%s's limit says its default", tool)
	}
	// The validation runs before any handler: the SDK's text, no tool name.
	text := e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/beacon","limit":0}`)
	assert.True(t, strings.HasPrefix(text, `validating "arguments"`), "the SDK's wording: %s", text)
	assert.NotContains(t, text, toolMemoryGet)
}

// TestWriteAnswerCarriesLintCounts: a write stores what the linter warns
// about — the answer says so, as an import does — and a clean write answers
// as it did: nothing is added for it to carry.
func TestWriteAnswerCarriesLintCounts(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	const ugly = "---\ntype: Note\ntitle: S\ndescription: S\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\nstatus: nonsense\n---\n# S\n"
	warned := map[string]any{"errors": float64(0), "warnings": float64(1)}

	put := e.must(toolMemoryStore, `{"bundle":"ops","path":"notes/ugly","content":`+js(ugly)+`}`)
	assert.Equal(t, true, put["created"])
	assert.Equal(t, "nonsense", put[keyStatus], "stored: the warning costs the write nothing")
	assert.Equal(t, warned, put["lint"], "and is counted in the answer")

	clean := e.must(toolMemoryStore, `{"bundle":"ops","path":"notes/clean","content":"---\ntype: Note\ntitle: C\n---\nC.\n"}`)
	assert.NotContains(t, clean, "lint", "a clean write answers as it did")

	edited := e.must(toolMemoryEdit, `{"bundle":"ops","path":"notes/clean","section":"New","content":"x","append":true}`)
	assert.NotContains(t, edited, "lint")
	appended := e.must(toolMemoryEdit, `{"bundle":"ops","path":"notes/ugly","section":"More","content":"y","append":true}`)
	assert.Equal(t, warned, appended["lint"], "counted on the file as the edit left it")

	// A key nobody knows is a warning too (§4.1: name your own keys x-…):
	// the write stores the file as written, and the answer says so.
	drifted := e.must(toolMemoryStore, `{"bundle":"ops","path":"notes/drifted","content":`+
		js("---\ntype: Note\ntitle: A drifted note\nkind: fact\nowner: team\n---\n# A drifted note\n")+`}`)
	assert.Equal(t, map[string]any{"errors": float64(0), "warnings": float64(2)}, drifted["lint"], "one warning a key, counted on the file")

}

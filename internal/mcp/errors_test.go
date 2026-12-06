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
	f.put(t, "ops", "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\nA note.\n")
	f.put(t, "beta", "a", "---\ntype: Note\n---\nbeta\n")
	f.put(t, "ops", "tasks/third", "---\ntype: Task\ntitle: Third\n---\nThree.\n")
	reader := f.endpoint(t, f.plain["reader"])
	writer := f.endpoint(t, f.plain["writer"])
	f.endpoint(t, f.plain["skill"]).must("skill_put", `{"bundle":"ops","name":"deploy","description":"d","body":"b"}`)
	one, _, err := f.svc.CreateToken(t.Context(), "test", "ops-only", []string{store.ScopeRead}, []string{"ops"})
	require.NoError(t, err)

	const paths = "memory_search or memory_list shows the paths of ops"
	for _, row := range []struct {
		name, tool, args, want string
		by                     *endpoint
	}{
		{"a name for a path", "memory_get", `{"bundle":"ops","path":"Beacon"}`,
			"Error: memory_get: not found: ops/Beacon; " + paths, reader},
		{"a wrong path form", "memory_get", `{"bundle":"ops","path":" Notes/Beacon.md "}`,
			"Error: memory_get: not found: ops/Notes/Beacon; " + paths, reader},
		{"an unknown skill", "skill_get", `{"bundle":"ops","name":"ghost"}`,
			"Error: skill_get: not found: ops/ghost; skill_list shows the skills of ops", reader},
		{"an edit of a missing path", "memory_edit", `{"bundle":"ops","path":"notes/ghost","section":"X","content":"x"}`,
			"Error: memory_edit: not found: ops/notes/ghost; " + paths, writer},
		{"a deprecate of a missing path", "memory_deprecate", `{"bundle":"ops","path":"notes/ghost"}`,
			"Error: memory_deprecate: not found: ops/notes/ghost; " + paths, writer},
		{"a task this token does not hold", "task_update", `{"bundle":"ops","path":"tasks/third","action":"complete"}`,
			"Error: task_update: ops/tasks/third is not claimed by this token; task_claim it first", writer},
		{"a task that is not there", "task_update", `{"bundle":"ops","path":"tasks/ghost","action":"release"}`,
			"Error: task_update: not found: ops/tasks/ghost; task_list shows the tasks of ops", writer},
		{"an unknown bundle", "memory_search", `{"query":"x","bundle":"ghost"}`,
			"Error: memory_search: capsa: bundle not found: ghost; memory_whoami lists the bundles this token may read", reader},
		{"a bundle the token may not read: as unknown", "memory_get", `{"bundle":"beta","path":"a"}`,
			"Error: memory_get: capsa: bundle not found: beta; memory_whoami lists the bundles this token may read", f.endpoint(t, one)},
		{"stays: a version conflict", "memory_store", `{"bundle":"ops","path":"notes/beacon","content":"---\ntype: Note\n---\nB.\n","expected_version":0}`,
			"Error: memory_store: notes/beacon exists, at version 1; memory_get it, then memory_store it with expected_version 1 — or another path", writer},
		{"stays: a token without the scope", "memory_store", `{"bundle":"ops","path":"notes/x","content":"---\ntype: Note\n---\nX.\n"}`,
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
	f.put(t, "ops", "notes/beacon", "---\ntype: Note\n---\nA note.\n")
	e := f.endpoint(t, f.plain["reader"])
	_, env := e.rpc("tools/list", "")
	properties := map[string]map[string]any{}
	for _, tool := range env.Result.Tools {
		properties[tool.Name] = tool.InputSchema["properties"].(map[string]any)
	}
	for tool, top := range map[string]string{
		"memory_search": "50", "memory_list": "500", "memory_changes": "500", "task_list": "200", "memory_inbox": "100",
	} {
		limit, ok := properties[tool]["limit"].(map[string]any)
		require.True(t, ok, "%s takes a limit", tool)
		description, _ := limit["description"].(string)
		assert.Equal(t, float64(1), limit["minimum"], tool)
		assert.Contains(t, description, "1 to "+top, "%s's limit says its range", tool)
		assert.Contains(t, description, "default", "%s's limit says its default", tool)
	}
	// The validation runs before any handler: the SDK's text, no tool name.
	text := e.fails("memory_get", `{"bundle":"ops","path":"notes/beacon","limit":0}`)
	assert.True(t, strings.HasPrefix(text, `validating "arguments"`), "the SDK's wording: %s", text)
	assert.NotContains(t, text, "memory_get")
}

// TestWriteAnswerCarriesLintCounts: a write stores what the linter warns
// about — the answer says so, as an import does — and a clean write answers
// as it did: nothing is added for it to carry.
func TestWriteAnswerCarriesLintCounts(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])
	const ugly = "---\ntype: Note\ntitle: S\ndescription: S\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\nstatus: nonsense\n---\n# S\n"
	warned := map[string]any{"errors": float64(0), "warnings": float64(1)}

	put := e.must("memory_store", `{"bundle":"ops","path":"notes/ugly","content":`+js(ugly)+`}`)
	assert.Equal(t, true, put["created"])
	assert.Equal(t, "nonsense", put["status"], "stored: the warning costs the write nothing")
	assert.Equal(t, warned, put["lint"], "and is counted in the answer")

	clean := e.must("memory_store", `{"bundle":"ops","path":"notes/clean","content":"---\ntype: Note\ntitle: C\n---\nC.\n"}`)
	assert.NotContains(t, clean, "lint", "a clean write answers as it did")

	edited := e.must("memory_edit", `{"bundle":"ops","path":"notes/clean","section":"New","content":"x","append":true}`)
	assert.NotContains(t, edited, "lint")
	appended := e.must("memory_edit", `{"bundle":"ops","path":"notes/ugly","section":"More","content":"y","append":true}`)
	assert.Equal(t, warned, appended["lint"], "counted on the file as the edit left it")

	skill := f.endpoint(t, f.plain["skill"]).must("skill_put", `{"bundle":"ops","name":"deploy","description":"d","body":"b"}`)
	assert.NotContains(t, skill, "lint")
}

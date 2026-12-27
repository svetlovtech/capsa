package mcp

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The errors as an agent reads them: every capsa's own error ends with what
// to do next and says what was looked for — a slug and a path, never
// content. The call in, the text out, one row per shape; the last two are
// texts an agent was seen obeying: they do not move.

func TestErrorsSayWhatToDoNext(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\nA note.\n")
	f.put(t, "beta", "a", "---\ntype: Note\n---\nbeta\n")
	f.put(t, opsBundle, "tasks/third", "---\ntype: Task\ntitle: Third\n---\nThree.\n")
	f.put(t, opsBundle, "tasks/held", "---\ntype: Task\ntitle: Held\n---\nHeld.\n")
	reader := f.endpoint(t, f.plain[tokenReader])
	writer := f.endpoint(t, f.plain[tokenWriter])
	admin := f.endpoint(t, f.plain[tokenAdmin])
	admin.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/held"}`)
	one, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)

	const paths = "memory_search or memory_list shows the paths of ops"
	for _, row := range []struct {
		name, tool, args, want string
		by                     *endpoint
	}{
		{"a name for a path", toolMemoryGet, `{"bundle":"ops","path":"Beacon"}`,
			"Error: memory_get: not found: ops/Beacon; nearest: notes/beacon (0.54) — " + paths, reader},
		{"a wrong path form", toolMemoryGet, `{"bundle":"ops","path":" Notes/Beacon.md "}`,
			"Error: memory_get: not found: ops/Notes/Beacon; nearest: notes/beacon (1.00) — " + paths, reader},
		{"an edit of a missing path", toolMemoryEdit, `{"bundle":"ops","path":"notes/ghost","section":"X","content":"x"}`,
			"Error: memory_edit: not found: ops/notes/ghost; " + paths, writer},
		{"a deprecate of a missing path", toolMemoryDeprecate, `{"bundle":"ops","path":"notes/ghost"}`,
			"Error: memory_deprecate: not found: ops/notes/ghost; " + paths, writer},
		{"a restore of a path not in the trash", toolMemoryRestore, `{"bundle":"ops","path":"notes/ghost"}`,
			"Error: memory_restore: not found: ops/notes/ghost; the trash holds what a delete took; memory_search or memory_list shows the paths of ops", writer},
		{"stays: a live path is the conflict", toolMemoryRestore, `{"bundle":"ops","path":"notes/beacon"}`,
			"Error: memory_restore: notes/beacon is live, at version 1: nothing to bring back — memory_get reads it", writer},
		{"a task this token does not hold", toolTaskUpdate, `{"bundle":"ops","path":"tasks/third","action":"complete"}`,
			"Error: task_update: ops/tasks/third has no claim of this token (never claimed, released, or run out); task_claim ops/tasks/third, then repeat the call with the same token", writer},
		{"a task another token's lease holds", toolTaskUpdate, `{"bundle":"ops","path":"tasks/held","action":"complete"}`,
			"Error: task_update: tasks/held is held by another token (admin) — its holder renews or releases it; task_claim takes the task once the lease runs out", writer},
		{"a task that is not there", toolTaskUpdate, `{"bundle":"ops","path":"tasks/ghost","action":"release"}`,
			"Error: task_update: not found: ops/tasks/ghost; task_list shows the tasks of ops", writer},
		{"an unknown bundle", toolMemorySearch, `{"query":"x","bundle":"ghost"}`,
			"Error: memory_search: capsa: bundle not found: ghost; memory_whoami lists the bundles this token may read", reader},
		{"a bundle the token may not read: as unknown", toolMemoryGet, `{"bundle":"beta","path":"a"}`,
			"Error: memory_get: capsa: bundle not found: beta; memory_whoami lists the bundles this token may read", f.endpoint(t, one)},
		{"stays: a version conflict", toolMemoryStore, `{"bundle":"ops","path":"notes/beacon","content":"---\ntype: Note\n---\nB.\n","expected_version":0}`,
			"Error: memory_store: notes/beacon exists, at version 1; memory_get it, then memory_store it with expected_version 1 — or another path", writer},
		{"stays: a token without the scope", toolMemoryStore, `{"bundle":"ops","path":"notes/x","content":"---\ntype: Note\n---\nX.\n"}`,
			`Error: this token (reader) has no "write" scope; memory_whoami shows its rights, the operator grants the scope`, reader},
	} {
		t.Run(row.name, func(t *testing.T) {
			assert.Equal(t, row.want, row.by.fails(row.tool, row.args))
		})
	}
}

// TestForeignBundleIsUnknownOnWrites: a write of a token restricted to one bundle names a foreign
// bundle as an unknown one. Every write tool is asked twice, with a bundle the token may not touch
// and with a slug that does not exist, and the two answers are alike, byte for byte. Its own bundle
// reaches every tool, and a token without the write scope gets the scope's refusal.
func TestForeignBundleIsUnknownOnWrites(t *testing.T) {
	f := newFixture(t)
	for _, slug := range []string{opsBundle, "beta"} {
		f.put(t, slug, "notes/a", "---\ntype: Note\n---\n## One\n\ntext\n")
		f.put(t, slug, "tasks/t", "---\ntype: Task\ntitle: T\n---\nBody.\n")
	}
	const bearer = `"B"` // the bundle of a call: beta is foreign to the token, ops is its own
	calls := []struct{ name, tool, args string }{
		{"a put", toolMemoryStore, `{"bundle":` + bearer + `,"path":"notes/x","content":"---\ntype: Note\n---\nX.\n"}`},
		{"an edit", toolMemoryEdit, `{"bundle":` + bearer + `,"path":"notes/a","section":"One","content":"x","append":true}`},
		{"a deprecate", toolMemoryDeprecate, `{"bundle":` + bearer + `,"path":"notes/a"}`},
		{"a restore", toolMemoryRestore, `{"bundle":` + bearer + `,"path":"notes/a"}`},
		{"a lint fix", toolOKFLint, `{"bundle":` + bearer + `,"fix":"apply"}`},
		{"a task's creation", toolTaskCreate, `{"bundle":` + bearer + `,"path":"tasks/new","title":"New"}`},
		{"a claim", toolTaskClaim, `{"bundle":` + bearer + `,"path":"tasks/t"}`},
		{"the next task of a bundle", toolTaskClaim, `{"bundle":` + bearer + `,"next":true}`},
		{"a completion", toolTaskUpdate, `{"bundle":` + bearer + `,"path":"tasks/t","action":"complete"}`},
		{"a failure", toolTaskUpdate, `{"bundle":` + bearer + `,"path":"tasks/t","action":"fail","reason":"x"}`},
		{"a cancel", toolTaskUpdate, `{"bundle":` + bearer + `,"path":"tasks/t","action":"cancel"}`},
		{"a release", toolTaskUpdate, `{"bundle":` + bearer + `,"path":"tasks/t","action":"release"}`},
		{"a release with a handoff", toolTaskUpdate, `{"bundle":` + bearer + `,"path":"tasks/t","action":"release","handoff":"where it stopped"}`},
		{"a reopen", toolTaskUpdate, `{"bundle":` + bearer + `,"path":"tasks/t","action":"reopen"}`},
		{"a note", toolTaskNote, `{"bundle":` + bearer + `,"path":"tasks/t","text":"x"}`},
	}
	asks := func(c struct{ name, tool, args string }, slug string) string {
		return strings.ReplaceAll(c.args, bearer, `"`+slug+`"`)
	}
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-writer", []string{store.ScopeRead, store.ScopeWrite}, []string{opsBundle})
	require.NoError(t, err)
	e := f.endpoint(t, restricted)
	reader := f.endpoint(t, f.plain[tokenReader])
	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			foreign := e.fails(c.tool, asks(c, "beta"))
			unknown := e.fails(c.tool, asks(c, "ghost"))
			assert.Equal(t, strings.ReplaceAll(unknown, "ghost", "beta"), foreign, "a foreign bundle answers as an unknown one")
			assert.Contains(t, foreign, "Error: "+c.tool+": capsa: bundle not found: beta; memory_whoami lists the bundles this token may read")
			assert.NotContains(t, foreign, "may not access")
			_, own := e.call(c.tool, asks(c, opsBundle))
			assert.NotContains(t, own, "bundle not found", "its own bundle reaches the tool: %s", own)
			assert.Contains(t, reader.fails(c.tool, asks(c, "beta")), `has no "write" scope`, "the scope's refusal comes first")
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
		toolMemorySearch: "50", toolMemoryList: "500", toolMemoryChanges: "500", toolTaskList: "200",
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

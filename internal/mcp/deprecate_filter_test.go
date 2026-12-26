package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// memory_deprecate's schema requires the bundle alone, and its filter arguments are memory_search's own: every
// argument of the search that chooses a concept stands here under its name with the same entry — never a second
// spelling — and the search's other arguments, the listing's and the pack's, do not.
func TestDeprecateFilterSchemaIsTheSearchs(t *testing.T) {
	var search, deprecate struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	require.NoError(t, json.Unmarshal([]byte(searchSchema), &search))
	require.NoError(t, json.Unmarshal([]byte(deprecateSchema), &deprecate))
	assert.Equal(t, []string{"bundle"}, deprecate.Required)
	for _, name := range deprecateChoosing {
		require.Contains(t, search.Properties, name, "memory_search's argument")
		require.Contains(t, deprecate.Properties, name, "memory_deprecate's argument")
		// The search's entry — its bounds whole, never a second spelling — with its description a pointer: the
		// full text stands in memory_search's alone, and the catalog does not carry it twice.
		var from, to map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(search.Properties[name], &from), name)
		require.NoError(t, json.Unmarshal(deprecate.Properties[name], &to), name)
		assert.Equal(t, `"`+asSearchDesc+`"`, string(to[keyDescription]), "%s points at memory_search's description", name)
		delete(from, keyDescription)
		delete(to, keyDescription)
		assert.Len(t, to, len(from), "%s: the search's keys, and no other", name)
		for key, bound := range from {
			assert.JSONEq(t, string(bound), string(to[key]), "%s.%s, the search's bound", name, key)
		}
	}
	for _, name := range []string{"query", "limit", "mode", "include_deprecated", "fields"} {
		assert.NotContains(t, deprecate.Properties, name, "the search's own, never the filter's")
	}
	assert.Equal(t, 5+len(deprecateChoosing), len(deprecate.Properties), "bundle, path, superseded_by, expected_version, confirm and the filter")
	assert.JSONEq(t, `{"type":"boolean","description":"With a filter: absent is a dry run — the count and the first 20 paths, nothing written; true deprecates every concept the filter keeps, each its own version — at most 200 in one call"}`,
		string(deprecate.Properties["confirm"]))
}

// The two forms of one call. By a filter: the dry run counts and names the first paths and writes nothing; the
// confirm retires every concept the filter keeps, each with its own version and row, and a Task is never among them;
// the same confirm again writes nothing. One concept: the answer stands as it was, its six keys and no other. A call
// that is neither form is refused naming no value — by the keys it supplies, never by their values: confirm false
// beside a path, an argument that narrows nothing beside a path, an empty replacement beside a filter — and before
// anything is read: a bundle that is not there is not named by the refusal. confirm false beside a filter is the
// dry run.
func TestDeprecateFilterForms(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	for _, spec := range []struct{ path, file string }{
		{"notes/a", "---\ntype: Note\ntitle: A\n---\nA.\n"},
		{"notes/b", "---\ntype: Note\ntitle: B\ntags: [old]\n---\nB.\n"},
		{"tasks/t", "---\ntype: Task\ntitle: T\nstatus: open\n---\nDo it.\n"},
	} {
		f.put(t, opsBundle, spec.path, spec.file)
	}
	byType := `{"bundle":"ops","type":"Note"}`

	dry := e.must(toolMemoryDeprecate, byType)
	assert.Equal(t, map[string]any{"bundle": "ops", "count": float64(2), "paths": []any{"notes/a", "notes/b"}, "truncated": false, "cap": float64(200)}, dry)
	for _, p := range []string{"notes/a", "notes/b"} {
		assert.Equal(t, statusStable, e.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`"}`)[keyStatus], p+": a dry run writes nothing")
	}
	assert.Equal(t, dry, e.must(toolMemoryDeprecate, `{"bundle":"ops","type":"Note","confirm":false}`), "confirm false beside a filter is the dry run")
	// A filter that keeps nothing answers an empty array, never null, in both answers.
	_, text := e.call(toolMemoryDeprecate, `{"bundle":"ops","type":"Document"}`)
	assert.Equal(t, `{"bundle":"ops","cap":200,"count":0,"paths":[],"truncated":false}`, text, "an empty dry run")
	_, text = e.call(toolMemoryDeprecate, `{"bundle":"ops","type":"Document","confirm":true}`)
	assert.Equal(t, `{"already":0,"bundle":"ops","deprecated":0,"paths":[]}`, text, "an empty confirm")
	assert.Equal(t, map[string]any{"bundle": "ops", "count": float64(1), "paths": []any{"notes/b"}, "truncated": false, "cap": float64(200)},
		e.must(toolMemoryDeprecate, `{"bundle":"ops","tags":["old"]}`))

	done := e.must(toolMemoryDeprecate, `{"bundle":"ops","type":"Note","confirm":true}`)
	assert.Equal(t, map[string]any{"bundle": "ops", "deprecated": float64(2), "already": float64(0), "paths": []any{"notes/a", "notes/b"}}, done)
	for _, p := range []string{"notes/a", "notes/b"} {
		get := e.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`"}`)
		assert.Equal(t, "deprecated", get[keyStatus], p)
		assert.EqualValues(t, 2, get[keyVersion], p)
	}
	assert.Equal(t, "open", e.must(toolMemoryGet, `{"bundle":"ops","path":"tasks/t"}`)[keyStatus], "a Task is never deprecated")
	assert.Equal(t, map[string]any{"bundle": "ops", "deprecated": float64(0), "already": float64(2), "paths": []any{}},
		e.must(toolMemoryDeprecate, `{"bundle":"ops","type":"Note","confirm":true}`), "the same confirm again writes nothing")

	// One concept: the answer as it always was — its six keys in their order, and nothing of the filter's.
	f.put(t, opsBundle, "notes/c", "---\ntype: Note\ntitle: C\n---\nC.\n")
	_, text = e.call(toolMemoryDeprecate, `{"bundle":"ops","path":"notes/c","superseded_by":"notes/a"}`)
	assert.Equal(t, `{"bundle":"ops","changed":true,"path":"notes/c","status":"deprecated","superseded_by":"/notes/a.md","version":2}`, text)

	for _, tc := range []struct{ name, args, text string }{
		{"no filter named", `{"bundle":"ops"}`, "Error: memory_deprecate: capsa: invalid deprecate: name a filter; a bundle's whole content is an administrator's to delete, not a tool's to retire"},
		{"the type Task", `{"bundle":"ops","type":"Task"}`, "Error: memory_deprecate: capsa: invalid deprecate: type Task retires nothing; a task's status is the task tools' to write"},
		{"a path with a filter argument", `{"bundle":"ops","path":"notes/a","type":"Note"}`, "Error: memory_deprecate: path takes no filter argument: name one concept, or a filter without a path"},
		{"confirm beside a path", `{"bundle":"ops","path":"notes/a","confirm":true}`, "Error: memory_deprecate: confirm goes with a filter; one concept is deprecated as it is named"},
		{"confirm false beside a path", `{"bundle":"ops","path":"notes/b","confirm":false}`, "Error: memory_deprecate: confirm goes with a filter; one concept is deprecated as it is named"},
		{"tags_match beside a path", `{"bundle":"ops","path":"notes/b","tags_match":"all"}`, "Error: memory_deprecate: path takes no filter argument: name one concept, or a filter without a path"},
		{"stale any beside a path", `{"bundle":"ops","path":"notes/b","stale":"any"}`, "Error: memory_deprecate: path takes no filter argument: name one concept, or a filter without a path"},
		{"an empty list beside a path", `{"bundle":"ops","path":"notes/b","tags":[]}`, "Error: memory_deprecate: path takes no filter argument: name one concept, or a filter without a path"},
		{"an empty replacement beside a filter", `{"bundle":"ops","path_prefix":"notes/","superseded_by":""}`, "Error: memory_deprecate: a replacement is one concept's; the version is read as each concept stands"},
		{"a mix is refused before the bundle is read", `{"bundle":"nope","path":"notes/a","confirm":false}`, "Error: memory_deprecate: confirm goes with a filter; one concept is deprecated as it is named"},
		{"stale any narrows nothing", `{"bundle":"nope","stale":"any"}`, "Error: memory_deprecate: capsa: invalid deprecate: name a filter; a bundle's whole content is an administrator's to delete, not a tool's to retire"},
		{"tags_match without tags narrows nothing", `{"bundle":"nope","tags_match":"all"}`, "Error: memory_deprecate: capsa: invalid deprecate: name a filter; a bundle's whole content is an administrator's to delete, not a tool's to retire"},
		{"an empty list narrows nothing", `{"bundle":"nope","tags":[]}`, "Error: memory_deprecate: capsa: invalid deprecate: name a filter; a bundle's whole content is an administrator's to delete, not a tool's to retire"},
		{"an empty string narrows nothing", `{"bundle":"nope","type":""}`, "Error: memory_deprecate: capsa: invalid deprecate: name a filter; a bundle's whole content is an administrator's to delete, not a tool's to retire"},
		{"an empty object narrows nothing", `{"bundle":"nope","where":{}}`, "Error: memory_deprecate: capsa: invalid deprecate: name a filter; a bundle's whole content is an administrator's to delete, not a tool's to retire"},
		{"a replacement by a filter", `{"bundle":"ops","path_prefix":"notes/","superseded_by":"notes/a"}`, "Error: memory_deprecate: a replacement is one concept's; the version is read as each concept stands"},
		{"a version by a filter", `{"bundle":"ops","path_prefix":"notes/","expected_version":1}`, "Error: memory_deprecate: a replacement is one concept's; the version is read as each concept stands"},
		{"a date as the search reads it", `{"bundle":"ops","created_after":"yesterday"}`, "Error: memory_deprecate: created_after: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := e.fails(toolMemoryDeprecate, tc.args)
			assert.True(t, len(got) >= len(tc.text) && got[:len(tc.text)] == tc.text, got)
			assert.NotContains(t, got, "---", "a refusal names no value")
		})
	}
	assert.Equal(t, "open", e.must(toolMemoryGet, `{"bundle":"ops","path":"tasks/t"}`)[keyStatus], "a refusal by a filter wrote nothing: the task stands")
	for _, p := range []string{"notes/a", "notes/b"} {
		assert.Equal(t, "deprecated", e.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`"}`)[keyStatus], p+": a refused mix wrote nothing new — its version stands at the confirm's")
		assert.EqualValues(t, 2, e.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`"}`)[keyVersion], p)
	}
	// A read token: refused before anything is read.
	reader := f.endpoint(t, f.plain[tokenReader])
	assert.Contains(t, reader.fails(toolMemoryDeprecate, byType), `no "write" scope`)
}

// Both answers of the filter form fit the byte budget: the paths are cut to the longest prefix whose whole answer
// fits, the count and the cap stay whole, and the dry run says it was cut.
func TestDeprecateFilterFitsTheBudget(t *testing.T) {
	f := newFixture(t)
	for i := range 20 {
		f.put(t, opsBundle, fmt.Sprintf("notes/%s-%02d", strings.Repeat("long-path-segment-", 4), i), "---\ntype: Note\ntitle: Long\n---\nLong.\n")
	}
	const budget = 600
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget})
	e := f.endpoint(t, f.plain[tokenWriter])

	dry := e.must(toolMemoryDeprecate, `{"bundle":"ops","type":"Note"}`)
	assert.EqualValues(t, 20, dry["count"], "the count is whole")
	assert.EqualValues(t, 200, dry["cap"])
	assert.Equal(t, true, dry["truncated"], "a path was dropped by the budget")
	assert.LessOrEqual(t, len(compact(t, dry)), budget, "the answer fits")
	kept := len(dry["paths"].([]any))
	assert.Greater(t, kept, 0, "the paths that fit stand")
	assert.Less(t, kept, 20, "not every path fits")

	done := e.must(toolMemoryDeprecate, `{"bundle":"ops","type":"Note","confirm":true}`)
	assert.EqualValues(t, 20, done["deprecated"], "every write is counted, whatever the paths shown")
	assert.EqualValues(t, 0, done["already"])
	assert.NotContains(t, done, "stopped")
	assert.LessOrEqual(t, len(compact(t, done)), budget, "the answer fits")
	assert.Greater(t, len(done["paths"].([]any)), 0)
	assert.Less(t, len(done["paths"].([]any)), 20, "the paths are cut to the budget")
}

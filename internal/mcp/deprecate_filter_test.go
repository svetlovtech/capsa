package mcp

import (
	"encoding/json"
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
		assert.JSONEq(t, string(search.Properties[name]), string(deprecate.Properties[name]), name)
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
// that is neither form is refused naming no value.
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
	_, text := e.call(toolMemoryDeprecate, `{"bundle":"ops","path":"notes/c","superseded_by":"notes/a"}`)
	assert.Equal(t, `{"bundle":"ops","changed":true,"path":"notes/c","status":"deprecated","superseded_by":"/notes/a.md","version":2}`, text)

	for _, tc := range []struct{ name, args, text string }{
		{"no filter named", `{"bundle":"ops"}`, "Error: memory_deprecate: capsa: invalid deprecate: name a filter; a bundle's whole content is an administrator's to delete, not a tool's to retire"},
		{"the type Task", `{"bundle":"ops","type":"Task"}`, "Error: memory_deprecate: capsa: invalid deprecate: type Task retires nothing; a task's status is the task tools' to write"},
		{"a path with a filter argument", `{"bundle":"ops","path":"notes/a","type":"Note"}`, "Error: memory_deprecate: path takes no filter argument: name one concept, or a filter without a path"},
		{"confirm beside a path", `{"bundle":"ops","path":"notes/a","confirm":true}`, "Error: memory_deprecate: confirm goes with a filter; one concept is deprecated as it is named"},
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
	// A read token: refused before anything is read.
	reader := f.endpoint(t, f.plain[tokenReader])
	assert.Contains(t, reader.fails(toolMemoryDeprecate, byType), `no "write" scope`)
}

package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// memory_edit's batch: `items`, up to 16 edits in one call — each one edit as the single form takes it, its own
// write and its own audit row; a refused item refuses itself alone and the others stand.

// editFile is a document as an agent stores one: two sections under its title.
func editFile(name string) string {
	return "---\ntype: How-to\ntitle: " + name + "\n---\n# " + name + "\n\n## Backup\n\nTake the backup first.\n\n## Rollback\n\nRun the rollback script.\n"
}

// batchArgs is a call of memory_edit's batch: the items as they are written, verbatim.
func batchArgs(items ...string) string {
	return `{"bundle":"ops","items":[` + strings.Join(items, ",") + `]}`
}

// entry is one item of a batch's answer on the wire.
type entry struct {
	Path    string `json:"path"`
	Version int    `json:"version"`
	Changed bool   `json:"changed"`
	Op      string `json:"op"`
	Error   string `json:"error"`
}

func editedOf(t *testing.T, e *endpoint, args string) []entry {
	t.Helper()
	env, text := e.call(editTool.Name, args)
	require.False(t, env.Result.IsError, "memory_edit failed: %s", text)
	var out struct {
		Bundle    string  `json:"bundle"`
		Edited    []entry `json:"edited"`
		Truncated bool    `json:"truncated"`
	}
	require.NoError(t, json.Unmarshal(env.Result.StructuredContent, &out), "the structured answer: %s", env.Result.StructuredContent)
	assert.Equal(t, opsBundle, out.Bundle)
	assert.False(t, out.Truncated, "a batch of small entries fits the budget")
	return out.Edited
}

// editRows is the feed's rows of concept.edit as they stand in order: a path a row.
func editRows(t *testing.T, e *endpoint) []string {
	t.Helper()
	feed := e.must(toolMemoryChanges, `{"since":0,"bundle":"ops","limit":500}`)
	var paths []string
	for _, r := range feed["changes"].([]any) {
		row := r.(map[string]any)
		if row[keyKind] == "concept.edit" {
			paths = append(paths, row[keyPath].(string))
		}
	}
	return paths
}

// Three edits on three concepts in one call: each written as the single form writes it, in the items' order,
// each its own audit row.
func TestMemoryEditItemsIsThreeWritesOnThreeConcepts(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	for _, p := range []string{"runbooks/restore", "runbooks/recover", "runbooks/repay"} {
		f.put(t, opsBundle, p, editFile(p))
	}
	before := editRows(t, e)

	got := editedOf(t, e, batchArgs(
		`{"path":"runbooks/restore","section":"Rollback","content":"Run the rollback script, then verify."}`,
		`{"path":"runbooks/recover","section":"Verify","append":true,"content":"Check the row counts."}`,
		`{"path":"runbooks/repay","set":{"x-note":"kept"}}`))
	assert.Equal(t, []entry{
		{Path: "runbooks/restore", Version: 2, Changed: true, Op: "replace"},
		{Path: "runbooks/recover", Version: 2, Changed: true, Op: "append"},
		{Path: "runbooks/repay", Version: 2, Changed: true, Op: "frontmatter"},
	}, got)
	assert.Contains(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)[keyContent], "then verify")
	assert.True(t, strings.HasSuffix(e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/recover"}`)[keyContent].(string), "## Verify\n\nCheck the row counts.\n"))
	assert.Contains(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/repay"}`)[keyContent], "x-note: kept", "the set landed")
	assert.Equal(t, append(before, "runbooks/restore", "runbooks/recover", "runbooks/repay"), editRows(t, e), "one audit row per item, in the items' order")

	// An item that lands the text already there changes nothing, as the single form does.
	got = editedOf(t, e, batchArgs(`{"path":"runbooks/repay","set":{"x-note":"kept"}}`))
	assert.Equal(t, []entry{{Path: "runbooks/repay", Version: 2, Changed: false, Op: "frontmatter"}}, got)
}

// A mixed batch: one item refused by a stale expected_version — its entry carries the single form's own text and
// nothing of it is written — and the others written, before it and after it.
func TestMemoryEditItemsRefuseOneItemAlone(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	for _, p := range []string{"runbooks/restore", "runbooks/recover", "runbooks/repay"} {
		f.put(t, opsBundle, p, editFile(p))
	}
	before := editRows(t, e)
	const refused = `{"path":"runbooks/recover","section":"Rollback","content":"x","expected_version":7}`
	single := e.fails(toolMemoryEdit, `{"bundle":"ops",`+refused[1:])
	assert.Contains(t, single, "is at version 1, not 7")

	got := editedOf(t, e, batchArgs(
		`{"path":"runbooks/restore","section":"Rollback","content":"Run the rollback script, then verify."}`,
		refused,
		`{"path":"runbooks/repay","section":"Rollback","delete":true}`))
	require.Len(t, got, 3)
	assert.Equal(t, entry{Path: "runbooks/restore", Version: 2, Changed: true, Op: "replace"}, got[0])
	assert.Equal(t, entry{Path: "runbooks/recover", Error: single}, got[1], "the entry's error is the single form's text; no version, no op, nothing changed")
	assert.Equal(t, entry{Path: "runbooks/repay", Version: 2, Changed: true, Op: "delete"}, got[2])
	assert.Equal(t, editFile("runbooks/recover"), e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/recover"}`)[keyContent], "the refused item wrote nothing")
	assert.Equal(t, append(before, "runbooks/restore", "runbooks/repay"), editRows(t, e), "the refused item writes no audit row")

	// An item that names no operation is refused as the single form refuses it, and alone.
	got = editedOf(t, e, batchArgs(`{"path":"runbooks/restore"}`, `{"path":"runbooks/restore","section":"Backup","content":"Copy first."}`))
	assert.Equal(t, "Error: memory_edit: a replace is section (the heading as memory_get outline shows it) + content (the section's whole new text); a new section is append: true, its heading in section, its text in content", got[0].Error)
	assert.Equal(t, entry{Path: "runbooks/restore", Version: 3, Changed: true, Op: "replace"}, got[1])
}

// The scope is asked before anything is written: a reader's batch writes nothing, and the single form's
// refusal is the answer, not a list of entries.
func TestMemoryEditItemsCheckTheScopeBeforeAnything(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "runbooks/restore", editFile("Restore"))
	f.put(t, opsBundle, "runbooks/recover", editFile("Recover"))
	reader := f.endpoint(t, f.plain[tokenReader])

	assert.Contains(t, reader.fails(toolMemoryEdit, batchArgs(
		`{"path":"runbooks/restore","section":"Rollback","content":"x"}`,
		`{"path":"runbooks/recover","section":"Rollback","content":"x"}`)), `no "write" scope`)
	for _, p := range []string{"runbooks/restore", "runbooks/recover"} {
		assert.EqualValues(t, 1, reader.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`"}`)[keyVersion], p)
	}
	feed := reader.must(toolMemoryChanges, `{"since":0,"bundle":"ops"}`)
	for _, p := range []string{"runbooks/restore", "runbooks/recover"} {
		assert.Zero(t, kindsOf(feed, "concept.edit", p), "no row of concept.edit for %s", p)
	}
}

// The batch takes the batch alone: an edit's argument at the top level is refused by the schema, and nothing
// is written; so is a list over sixteen, and an item without its path.
func TestMemoryEditItemsTakeNoEditAtTheTopLevel(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "runbooks/restore", editFile("Restore"))
	before := editRows(t, e)
	item := `{"path":"runbooks/restore","section":"Rollback","content":"x"}`
	for _, args := range []string{
		`{"bundle":"ops","items":[` + item + `],"path":"runbooks/restore"}`,
		`{"bundle":"ops","items":[` + item + `],"section":"Rollback"}`,
		`{"bundle":"ops","items":[` + item + `],"expected_version":1}`,
		`{"bundle":"ops","path":"runbooks/restore","items":[]}`,
		`{"bundle":"ops","items":[` + strings.Repeat(item+",", 16) + item + `]}`,
		`{"bundle":"ops","items":[{"section":"Rollback","content":"x"}]}`,
	} {
		text := e.fails(toolMemoryEdit, args)
		assert.Contains(t, text, "validating", args)
		assert.NotContains(t, text, `"edited"`, args)
	}
	assert.Equal(t, before, editRows(t, e), "nothing was written")
	assert.EqualValues(t, 1, e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)[keyVersion])
}

// An item's edit is the single form's: the same properties, each with the single form's type and bounds — only
// its description is short, sending to the single form's, since the catalog is read on every turn.
func TestMemoryEditItemsTakeTheSingleFormsProperties(t *testing.T) {
	var root map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(editSchema), &root))
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(root["properties"], &raw))
	top := map[string]map[string]json.RawMessage{}
	for name, def := range raw {
		var one map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(def, &one), name)
		top[name] = one
	}
	var items struct {
		Items struct {
			Properties map[string]map[string]json.RawMessage `json:"properties"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(raw["items"], &items))
	items.Properties = items.Items.Properties
	require.NotEmpty(t, items.Properties, "the item has its properties")
	require.Len(t, items.Properties, len(top)-2, "the item carries every argument of the single form but bundle and items")
	for name, def := range items.Properties {
		if name != "path" {
			assert.Equal(t, `"As the single form takes it"`, string(def["description"]), name)
		}
		single := top[name]
		delete(def, "description")
		delete(single, "description")
		require.Len(t, def, len(single), "%s: the single form's keywords", name)
		for keyword, value := range def {
			assert.JSONEq(t, string(single[keyword]), string(value), "%s: the single form's %s", name, keyword)
		}
	}
}

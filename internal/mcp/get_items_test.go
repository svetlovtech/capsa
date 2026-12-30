package mcp

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// nextItems is the next_items of a cut answer, each as a map.
func nextItems(t *testing.T, answer map[string]any) []map[string]any {
	t.Helper()
	raw, ok := answer["next_items"].([]any)
	require.True(t, ok, "a cut items answer carries next_items: %v", answer["next_items"])
	out := make([]map[string]any, 0, len(raw))
	for _, row := range raw {
		m, ok := row.(map[string]any)
		require.True(t, ok, "an item is an object: %v", row)
		out = append(out, m)
	}
	return out
}

// memory_get with items reads a mixed batch in one call — a whole file, a section and a limited head —
// one entry per item in the order asked, each equal, key for key, to what one inspected call with its
// path, section and limit answers. An item named twice is read once, at its first place; two items of
// one path are two when their windows differ.
func TestMemoryGetReadsItems(t *testing.T) {
	f, e := threeNotes(t)
	f.put(t, opsBundle, "notes/runbook", outlined(strings.Repeat("Check the row counts. ", 30)))
	args := `{"bundle":"ops","items":[{"path":"notes/a"},{"path":"notes/runbook","section":"Check"},{"path":"notes/b","limit":120}],"inspect":true}`
	got := e.must(toolMemoryGet, args)
	rows := listed(t, got)
	require.Len(t, rows, 3)
	for i, one := range []string{
		`{"bundle":"ops","path":"notes/a","inspect":true}`,
		`{"bundle":"ops","path":"notes/runbook","section":"Check","inspect":true}`,
		`{"bundle":"ops","path":"notes/b","limit":120,"inspect":true}`,
	} {
		assert.Equal(t, e.must(toolMemoryGet, one), rows[i], "the entry is what one call with its path, section and limit answers")
	}
	assert.Equal(t, false, got["truncated"], "a batch under the budget is whole")
	assert.NotContains(t, got, "dropped", "nothing was dropped")
	assert.NotContains(t, got, "dropped_paths", "the items form names what is left out under next_items alone")
	assert.NotContains(t, got, "next_items")
	assert.Equal(t, "ops", got["bundle"], "the list's bundle is the one asked")

	// An offset and a limit are the item's own window, within the file or within its section.
	head := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/c","offset":10,"limit":30},{"path":"notes/runbook","section":"Check","limit":40}],"inspect":true}`))
	require.Len(t, head, 2)
	assert.Equal(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/c","offset":10,"limit":30,"inspect":true}`), head[0])
	assert.Equal(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","section":"Check","limit":40,"inspect":true}`), head[1])

	// An item named twice is one entry, at its first place; two windows of one path are two entries.
	twice := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/c"},{"path":"notes/c.md","limit":50},{"path":"/notes/c/","limit":50}],"inspect":true}`))
	require.Len(t, twice, 2, "the same item twice is read once; another window is another item")
	assert.Equal(t, "notes/c", twice[0]["path"])
	assert.Equal(t, false, twice[0]["truncated"], "the first item is the whole file")
	assert.Equal(t, "notes/c", twice[1]["path"])
	assert.Equal(t, true, twice[1]["truncated"], "the second item is a window of the file")

	// One item is a batch of one.
	single := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/a"}],"inspect":true}`))
	require.Len(t, single, 1)
	assert.Equal(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`), single[0])

	// paths is a sugar of items: the same reader, the same entries.
	sugar := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/b","notes/a"],"inspect":true}`))
	items := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/b"},{"path":"notes/a"}],"inspect":true}`))
	assert.Equal(t, sugar, items, "paths answers as items of a path alone")

	// Each entry answered counts one opening, and a call counts one row; inspect counts none.
	opened := func() float64 {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)["reads"].(map[string]any)["opened"].(float64)
	}
	before := opened()
	one := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/a"},{"path":"notes/a","limit":5}]}`))
	assert.Equal(t, before+2, one[1]["reads"].(map[string]any)["opened"], "two entries answered are two openings of the one document")

	// The arguments the schema could not refuse. items stands alone: not with path, paths, sections
	// or section, and the window of one document is asked inside the item.
	for args, want := range map[string]string{
		`{"bundle":"ops","path":"notes/a","items":[{"path":"notes/b"}]}`:                  "items stands for path and paths",
		`{"bundle":"ops","paths":["notes/a"],"items":[{"path":"notes/b"}]}`:               "items stands for path and paths",
		`{"bundle":"ops","path":"notes/a","sections":["A"],"items":[{"path":"notes/b"}]}`: "items stands for path and paths",
		`{"bundle":"ops","section":"A","items":[{"path":"notes/b"}]}`:                     "section is asked inside an item",
		`{"bundle":"ops","offset":1,"items":[{"path":"notes/b"}]}`:                        "offset and limit are the window of one item",
		`{"bundle":"ops","limit":10,"items":[{"path":"notes/b"}]}`:                        "offset and limit are the window of one item",
		`{"bundle":"ops","items":[]}`:                                                     "minItems",
		`{"bundle":"ops","items":[{"path":""}]}`:                                          "minLength",
		`{"bundle":"ops","items":[{"path":"notes/b","section":" "}]}`:                     "not blank",
		`{"bundle":"ops","outline":true,"items":[{"path":"notes/b","limit":10}]}`:         "outline takes neither offset nor limit",
		`{"bundle":"ops","outline":true,"items":[{"path":"notes/b","offset":1}]}`:         "outline takes neither offset nor limit",
	} {
		assert.Contains(t, e.fails(toolMemoryGet, args), want, args)
	}
	// The schema's own refusals: an item without a path, an item with a key of its own, a negative
	// offset, a list over its bound.
	for args, want := range map[string]string{
		`{"bundle":"ops","items":[{"section":"A"}]}`:                                                     "required",
		`{"bundle":"ops","items":[{"path":"notes/b","bundle":"x"}]}`:                                     "additional properties",
		`{"bundle":"ops","items":[{"path":"notes/b","offset":-1}]}`:                                      "minimum",
		`{"bundle":"ops","items":[{"path":"notes/b","limit":0}]}`:                                        "minimum",
		`{"bundle":"ops","items":[` + strings.Repeat(`{"path":"notes/b"},`, 20) + `{"path":"notes/a"}]}`: "maxItems",
	} {
		assert.Contains(t, e.fails(toolMemoryGet, args), want, args)
	}

	// A token without the read scope is refused as on any read, before any item is read.
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Contains(t, f.endpoint(t, writeOnly).fails(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/a"}]}`), `this token (write-only) has no "read" scope`)
	// A path of a bundle the token may not read is an entry's error, as with paths.
	token, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	restricted := f.endpoint(t, token)
	rows = listed(t, restricted.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/a","limit":20},{"path":"notes/secret"}],"inspect":true}`))
	require.Len(t, rows, 2)
	assert.Contains(t, rows[1]["error"], "not found: ops/notes/secret")
	assert.NotContains(t, rows[0], "error", "the others are answered")
}

// An item that cannot be read — a path not there, a heading the body lacks, an offset past the end —
// stands in its place with error while the others are answered, and counts no opening.
func TestMemoryGetItemsAnswerAnErrorInPlace(t *testing.T) {
	_, e := threeNotes(t)
	got := e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/a","limit":20},{"path":"notes/ghost"},{"path":"notes/b","section":"Nowhere"},{"path":"notes/c","offset":999999}],"inspect":true}`)
	rows := listed(t, got)
	require.Len(t, rows, 4, "every item has its entry")
	assert.Equal(t, "notes/a", rows[0]["path"])
	assert.NotContains(t, rows[0], "error")
	assert.Equal(t, "notes/ghost", rows[1]["path"])
	assert.Contains(t, rows[1]["error"], "not found: ops/notes/ghost")
	assert.Equal(t, "Nowhere", rows[2]["section"], "the entry carries the heading that was asked")
	assert.Contains(t, rows[2]["error"], `no heading "Nowhere" in notes/b`)
	assert.Contains(t, rows[3]["error"], "offset 999999 is past the end of the file")
	assert.Equal(t, false, got["truncated"], "errors are entries, not a cut")
	assert.NotContains(t, got, "next_items")
	assert.Equal(t, "ops", got["bundle"])
}

// The byte budget cuts a batch by whole items: the longest prefix of items that each fit whole stands,
// the first that does not is not cut — it and every item after it come back under next_items, as they
// were asked and in their order, with dropped their count and truncated true. The call that goes on
// takes that list as it stands.
func TestMemoryGetItemsCutByWholeItems(t *testing.T) {
	f, wide := threeNotes(t)
	args := `{"bundle":"ops","items":[{"path":"notes/a"},{"path":"notes/b","limit":400},{"path":"notes/c","limit":60},{"path":"notes/b","offset":900}],"inspect":true}`
	whole := wide.must(toolMemoryGet, args)
	rows := listed(t, whole)
	require.Len(t, rows, 4)
	assert.NotContains(t, whole, "next_items")

	// The budget: the whole answer less the third entry and a third of the fourth — the third would
	// have room to be cut, and is not: it stands whole under next_items with the fourth after it.
	full := jsonBytes(whole)
	room := full - len(compact(t, rows[3])) - len(compact(t, rows[2]))/2
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: room})
	e := f.endpoint(t, f.plain[tokenReader])
	got := e.must(toolMemoryGet, args)
	assert.LessOrEqual(t, jsonBytes(got), room, "the answer is within the budget")
	cut := listed(t, got)
	require.Len(t, cut, 2, "the first two stand whole; the third is not cut")
	assert.Equal(t, rows[0], cut[0])
	assert.Equal(t, rows[1], cut[1], "an item that fits whole stands whole, uncut")
	assert.Equal(t, float64(2), got["dropped"], "the two that did not fit are counted")
	assert.Equal(t, true, got["truncated"])
	assert.NotContains(t, got, "dropped_paths", "the items form does not name them a second time")
	rest := nextItems(t, got)
	require.Len(t, rest, 2, "next_items names the rest in their order")
	assert.Equal(t, map[string]any{"path": "notes/c", "limit": float64(60)}, rest[0], "as it was asked")
	assert.Equal(t, map[string]any{"path": "notes/b", "offset": float64(900)}, rest[1])

	// The call that goes on takes next_items as it stands, under the wide budget again.
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: jsonBytes(whole) + 1})
	again := e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/c","limit":60},{"path":"notes/b","offset":900}],"inspect":true}`)
	assert.Equal(t, []map[string]any{rows[2], rows[3]}, listed(t, again), "and answers what the whole batch answered for them")
	assert.NotContains(t, again, "next_items")

	// The budget is looked for from the small side: the first whole with the second under next_items.
	big := `{"bundle":"ops","items":[{"path":"notes/b"},{"path":"notes/c"}],"inspect":true}`
	two := wide.must(toolMemoryGet, big)
	twoRows := listed(t, two)
	var found map[string]any
	for budget := len(compact(t, twoRows[0])); budget < jsonBytes(two); budget += 16 {
		f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget})
		got = f.endpoint(t, f.plain[tokenReader]).must(toolMemoryGet, big)
		assert.LessOrEqual(t, jsonBytes(got), budget, "the answer is within the budget")
		if dropped, _ := got["dropped"].(float64); dropped == 1 && len(listed(t, got)) == 1 {
			found = got
			break
		}
	}
	require.NotNil(t, found, "a budget that holds the first item alone")
	kept := listed(t, found)
	assert.Equal(t, twoRows[0], kept[0], "the first stands whole, as one call answers it")
	assert.Equal(t, []any{map[string]any{"path": "notes/c"}}, found["next_items"], "and the second is left out, as it was asked")

	// Nothing fits: the first item stands under next_items with every item after it, and dropped counts
	// them all; a list of items longer than the room is fitted from its end, the count staying.
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 1600})
	e = f.endpoint(t, f.plain[tokenReader])
	got = e.must(toolMemoryGet, args)
	assert.LessOrEqual(t, jsonBytes(got), 1600, "the answer is within the budget")
	assert.Empty(t, listed(t, got), "no entry stands")
	assert.Equal(t, float64(4), got["dropped"])
	assert.Equal(t, true, got["truncated"])
	rest = nextItems(t, got)
	assert.NotEmpty(t, rest)
	assert.Equal(t, "notes/a", rest[0]["path"], "in their order, from the first")
	assert.LessOrEqual(t, len(rest), 4)
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: jsonBytes(whole) + 1})
}

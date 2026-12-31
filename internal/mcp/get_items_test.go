package mcp

import (
	"encoding/json"
	"fmt"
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
		assert.Equal(t, asEntry(e.must(toolMemoryGet, one)), rows[i], "the entry is what one call with its path, section and limit answers, under the batch's envelope")
	}
	assert.Equal(t, false, got["truncated"], "a batch under the budget is whole")
	assert.NotContains(t, got, "dropped", "nothing was dropped")
	assert.NotContains(t, got, "dropped_paths", "the items form names what is left out under next_items alone")
	assert.NotContains(t, got, "next_items")
	assert.Equal(t, "ops", got["bundle"], "the list's bundle is the one asked")

	// An offset and a limit are the item's own window, within the file or within its section.
	head := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/c","offset":10,"limit":30},{"path":"notes/runbook","section":"Check","limit":40}],"inspect":true}`))
	require.Len(t, head, 2)
	assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/c","offset":10,"limit":30,"inspect":true}`)), head[0])
	assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","section":"Check","limit":40,"inspect":true}`)), head[1])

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
	assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)), single[0])

	// paths is a sugar of items: the same reader, the same entries.
	sugar := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/b","notes/a"],"inspect":true}`))
	items := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/b"},{"path":"notes/a"}],"inspect":true}`))
	assert.Equal(t, sugar, items, "paths answers as items of a path alone")

	// Each entry answered counts one opening, and a call counts one row; inspect counts none.
	opened := func() float64 {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)["reads"].(map[string]any)["opened"].(float64)
	}
	before := opened()
	one := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/a"},{"path":"notes/a","limit":5}],"keys":["reads"]}`))
	assert.Equal(t, before+2, one[1]["reads"].(map[string]any)["opened"], "two entries answered are two openings of the one document; reads comes when keys names it")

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
		e := f.endpoint(t, f.plain[tokenReader])
		env, text := e.call(toolMemoryGet, big)
		if env.Result.IsError {
			// The first stands alone but not beside the second: the page answers nothing, and is refused.
			assert.Contains(t, text, "ask fewer items in one call", text)
			continue
		}
		got = mustJSON(t, text)
		assert.LessOrEqual(t, jsonBytes(got), budget, "the answer is within the budget")
		// Below, the first stands cut — one call cuts it too — or with error: one call answers it whole,
		// and no entry of the list does. The budget looked for is the first that holds it whole.
		if kept := listed(t, got); len(kept) == 1 && got["dropped"] == float64(1) && kept[0]["error"] == nil && kept[0]["truncated"] == false {
			found = got
			break
		}
	}
	require.NotNil(t, found, "a budget that holds the first item alone")
	kept := listed(t, found)
	assert.Equal(t, twoRows[0], kept[0], "the first stands whole, as one call answers it")
	assert.Equal(t, []any{map[string]any{"path": "notes/c"}}, found["next_items"], "and the second is left out, as it was asked")

	// A budget that holds no item whole: the first fits whole nowhere on the page, and is not deferred
	// for good — it stands cut as one call cuts it, a window with next_offset — and every item after it
	// is under next_items as it was asked, in its order, dropped their count. The calls that go on
	// take that list at the same budget, and each answers at least one item: the way on ends.
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 1600})
	e = f.endpoint(t, f.plain[tokenReader])
	got = e.must(toolMemoryGet, args)
	assert.LessOrEqual(t, jsonBytes(got), 1600, "the answer is within the budget")
	first := listed(t, got)
	require.NotEmpty(t, first, "the first item stands, cut")
	assert.Equal(t, "notes/a", first[0]["path"], "in its place, from the first")
	assert.Equal(t, true, first[0]["truncated"], "cut as one call cuts it")
	next, _ := first[0]["next_offset"].(float64)
	assert.Greater(t, next, float64(0), "with the way on")
	assert.True(t, strings.HasPrefix(rows[0]["content"].(string), first[0]["content"].(string)), "a prefix of the whole document")
	assert.Equal(t, float64(3), got["dropped"])
	items := nextItems(t, got)
	require.Len(t, items, 3, "next_items names every item not answered")
	for page := 0; len(items) > 0; page++ {
		require.Less(t, page, 3, "each call answers at least one item: the way on ends")
		assert.Equal(t, true, got["truncated"])
		batch, err := json.Marshal(map[string]any{"bundle": "ops", "items": items, "inspect": true})
		require.NoError(t, err)
		got = e.must(toolMemoryGet, string(batch))
		assert.LessOrEqual(t, jsonBytes(got), 1600, "the answer is within the budget")
		kept := listed(t, got)
		require.NotEmpty(t, kept, "the call answers at least one item")
		for i, row := range kept {
			assert.Equal(t, items[i]["path"], row["path"], "the entries are the list's prefix, in its order")
		}
		if len(kept) == len(items) {
			assert.NotContains(t, got, "next_items", "the last item is answered")
			break
		}
		assert.Equal(t, float64(len(items)-len(kept)), got["dropped"], "dropped counts the items not answered")
		assert.Equal(t, items[len(kept):], nextItems(t, got), "next_items is the tail of the list asked, as it stands")
		items = items[len(kept):]
	}
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: jsonBytes(whole) + 1})
}

// An item that fits whole nowhere is answered, never deferred for good: the first of a page that holds
// nothing else is cut as one call cuts it — a window with next_offset — and the call that goes on
// continues it with that offset. A document of twice the budget is read to its end through items.
func TestMemoryGetItemsAnswerAnItemThatFitsNowhere(t *testing.T) {
	f, _ := threeNotes(t)
	body := strings.Repeat("0123456789abcdef", 2*DefaultMaxResultBytes/16)
	text := "---\ntype: Note\ntitle: Huge\n---\n# Huge\n\n" + body
	f.put(t, opsBundle, "notes/huge", text)
	e := f.endpoint(t, f.plain[tokenReader])
	items := `{"path":"notes/huge"},{"path":"notes/a","limit":20}`
	var pages []string
	for page := 0; ; page++ {
		require.Less(t, page, 4, "twice the budget is three pages at the most")
		got := e.must(toolMemoryGet, `{"bundle":"ops","items":[`+items+`],"inspect":true}`)
		assert.LessOrEqual(t, jsonBytes(got), int(DefaultMaxResultBytes), "the answer is within the budget")
		rows := listed(t, got)
		require.NotEmpty(t, rows, "a page stands")
		row := rows[0]
		assert.Equal(t, "notes/huge", row["path"], "the item is answered in its place, cut")
		pages = append(pages, row["content"].(string))
		if row["truncated"] == false {
			assert.NotContains(t, got, "next_items", "the rest of the batch is answered behind it")
			break
		}
		assert.Equal(t, float64(len(text)), row["content_bytes"], "with the size of the whole")
		assert.Equal(t, []any{map[string]any{"path": "notes/a", "limit": float64(20)}}, got["next_items"], "the item after it is under next_items, as it was asked")
		items = fmt.Sprintf(`{"path":"notes/huge","offset":%d},{"path":"notes/a","limit":20}`, int(row["next_offset"].(float64)))
	}
	assert.Equal(t, text, strings.Join(pages, ""), "the pages joined are the document")
}

// A list that cannot be answered while every item is named is refused, and nothing of it is lost:
// next_items is never cut from its end — the call that goes on would skip the items after the cut.
// The items name more bytes than one answer holds, or the first entry fits nowhere beside the items
// after it; fewer items fit one answer.
func TestMemoryGetItemsRefuseAListThatFitsNowhere(t *testing.T) {
	f, e := threeNotes(t)
	long := "notes/" + strings.Repeat("long/", 90) + "x" // a path of some 450 bytes
	all := make([]string, 0, maxGetItems)
	for i := range maxGetItems {
		all = append(all, fmt.Sprintf(`{"path":%q,"section":%q}`, fmt.Sprintf("%s%d", long, i), strings.Repeat("h", 1500)))
	}
	refusal := "the first item's answer and the 19 items after it do not fit one answer of 32768 bytes: ask fewer items in one call"
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"ops","items":[`+strings.Join(all, ",")+`],"inspect":true}`), refusal)

	// The same items under a budget that holds them: every entry stands, none is deferred.
	got := e.must(toolMemoryGet, `{"bundle":"ops","items":[`+strings.Join(all[:5], ",")+`],"inspect":true}`)
	rows := listed(t, got)
	require.NotEmpty(t, rows)
	if len(rows) < 5 {
		assert.Equal(t, float64(5-len(rows)), got["dropped"])
		require.Len(t, nextItems(t, got), 5-len(rows), "every item not answered is named")
	} else {
		assert.NotContains(t, got, "next_items")
	}
	assert.Contains(t, rows[0]["error"], "not found: ops/"+long+"0")

	// A budget of the least a configuration permits holds the twenty names and no entry beside them.
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 1024})
	narrow := f.endpoint(t, f.plain[tokenReader])
	names := make([]string, 0, maxGetItems)
	for i := range maxGetItems {
		names = append(names, fmt.Sprintf(`{"path":%q}`, fmt.Sprintf("notes/%s%d", strings.Repeat("n", 40), i)))
	}
	assert.Contains(t, narrow.fails(toolMemoryGet, `{"bundle":"ops","items":[`+strings.Join(names, ",")+`],"inspect":true}`),
		"the first item's answer and the 19 items after it do not fit one answer of 1024 bytes: ask fewer items in one call")
}

// next_items carries the path as it was asked: a path is normalized once, by the read, and the entry
// of the call that goes on is never a normalized one normalized again.
func TestMemoryGetItemsNextItemsCarryThePathAsAsked(t *testing.T) {
	assert.Equal(t, getItem{Path: "notes/a.md.md", Offset: 3}, getAsk{path: "notes/a.md.md", offset: 3}.item())

	f, _ := threeNotes(t)
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 1500})
	// The first item fills the page; the second fits nowhere beside it.
	e := f.endpoint(t, f.plain[tokenReader])
	got := e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"notes/a","limit":400},{"path":"/notes/b.md"}],"inspect":true}`)
	assert.Equal(t, []any{map[string]any{"path": "/notes/b.md"}}, got["next_items"], "the path as it was asked")
	// The call that goes on takes that list as it stands, and reads the document that was asked.
	again := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","items":[{"path":"/notes/b.md"}],"inspect":true}`))
	require.Len(t, again, 1)
	assert.Equal(t, "notes/b", again[0]["path"], "normalized once, by the read")
	assert.NotContains(t, again[0], "error")
}

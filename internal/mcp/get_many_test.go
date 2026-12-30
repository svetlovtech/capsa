package mcp

import (
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// listed is the documents of a list's answer, each as a map.
func listed(t *testing.T, answer map[string]any) []map[string]any {
	t.Helper()
	raw, ok := answer["documents"].([]any)
	require.True(t, ok, "memory_get with paths or sections answers documents: %v", answer["documents"])
	out := make([]map[string]any, 0, len(raw))
	for _, row := range raw {
		m, ok := row.(map[string]any)
		require.True(t, ok, "an entry is an object: %v", row)
		out = append(out, m)
	}
	return out
}

// asEntry is one call's answer as the entry of a list stands beside it: without the keys a batch answers
// only when keys names them.
func asEntry(one map[string]any) map[string]any {
	entry := maps.Clone(one)
	for _, key := range batchKeys {
		delete(entry, key)
	}
	return entry
}

// quoted is a list of names as JSON writes them, comma-separated.
func quoted(paths ...string) string {
	quoted := make([]string, 0, len(paths))
	for _, p := range paths {
		quoted = append(quoted, fmt.Sprintf("%q", p))
	}
	return strings.Join(quoted, ",")
}

// threeNotes stores three documents of a bundle — a, b and c, each under its own heading — and gives the
// reader's endpoint over them.
func threeNotes(t *testing.T) (*fixture, *endpoint) {
	t.Helper()
	f := newFixture(t)
	for _, c := range []struct{ path, text string }{
		{"notes/a", "Alpha one. "}, {"notes/b", "Beta two. "}, {"notes/c", "Gamma three. "},
	} {
		f.put(t, opsBundle, c.path, "---\ntype: Note\ntitle: "+strings.ToUpper(c.path[len(c.path)-1:])+"\n---\n# "+strings.ToUpper(c.path[len(c.path)-1:])+"\n\n"+strings.Repeat(c.text, 200))
	}
	e := f.endpoint(t, f.plain[tokenReader])
	return f, e
}

// memory_get with paths reads several documents of the one bundle in one call: one entry per path, in
// the order asked, each equal, key for key, to what one inspected call with path answers. A path named
// twice is read once, at its first place. The arguments that make no list are refused: paths with path,
// sections with section, the two lists together, offset or limit with either, a list over its bound, an
// empty list, an empty name.
func TestMemoryGetReadsSeveralPaths(t *testing.T) {
	_, e := threeNotes(t)
	paths := `{"bundle":"ops","paths":[` + quoted("notes/b", "notes/a", "notes/c") + `],"inspect":true}`
	got := e.must(toolMemoryGet, paths)
	rows := listed(t, got)
	require.Len(t, rows, 3)
	for i, p := range []string{"notes/b", "notes/a", "notes/c"} {
		assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`","inspect":true}`)), rows[i], "the entry of %s is what one call with path answers, under the batch's envelope", p)
		for _, key := range batchKeys {
			assert.NotContains(t, rows[i], key, "a batch answers %s only when keys names it", key)
		}
	}
	assert.Equal(t, false, got["truncated"], "a list under the budget is whole")
	assert.NotContains(t, got, "dropped", "nothing was dropped")
	assert.NotContains(t, got, "dropped_paths")
	assert.Equal(t, "ops", got["bundle"], "the list's bundle is the one asked")

	// A path named twice is one entry, at its first place; another spelling of it is the same path.
	twice := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/c","notes/a.md","notes/c"],"inspect":true}`))
	require.Len(t, twice, 2, "a path named twice is read once")
	assert.Equal(t, "notes/c", twice[0]["path"])
	assert.Equal(t, "notes/a", twice[1]["path"])

	// Two spellings of one path are one document: one entry, at its first place, and one opening.
	before := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b","inspect":true}`)["reads"].(map[string]any)["opened"].(float64)
	one := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/b.md","notes/b","/notes/b/"],"keys":["reads"]}`))
	require.Len(t, one, 1, "the spellings of one path are one entry")
	assert.Equal(t, "notes/b", one[0]["path"])
	assert.Equal(t, before+1, one[0]["reads"].(map[string]any)["opened"], "one opening, not one a spelling")

	// One path is a list of one.
	single := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a"],"inspect":true}`))
	require.Len(t, single, 1)
	assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)), single[0])

	// The arguments that make no list. A call that names no document — neither path nor paths — is
	// refused before any read, and counts no opening.
	opened := func() float64 {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)["reads"].(map[string]any)["opened"].(float64)
	}
	had := opened()
	for args, want := range map[string]string{
		`{"bundle":"ops","path":"notes/a","paths":["notes/b"]}`:                            "paths stands for path",
		`{"bundle":"ops","paths":["notes/b"],"section":"A"}`:                               "section is asked with path alone",
		`{"bundle":"ops","paths":["notes/b"],"section":"A","outline":true}`:                "section is asked with path alone",
		`{"bundle":"ops","path":"notes/a","section":"A","sections":["A"]}`:                 "sections stands for section",
		`{"bundle":"ops","paths":["notes/b"],"sections":["A"]}`:                            "one at a time",
		`{"bundle":"ops","paths":["notes/a"],"offset":1}`:                                  "offset and limit are the window of one document",
		`{"bundle":"ops","paths":["notes/a"],"limit":10}`:                                  "offset and limit are the window of one document",
		`{"bundle":"ops","path":"notes/a","sections":["A"],"limit":10}`:                    "offset and limit are the window of one document",
		`{"bundle":"ops","sections":["A"]}`:                                                "sections are headings of one document",
		`{"bundle":"ops","paths":[]}`:                                                      "minItems",
		`{"bundle":"ops","path":"notes/a","sections":[]}`:                                  "minItems",
		`{"bundle":"ops","paths":["notes/a",""]}`:                                          "minLength",
		`{"bundle":"ops","path":"notes/a","sections":["A",""]}`:                            "minLength",
		`{"bundle":"ops","paths":[` + quoted(many("notes/%d", 21)...) + `]}`:               "maxItems",
		`{"bundle":"ops","path":"notes/a","sections":[` + quoted(many("%d", 21)...) + `]}`: "maxItems",
		`{"bundle":"ops"}`:               "path or paths names the document",
		`{"bundle":"ops","path":""}`:     "path or paths names the document",
		`{"bundle":"ops","section":"A"}`: "path or paths names the document",
	} {
		assert.Contains(t, e.fails(toolMemoryGet, args), want, args)
	}
	assert.Equal(t, had, opened(), "a refused call counts no opening")
	// The bounds, an empty list and an empty name are the schema's refusal, as the bound itself stands.
	assert.Len(t, listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":[`+quoted(append(many("notes/%d", 19), "notes/a")...)+`],"inspect":true}`)), 20)
	assert.Len(t, listed(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","sections":[`+quoted(append(many("%d", 19), "A")...)+`],"inspect":true}`)), 20, "a heading named once and twenty headings absent: an entry per heading, errors named")
}

// equalJSON says two decoded answers are the same object.
func equalJSON(t *testing.T, a, b any) bool {
	t.Helper()
	return compact(t, a) == compact(t, b)
}

// many is n names by a format, 0 to n-1.
func many(format string, n int) []string {
	out := make([]string, 0, n)
	for i := range n {
		out = append(out, fmt.Sprintf(format, i))
	}
	return out
}

// memory_get with sections reads several headings of the one path in one call: one entry per heading, in
// the order asked, each equal, key for key, to what one inspected call with path and section answers.
func TestMemoryGetReadsSeveralSections(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/runbook", outlined(strings.Repeat("Check the row counts. ", 4)))
	ask := `{"bundle":"ops","path":"notes/runbook","sections":["Start","Deep","Stop"],"inspect":true}`
	rows := listed(t, e.must(toolMemoryGet, ask))
	require.Len(t, rows, 3)
	for i, h := range []string{"Start", "Deep", "Stop"} {
		assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","section":"`+h+`","inspect":true}`)), rows[i], "the entry of %s is what one call with section answers", h)
		assert.Equal(t, h, rows[i]["section"])
	}
	// A heading named twice is one entry, at its first place; a name as a section edit writes it —
	// Parent > Child — is the same heading.
	twice := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","sections":["Deep","Start > Check","Deep"],"inspect":true}`))
	require.Len(t, twice, 2)
	assert.Equal(t, "Deep", twice[0]["section"])
	assert.Equal(t, "Check", twice[1]["section"])
}

// An entry that cannot be read does not fail the call: it stands in its place with its bundle, its path,
// its section when one was asked and error — the text one call's refusal carries. A path not there
// between two that are, a heading the body lacks, a version the concept never had, a path of another
// bundle to a restricted token; the call's own bundle outside the token's list refuses the call.
func TestMemoryGetListEntryThatCannotBeRead(t *testing.T) {
	f, e := threeNotes(t)
	rows := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/ghost","notes/c"],"inspect":true}`))
	require.Len(t, rows, 3, "three entries, the middle one with an error")
	assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)), rows[0], "the others are whole")
	assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/c","inspect":true}`)), rows[2], "the others are whole")
	assert.Equal(t, "notes/ghost", rows[1]["path"])
	assert.Equal(t, "Error: memory_get: not found: ops/notes/ghost; memory_search or memory_list shows the paths of ops", rows[1]["error"])
	assert.Equal(t, map[string]any{"bundle": "ops", "path": "notes/ghost", "error": rows[1]["error"]}, rows[1], "an entry with an error carries no document: the path and the error")

	// A heading the body lacks: the error names the body's headings, as one call's refusal does.
	f.put(t, opsBundle, "notes/runbook", outlined(strings.Repeat("Row. ", 3)))
	one := e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","section":"Ghost"}`)
	rows = listed(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","sections":["Ghost","Start"],"inspect":true}`))
	require.Len(t, rows, 2)
	assert.Equal(t, "Ghost", rows[0]["section"])
	assert.Equal(t, one, rows[0]["error"], "the entry's error is the text one call's refusal carries")
	assert.Contains(t, rows[0]["error"], "its headings: Start")
	assert.Equal(t, "Start", rows[1]["section"])
	assert.NotContains(t, rows[1], "error")

	// A version the concept never had.
	for _, text := range []string{"One.\n", "Two.\n"} {
		f.put(t, opsBundle, "notes/v", "---\ntype: Note\n---\n"+text)
	}
	rows = listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/v"],"version":7,"inspect":true}`))
	require.Len(t, rows, 2)
	assert.Equal(t, "Error: memory_get: ops/notes/v has no version 7; its latest is 2", rows[1]["error"])
	assert.Equal(t, "Error: memory_get: ops/notes/a has no version 7; its latest is 1", rows[0]["error"], "version is asked of every entry")

	// A name that addresses several sections is an entry's refusal too.
	many := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","sections":["Start > Check > Deep > Nowhere"],"inspect":true}`))
	assert.Contains(t, many[0]["error"], "no heading", "a name the body lacks, as one call refuses it: %v", many[0])

	// The token's bundle restriction: a path of another bundle is an entry with the error of an unknown
	// one, and the call's bundle outside the token's list refuses the call, as on any read.
	f.put(t, "other", "notes/secret", "---\ntype: Note\n---\nHidden.\n")
	plain, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	f.plain["ops-only"] = plain
	restricted := f.endpoint(t, f.plain["ops-only"])
	rows = listed(t, restricted.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/secret"],"inspect":true}`))
	require.Len(t, rows, 2)
	assert.Contains(t, rows[1]["error"], "not found: ops/notes/secret", "a path of another bundle is not found, as one call answers it")
	assert.Contains(t, restricted.fails(toolMemoryGet, `{"bundle":"other","paths":["notes/secret"]}`), "memory_whoami lists the bundles")
	assert.Contains(t, restricted.fails(toolMemoryGet, `{"bundle":"nope","paths":["notes/a"]}`), "memory_whoami lists the bundles", "an unknown bundle alike")
}

// The byte budget holds the list in the order asked: an entry that fits whole stands whole, the first
// that does not is cut as a single call cuts it — the window from its start, truncated, next_offset —
// and the entries after it are dropped: absent, counted under dropped and named under dropped_paths in
// order, the answer truncated. Cut to nothing, an entry is dropped with the rest.
func TestMemoryGetListHeldByTheBudget(t *testing.T) {
	f, wide := threeNotes(t)
	whole := wide.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"],"inspect":true}`)
	rows := listed(t, whole)
	require.Len(t, rows, 3)
	// The budget: the whole list less the third entry and half of the second.
	full := jsonBytes(whole)
	half := len(compact(t, rows[1])) / 2
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: full - len(compact(t, rows[2])) - 1 - half})
	e := f.endpoint(t, f.plain[tokenReader])
	got := e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"],"inspect":true}`)
	assert.LessOrEqual(t, jsonBytes(got), f.srv.opts.MaxResultBytes, "the answer is within the budget")
	cut := listed(t, got)
	require.Len(t, cut, 2, "the first whole, the second cut, the third absent")
	assert.Equal(t, rows[0], cut[0], "an entry that fits whole stands whole")
	assert.Equal(t, true, cut[1]["truncated"], "the first that does not is cut")
	assert.EqualValues(t, len(rows[1]["content"].(string)), cut[1]["content_bytes"], "the size is the whole content's")
	part := cut[1]["content"].(string)
	assert.Equal(t, rows[1]["content"].(string)[:len(part)], part, "the window is the start of the content")
	assert.EqualValues(t, len(part), cut[1]["next_offset"], "next_offset is where that content left off")
	assert.Equal(t, float64(1), got["dropped"], "the entries after it are dropped")
	assert.Equal(t, []any{"notes/c"}, got["dropped_paths"], "named in order")
	assert.Equal(t, true, got["truncated"])
	// The rest is asked again with offset — the cut entry's own.
	assert.Equal(t, rows[1]["content"].(string)[len(part):], e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b","offset":`+strconv.Itoa(intOf(cut[1]["next_offset"]))+`,"inspect":true}`)["content"])

	// Cut to nothing: the entry is dropped with the rest, the first stands whole. The budget is looked
	// for from the small side: the first whole with the two names reserved, no byte for the second.
	var found map[string]any
	for budget := full - len(compact(t, rows[2])) - len(compact(t, rows[1])); budget < full; budget += 16 {
		f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget})
		got = f.endpoint(t, f.plain[tokenReader]).must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"],"inspect":true}`)
		assert.LessOrEqual(t, jsonBytes(got), budget, "the answer is within the budget")
		if dropped, _ := got["dropped"].(float64); dropped == 2 && equalJSON(t, listed(t, got)[0], rows[0]) {
			found = got
			break
		}
	}
	require.NotNil(t, found, "a budget that drops the second entry with the third")
	assert.Equal(t, []map[string]any{rows[0]}, listed(t, found), "the first stands whole")
	assert.Equal(t, []any{"notes/b", "notes/c"}, found["dropped_paths"])
	assert.Equal(t, true, found["truncated"])
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: jsonBytes(whole) + 1})

	// A section's list names its dropped entries by the heading: path#heading.
	f.put(t, opsBundle, "notes/runbook", outlined(strings.Repeat("Check the row counts. ", 30)))
	sections := `{"bundle":"ops","path":"notes/runbook","sections":["Start","Check","Deep"],"inspect":true}`
	whole = e.must(toolMemoryGet, sections)
	rows = listed(t, whole)
	require.Len(t, rows, 3)
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: jsonBytes(whole) - len(compact(t, rows[2])) - 1 - len(compact(t, rows[1]))/3})
	e = f.endpoint(t, f.plain[tokenReader])
	got = e.must(toolMemoryGet, sections)
	assert.LessOrEqual(t, jsonBytes(got), f.srv.opts.MaxResultBytes, "the answer is within the budget")
	assert.Len(t, listed(t, got), 2)
	assert.Equal(t, []any{"notes/runbook#Deep"}, got["dropped_paths"], "a dropped section is named by its path and its heading")

	// A list under the budget answers without dropped.
	delete(whole, "truncated")
	assert.NotContains(t, wide.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"],"inspect":true}`), "dropped")
}

// What composes, composes per entry. inspect leaves every entry's reads as they stand and the journal
// keeps no row of the call; without it each entry that is answered counts one opening and an entry with
// an error counts none — one row for the call, keyed by each document its answer holds. outline, version and near
// are asked of every entry.
func TestMemoryGetListComposesPerEntry(t *testing.T) {
	f, e := threeNotes(t)
	reads := func(m map[string]any) map[string]any {
		r, ok := m["reads"].(map[string]any)
		require.True(t, ok, "memory_get answers reads: %v", m["reads"])
		return r
	}
	rows := func() []store.JournalEntry {
		page, err := f.svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		return page.Journal
	}
	before := make([]map[string]any, 0, 3)
	for _, p := range []string{"notes/a", "notes/b", "notes/c"} {
		before = append(before, reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`","inspect":true}`)))
	}
	had := len(rows())
	list := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c","notes/ghost"],"keys":["reads"],"inspect":true}`))
	assert.Len(t, list, 4)
	for i := range 3 {
		assert.Equal(t, before[i], reads(list[i]), "an inspected list moves no count")
	}
	assert.Len(t, rows(), had, "an inspected call leaves no row")

	// Without inspect: each answered entry counts one opening, an entry with an error counts none; one
	// row for the call.
	list = listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c","notes/ghost"],"keys":["reads"]}`))
	for i := range 3 {
		after := reads(list[i])
		assert.Equal(t, before[i]["opened"].(float64)+1, after["opened"], "each answered entry counts its opening once")
		assert.Contains(t, after, "last_opened_at")
	}
	assert.NotContains(t, list[3], "reads", "an entry with an error counts none")
	kept := rows()
	require.Len(t, kept, had+1, "one row for the call")
	assert.Equal(t, store.JournalAnswered, kept[len(kept)-1].Status)
	assert.Equal(t, opsBundle+"/notes/a", kept[len(kept)-1].Target, "the row's target is the first document the answer holds")
	assert.Equal(t, []string{opsBundle + "/notes/a", opsBundle + "/notes/b", opsBundle + "/notes/c"}, kept[len(kept)-1].Targets,
		"the row carries each document the answer holds, in the order answered — the entry with an error is not among them")

	// outline: the headings of every entry, and no body.
	f.put(t, opsBundle, "notes/runbook", outlined(strings.Repeat("Row. ", 3)))
	list = listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/runbook","notes/a"],"outline":true,"inspect":true}`))
	assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","outline":true,"inspect":true}`)), list[0], "outline is asked of every entry")
	assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","outline":true,"inspect":true}`)), list[1])
	assert.Len(t, entries(t, list[0]), 6)

	// version: that version of every entry, under the concept's fields as they stand.
	for _, text := range []string{"First.\n", "Second.\n"} {
		f.put(t, opsBundle, "notes/v", "---\ntype: Note\n---\n# One\n\n"+text)
	}
	list = listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/v","notes/a"],"version":1,"inspect":true}`))
	assert.Equal(t, asEntry(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/v","version":1,"inspect":true}`)), list[0], "version is asked of every entry")
	assert.Equal(t, float64(2), list[0]["latest_version"])
	assert.Equal(t, false, list[0]["current"])

	// near: the edges of every entry.
	_, err := f.svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = f.svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)
	list = listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b"],"near":true,"inspect":true}`))
	for i, p := range []string{"notes/a", "notes/b"} {
		one := e.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`","near":true,"inspect":true}`)
		assert.Equal(t, one["near"], list[i]["near"], "the near edges of %s are its own", p)
	}
}

// The openings of a list are counted for the entries the call returns alone, once the list is final: an
// entry the byte budget drops counts nothing, and each standing entry answers its reads as its opening
// left them.
func TestMemoryGetListCountsTheEntriesItReturns(t *testing.T) {
	f, wide := threeNotes(t)
	reads := func(m map[string]any) map[string]any {
		r, ok := m["reads"].(map[string]any)
		require.True(t, ok, "memory_get answers reads: %v", m["reads"])
		return r
	}
	openedOf := func(p string) float64 {
		return reads(wide.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`","inspect":true}`))["opened"].(float64)
	}
	// Every document opened once before, so that each entry's reads carry a stamp to-day.
	wide.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"]}`)
	before := []float64{openedOf("notes/a"), openedOf("notes/b"), openedOf("notes/c")}
	whole := wide.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"],"inspect":true}`)
	rows := listed(t, whole)
	require.Len(t, rows, 3)
	// The budget: the whole list less the third entry and half of the second — the first stands whole,
	// the second is cut, the third is dropped.
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: jsonBytes(whole) - len(compact(t, rows[2])) - 1 - len(compact(t, rows[1]))/2})
	e := f.endpoint(t, f.plain[tokenReader])
	got := e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"],"keys":["reads"]}`)
	assert.LessOrEqual(t, jsonBytes(got), f.srv.opts.MaxResultBytes, "the answer is within the budget")
	cut := listed(t, got)
	require.Len(t, cut, 2, "the first whole, the second cut, the third dropped")
	assert.Equal(t, []any{"notes/c"}, got["dropped_paths"])
	for i := range 2 {
		assert.Equal(t, before[i]+1, reads(cut[i])["opened"], "a standing entry counts its opening once and answers it")
		assert.Contains(t, reads(cut[i]), "last_opened_at", "a stamp where the count writes one")
	}
	assert.Equal(t, before[2], openedOf("notes/c"), "the dropped entry counts nothing")
}

// headingsDoc is a document of n headings, each named by name and its number after a word of the width
// asked — none when zero: a row of its outline is the heading and the keys around it.
func headingsDoc(name string, n, wide int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "---\ntype: How-to\ntitle: %s\n---\nIntro.\n", name)
	word := name
	if wide > 0 {
		word += " " + strings.Repeat("w", wide)
	}
	for i := range n {
		fmt.Fprintf(&b, "\n# %s %d\n\nText %d.\n", word, i, i)
	}
	return b.String()
}

// An outline the byte budget cut does not fit whole in a list, though a single call's cut leaves room
// the list's keys take: it is cut again under the room left, and the entries after it are dropped and
// counted, the answer truncated at the top. A cut by the count of headings alone stands as a single
// call answers it.
func TestMemoryGetListHoldsAnOutlineTheBudgetCut(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/long", headingsDoc("Long", 120, 280))
	f.put(t, opsBundle, "notes/long2", headingsDoc("Longtwo", 120, 280))
	f.put(t, opsBundle, "notes/small", "---\ntype: Note\ntitle: Small\n---\n# Small\n\nSmall.\n")
	one := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/long","outline":true,"inspect":true}`)
	alone := len(entries(t, one))
	require.Equal(t, true, one["truncated"], "one call cuts the outline by the byte budget")
	require.Less(t, alone, 120, "and by bytes, not by the count of headings")

	// A small entry after it would fit the room the single call's cut leaves: it is dropped all the same.
	got := e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/long","notes/small"],"outline":true,"inspect":true}`)
	assert.LessOrEqual(t, jsonBytes(got), f.srv.opts.MaxResultBytes, "the answer is within the budget")
	rows := listed(t, got)
	require.Len(t, rows, 1, "the first cut, the second dropped")
	assert.Equal(t, true, rows[0]["truncated"])
	assert.Less(t, len(entries(t, rows[0])), alone, "cut again under the room left")
	assert.Equal(t, []any{"notes/small"}, got["dropped_paths"])
	assert.Equal(t, true, got["truncated"], "truncated at the top")

	// Two long ones: the first cut, the second dropped.
	got = e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/long","notes/long2"],"outline":true,"inspect":true}`)
	assert.LessOrEqual(t, jsonBytes(got), f.srv.opts.MaxResultBytes, "the answer is within the budget")
	rows = listed(t, got)
	require.Len(t, rows, 1)
	assert.Less(t, len(entries(t, rows[0])), alone, "cut again under the room left")
	assert.Equal(t, []any{"notes/long2"}, got["dropped_paths"])
	assert.Equal(t, true, got["truncated"], "truncated at the top")

	// A cut by the count of headings alone is whole: the entry stands with its two hundred, and the one
	// after it.
	f.put(t, opsBundle, "notes/many", headingsDoc("Many", 205, 0))
	got = e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/many","notes/small"],"outline":true,"inspect":true}`)
	rows = listed(t, got)
	require.Len(t, rows, 2, "an outline cut by the count alone fits whole")
	assert.Len(t, entries(t, rows[0]), maxOutlineHeadings)
	assert.Equal(t, float64(205), rows[0]["outline_total"])
	assert.Equal(t, false, got["truncated"], "nothing was cut by the list")
	assert.NotContains(t, got, "dropped")
}

// The answer is fitted as it will be sent: when no entry fits, the list's own key — an empty list — is
// among the bytes the dropped names are cut to, so a name that would fit beside no list is left out.
func TestMemoryGetListFitsTheAnswerItSends(t *testing.T) {
	f := newFixture(t)
	long := "notes/" + strings.Repeat("x", 843)
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\ntitle: A\n---\n# A\n\nAlpha.\n")
	// The answer with the name and without the list's key, and with both.
	narrow := jsonBytes(getOutput{Bundle: opsBundle, Truncated: true, Dropped: 1, DroppedPaths: []string{long}})
	wide := jsonBytes(getOutput{Bundle: opsBundle, Truncated: true, Dropped: 1, DroppedPaths: []string{long}, Documents: []documentOutput{}})
	require.Greater(t, wide, narrow, "the empty list is bytes of the answer")
	for _, tc := range []struct {
		budget int
		named  bool
	}{{narrow, false}, {wide - 1, false}, {wide, true}} {
		f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: tc.budget})
		e := f.endpoint(t, f.plain[tokenReader])
		got := e.must(toolMemoryGet, `{"bundle":"ops","paths":["`+long+`"]}`)
		assert.LessOrEqual(t, jsonBytes(got), tc.budget, "the answer is within the budget of %d", tc.budget)
		assert.Equal(t, float64(1), got["dropped"], "the one entry is dropped, counted")
		assert.Equal(t, []any{}, got["documents"])
		if tc.named {
			assert.Equal(t, []any{long}, got["dropped_paths"], "the name fits beside the empty list")
		} else {
			names, _ := got["dropped_paths"].([]any)
			assert.NotContains(t, names, long, "a name that fits only beside no list is left out")
		}
	}
}

// The output schema of memory_get is one for both shapes: the structured content of a single call and
// of a list each validates against it, and the entries are objects of the answer's own keys. The schema
// is derived as addTool derives it at a registration, never read off the tool's variable: a registration
// fills that variable as a side effect, and under -shuffle this test may run before one did.
func TestMemoryGetOutputSchemaServesBothShapes(t *testing.T) {
	_, e := threeNotes(t)
	schema, err := jsonschema.For[getOutput](outputSchemas)
	require.NoError(t, err)
	slimOutput(schema)
	resolved, err := schema.Resolve(nil)
	require.NoError(t, err)
	for name, args := range map[string]string{
		"one document": `{"bundle":"ops","path":"notes/a","inspect":true}`,
		"a list":       `{"bundle":"ops","paths":["notes/a","notes/ghost"],"inspect":true}`,
		"an outline":   `{"bundle":"ops","path":"notes/a","outline":true,"inspect":true}`,
	} {
		raw, err := json.Marshal(e.must(toolMemoryGet, args))
		require.NoError(t, err)
		var value any
		require.NoError(t, json.Unmarshal(raw, &value))
		assert.NoError(t, resolved.Validate(value), "%s: structuredContent validates against the output schema", name)
	}
	properties := schema.Properties
	assert.Contains(t, properties, "documents")
	assert.Contains(t, properties, "dropped")
	assert.Contains(t, properties, "dropped_paths")
	assert.Nil(t, schema.Required, "every key is optional")
	assert.Equal(t, "object", properties["documents"].Items.Type, "an entry is an object of the answer's own keys")
	assert.Contains(t, properties["documents"].Items.Properties, "error")
}

// TestMemoryGetListKeysEveryDocumentItAnswers: the row of a read of several documents carries each document
// the answer holds — the target its first key, the targets every key in the order answered — and no other: an
// entry that stands with an error and one the byte budget dropped are not among them. The sections of one
// document answer one key, the document's; a path named twice is one document; a read of one path answers one
// key; a read that found nothing answers none.
func TestMemoryGetListKeysEveryDocumentItAnswers(t *testing.T) {
	f, e := threeNotes(t)
	last := func() store.JournalEntry {
		page, err := f.svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		require.NotEmpty(t, page.Journal)
		return page.Journal[len(page.Journal)-1]
	}
	key := func(p string) string { return opsBundle + "/" + p }

	// An entry with an error among the documents answered: its document is not among the keys.
	e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/ghost","notes/c"]}`)
	row := last()
	assert.Equal(t, []string{key("notes/a"), key("notes/c")}, row.Targets)
	assert.Equal(t, key("notes/a"), row.Target, "the first document the answer holds")

	// A path named twice is one document, at its first place.
	e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/c","notes/a","notes/c"]}`)
	assert.Equal(t, []string{key("notes/c"), key("notes/a")}, last().Targets)

	// The sections of one document: one key, the document's, whatever the headings asked and though one of them
	// is not in the body.
	f.put(t, opsBundle, "notes/runbook", outlined(strings.Repeat("Check the row counts. ", 4)))
	e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","sections":["Start","Ghost","Deep","Stop"]}`)
	row = last()
	assert.Equal(t, []string{key("notes/runbook")}, row.Targets, "sections of one document answer the document's key alone")
	assert.Equal(t, key("notes/runbook"), row.Target)

	// One path: one key, the target and one target.
	e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b"}`)
	row = last()
	assert.Equal(t, store.JournalAnswered, row.Status)
	assert.Equal(t, key("notes/b"), row.Target)
	assert.Equal(t, []string{key("notes/b")}, row.Targets)

	// Nothing found: none.
	e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/ghost","notes/another-ghost"]}`)
	row = last()
	assert.Equal(t, "", row.Target)
	assert.Empty(t, row.Targets)

	// The byte budget drops an entry: it is not among the keys, and a cut entry that stands is.
	whole := e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"],"inspect":true}`)
	rows := listed(t, whole)
	require.Len(t, rows, 3)
	full := jsonBytes(whole)
	half := len(compact(t, rows[1])) / 2
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: full - len(compact(t, rows[2])) - 1 - half})
	wide := f.endpoint(t, f.plain[tokenReader])
	got := wide.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"]}`)
	assert.Equal(t, float64(1), got["dropped"], "the third entry is dropped")
	require.Len(t, listed(t, got), 2)
	assert.Equal(t, []string{key("notes/a"), key("notes/b")}, last().Targets, "the dropped entry's document is not among the keys")
	assert.Equal(t, key("notes/a"), last().Target)
}

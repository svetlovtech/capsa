package mcp

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/searchshape"
	"github.com/svetlovtech/capsa/internal/store"
)

// nearPrefixesOf reads a tool's answer's `near_prefixes` — nil when the key is absent.
func nearPrefixesOf(t *testing.T, out map[string]any) []store.NearPrefix {
	t.Helper()
	raw, ok := out["near_prefixes"].([]any)
	if !ok {
		return nil
	}
	near := make([]store.NearPrefix, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		require.True(t, ok, "a near prefix is an object: %v", item)
		count, ok := m["count"].(float64)
		require.True(t, ok, "a count is a number: %v", m)
		near = append(near, store.NearPrefix{Prefix: m["prefix"].(string), Count: int(count)})
	}
	return near
}

// mustWithText calls a tool that must succeed and returns its object and the text it was read from — the
// text a client is handed. An absence is asserted on the text: a check on the decoded object sees its
// top-level values alone, and never a row's or a hint's.
func mustWithText(t *testing.T, e *endpoint, tool, args string) (out map[string]any, text string) {
	t.Helper()
	env, text := e.call(tool, args)
	require.False(t, env.Result.IsError, "%s failed: %s", tool, text)
	return mustJSON(t, text), text
}

// TestAWrongPrefixNamesTheNearestPrefixes: memory_search and memory_list, asked for a path prefix no path starts
// with, answer near_prefixes — the folder nearest to it with the concepts under it, at most three — and the answer
// holds nothing of the bundle's content. A prefix a path starts with is read as it was: no hint, on an answer
// with rows and on a search that found nothing under it.
func TestAWrongPrefixNamesTheNearestPrefixes(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\nA private sentence.\n")
	f.put(t, opsBundle, "notes/beacon-old", "---\ntype: Note\ntitle: Beacon, old\n---\nAnother private sentence.\n")
	f.put(t, opsBundle, "runbooks/restore", "---\ntype: How-to\ntitle: Restore\n---\nRestore.\n")
	reader := f.endpoint(t, f.plain[tokenReader])

	for _, tc := range []struct{ tool, args string }{
		{toolMemorySearch, `{"bundle":"ops","query":"beacon","mode":"word","path_prefix":"nots/"}`},
		{toolMemoryList, `{"bundle":"ops","prefix":"nots/"}`},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			out, text := mustWithText(t, reader, tc.tool, tc.args)
			assert.Equal(t, []store.NearPrefix{{Prefix: "notes/", Count: 2}}, nearPrefixesOf(t, out))
			for _, absent := range []string{"A private sentence", "Another private sentence", "Restore.", "runbooks/"} {
				assert.NotContains(t, text, absent, "prefixes and counts alone, and none of a folder unlike the one asked")
			}
		})
	}

	// A prefix a path starts with is read as it was: the rows, and no hint.
	assert.Nil(t, nearPrefixesOf(t, reader.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/"}`)))
	assert.Nil(t, nearPrefixesOf(t, reader.must(toolMemorySearch, `{"bundle":"ops","query":"beacon","mode":"word","path_prefix":"notes/"}`)))
	// A search that finds nothing under a prefix that exists is an empty answer, not a wrong prefix.
	assert.Nil(t, nearPrefixesOf(t, reader.must(toolMemorySearch, `{"bundle":"ops","query":"zzzzzzzz","mode":"word","path_prefix":"notes/"}`)))

	// Several queries in one call take the hint as one query does: asked once, for the prefix every search read,
	// and standing at the answer's top — in no group.
	out, text := mustWithText(t, reader, toolMemorySearch, `{"bundle":"ops","queries":["beacon","restore"],"mode":"word","path_prefix":"nots/"}`)
	assert.Equal(t, []store.NearPrefix{{Prefix: "notes/", Count: 2}}, nearPrefixesOf(t, out))
	assert.Len(t, out["groups"], 2)
	assert.Equal(t, 1, strings.Count(text, `"near_prefixes"`), "the hint stands once: at the answer's top")
	for _, absent := range []string{"A private sentence", "Restore.", "runbooks/"} {
		assert.NotContains(t, text, absent)
	}
	// One query finding a path under the prefix proves it: the other's empty group is no wrong prefix.
	out = reader.must(toolMemorySearch, `{"bundle":"ops","queries":["beacon","zzzzzzzz"],"mode":"word","path_prefix":"notes/"}`)
	assert.Nil(t, nearPrefixesOf(t, out))
	// Without a prefix there is no hint; a search over every bundle names none: no one trie is theirs.
	_, text = mustWithText(t, reader, toolMemoryList, `{"bundle":"ops","prefix":"zzzzzzzz/wwwwwwww"}`)
	assert.NotContains(t, text, "near_prefixes", "a prefix unlike any folder")
	_, text = mustWithText(t, reader, toolMemorySearch, `{"query":"zzzzzzzz","mode":"word","path_prefix":"nots/"}`)
	assert.NotContains(t, text, "near_prefixes", "a search over every bundle")
}

// TestAWrongPrefixIsAskedForAsTheReadTookIt: a search reads its path_prefix as it was given, and the hint is asked
// for that one — `op/` leaves a search empty, and the folder `ops/` is named; normalized to `op` it is a prefix a
// path starts with, and the hint would be lost. A listing normalizes its prefix before it reads, as the hint.
func TestAWrongPrefixIsAskedForAsTheReadTookIt(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "ops/beacon", "---\ntype: Note\ntitle: Beacon\n---\nA note.\n")
	reader := f.endpoint(t, f.plain[tokenReader])

	out, text := mustWithText(t, reader, toolMemorySearch, `{"bundle":"ops","query":"beacon","mode":"word","path_prefix":"op/"}`)
	assert.Empty(t, out["hits"], "no path starts with op/")
	assert.Equal(t, []store.NearPrefix{{Prefix: "ops/", Count: 1}}, nearPrefixesOf(t, out))
	assert.NotContains(t, text, "A note.")
	// To the listing `op/` is `op`, a prefix the path starts with: the row, and no hint.
	out = reader.must(toolMemoryList, `{"bundle":"ops","prefix":"op/"}`)
	assert.Nil(t, nearPrefixesOf(t, out))
	assert.Len(t, out["concepts"], 1, "a listing's prefix is normalized, as its hint is")
}

// TestAWrongPrefixHintsAreFittedToTheBudget: a hint is the answer's last part, and the byte budget holds it as it
// holds rows — whole, from the end, the least similar first; a folder's name is never cut. Under the least budget
// a configuration permits, a folder whose name is six bytes a character as JSON is left out where it does not fit,
// the nearer folder before it stays, and the answer is within the budget — on both tools.
func TestAWrongPrefixHintsAreFittedToTheBudget(t *testing.T) {
	f := newFixture(t)
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 1024, Wake: f.wake})
	// `<` is six bytes a character as JSON, and the name is under the 500 a path allows.
	long := "notesx" + strings.Repeat("<", 200) + "/"
	f.put(t, opsBundle, long+"beacon", "---\ntype: Note\ntitle: Beacon\n---\nA private sentence.\n")
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\nAnother private sentence.\n")
	reader := f.endpoint(t, f.plain[tokenReader])

	for _, tc := range []struct{ tool, args string }{
		{toolMemorySearch, `{"bundle":"ops","query":"beacon","mode":"word","path_prefix":"nots/"}`},
		{toolMemoryList, `{"bundle":"ops","prefix":"nots/"}`},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			out, text := mustWithText(t, reader, tc.tool, tc.args)
			assert.LessOrEqual(t, len(text), 1024, "no answer is over the budget")
			assert.Equal(t, []store.NearPrefix{{Prefix: "notes/", Count: 1}}, nearPrefixesOf(t, out), "the hint that does not fit goes, whole")
			assert.NotContains(t, text, "notesx", "a folder's name is never cut to fit")
			assert.NotContains(t, text, "private sentence")
		})
	}
	// The search says it cut; a listing has no flag of its own.
	_, text := mustWithText(t, reader, toolMemorySearch, `{"bundle":"ops","query":"beacon","mode":"word","path_prefix":"nots/"}`)
	assert.Contains(t, text, `"truncated":true`)
}

// TestAWrongPrefixNamesNoForeignBundle: a token restricted to one bundle, asked for a wrong prefix of another, is
// answered as it was — the bundle is unknown to it, and none of its folders is named; in its own bundle the hint
// names its folders alone.
func TestAWrongPrefixNamesNoForeignBundle(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\nA note.\n")
	f.put(t, "beta", "runbooks/restore", "---\ntype: How-to\ntitle: Restore\n---\nAnother note.\n")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	r := f.endpoint(t, restricted)
	assert.Contains(t, r.fails(toolMemoryList, `{"bundle":"beta","prefix":"nots/"}`), "bundle not found: beta")
	assert.Contains(t, r.fails(toolMemorySearch, `{"bundle":"beta","query":"beacon","mode":"word","path_prefix":"nots/"}`), "bundle not found: beta")
	assert.Contains(t, r.fails(toolMemorySearch, `{"bundle":"beta","queries":["beacon"],"mode":"word","path_prefix":"nots/"}`), "bundle not found: beta")
	assert.Equal(t, []store.NearPrefix{{Prefix: "notes/", Count: 1}}, nearPrefixesOf(t, r.must(toolMemoryList, `{"bundle":"ops","prefix":"nots/"}`)))
	_, text := mustWithText(t, r, toolMemoryList, `{"bundle":"ops","prefix":"nots/"}`)
	assert.NotContains(t, text, "runbooks/", "a folder of the bundle the token may not read is never named")
	assert.NotContains(t, text, "Another note.")
}

// TestFitSearchFitsTheNearPrefixes: the fitter's hints go whole from the end, the first to go the last of the
// answer's order, and with no hit to shorten or drop the answer is within the budget once they have: two long
// folders stay where three do not, none where the first alone is over, and `truncated` says it in both — in an
// answer of one query and in one of several.
func TestFitSearchFitsTheNearPrefixes(t *testing.T) {
	hints := func(n int) []store.NearPrefix {
		near := make([]store.NearPrefix, 0, n)
		for _, folder := range []string{"notes/", "runbooks/", "facts/"}[:n] {
			near = append(near, store.NearPrefix{Prefix: folder + strings.Repeat("<", 65), Count: 1})
		}
		return near
	}
	s := New(nil, &Options{MaxResultBytes: 1024})

	three := &searchOutput{NearPrefixes: hints(3)}
	assert.False(t, s.fits(three), "three long folders are over the budget")
	s.fitSearch(three)
	assert.True(t, three.Truncated)
	assert.Equal(t, hints(2), three.NearPrefixes, "the longest row of hints that fits: the nearest stay")
	assert.Zero(t, three.HitsDropped, "no hit went: there was none")

	// The least budget a configuration permits cannot hold a folder of 200 characters six bytes each.
	over := &searchOutput{NearPrefixes: []store.NearPrefix{{Prefix: "notes" + strings.Repeat("<", 200) + "/", Count: 1}}}
	s.fitSearch(over)
	assert.True(t, s.fits(over))
	assert.Empty(t, over.NearPrefixes)
	assert.True(t, over.Truncated)

	// Within the budget, nothing is touched.
	whole := &searchOutput{NearPrefixes: []store.NearPrefix{{Prefix: "notes/", Count: 2}}}
	s.fitSearch(whole)
	assert.False(t, whole.Truncated)
	assert.Len(t, whole.NearPrefixes, 1)

	// An answer of several queries is fitted the same way: the hints go first, and no group loses a hit for one.
	groups := func() []searchshape.Group {
		return []searchshape.Group{{Query: "one", Mode: "fts", Hits: []hitView{}}, {Query: "two", Mode: "fts", Hits: []hitView{}}}
	}
	want := &searchOutput{Hits: []hitView{}, NearPrefixes: hints(2), Truncated: true, Groups: groups()}
	out := &searchOutput{Hits: []hitView{}, NearPrefixes: hints(3), Groups: groups()}
	New(nil, &Options{MaxResultBytes: jsonBytes(want)}).fitGroups(out)
	assert.Equal(t, want, out, "the longest row of hints that fits, the groups as they came")
}

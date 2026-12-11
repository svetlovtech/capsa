package mcp

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hitPathsOf is the paths of a search's answer, in the order the search ranked them.
func hitPathsOf(t *testing.T, out map[string]any) []string {
	t.Helper()
	hits, ok := out["hits"].([]any)
	require.True(t, ok, "the answer carries hits: %v", out)
	paths := make([]string, 0, len(hits))
	for _, h := range hits {
		m, ok := h.(map[string]any)
		require.True(t, ok)
		path, ok := m["path"].(string)
		require.True(t, ok)
		paths = append(paths, path)
	}
	return paths
}

// The search's new filters are the tool's own: where keeps the concepts whose frontmatter carries a key with a
// value — a list, its JSON text too, is a scalar's never —, tags_match all asks every tag, the updated range keeps what was last
// written since a cut. What cannot be read is refused with its parameter's name and never the text: an unknown
// tags_match, an unreadable bound, a where past its bounds.
func TestSearchTakesWhereTagsMatchAndTheUpdatedRange(t *testing.T) {
	f := newFixture(t)
	f.put(t, "kb", "notes/one", "---\ntype: Note\ntitle: Port one\n---\nреестр порта один\n")
	f.put(t, "kb", "notes/two", "---\ntype: Note\ntitle: Port two\ntags: [alpha, beta]\n---\nреестр порта два\n")
	f.put(t, "kb", "notes/three", "---\ntype: Note\ntitle: Port three\ntags: [alpha]\n---\nреестр порта три\n")
	f.put(t, "kb", "notes/four", "---\ntype: Note\ntitle: Port four\nowner: alice\n---\nреестр порта четыре\n")
	f.put(t, "kb", "notes/five", "---\ntype: Note\ntitle: Port five\nowner: bob\n---\nреестр порта пять\n")
	e := f.endpoint(t, f.plain[tokenWriter])
	search := func(extra string) map[string]any {
		return e.must(toolMemorySearch, `{"query":"реестр порта","bundle":"kb"`+extra+`}`)
	}
	paths := func(extra string) []string { return hitPathsOf(t, search(extra)) }
	every := []string{"notes/one", "notes/two", "notes/three", "notes/four", "notes/five"}

	assert.ElementsMatch(t, every, paths(""), "no filter: the five")
	assert.Equal(t, []string{"notes/two"}, paths(`,"where":{"title":"Port two"}`), "where keeps the key's carriers")
	assert.Empty(t, paths(`,"where":{"tags":"alpha"}`), "a list is not a scalar: it never equals")
	// A free key is read in the frontmatter a write stored — never in the row's own data — and a list's JSON text
	// is not a scalar either.
	assert.Equal(t, []string{"notes/four"}, paths(`,"where":{"owner":"alice"}`), "a free key: its carrier alone")
	assert.Equal(t, []string{"notes/four"}, paths(`,"where":{"owner":"alice","title":"Port four"}`), "every key named must match")
	assert.Empty(t, paths(`,"where":{"tags":"[\"alpha\"]"}`), "a list's JSON text is not a scalar: it never equals")
	assert.Empty(t, paths(`,"where":{"title":"port two"}`), "compared as text: the case is the text's")
	assert.ElementsMatch(t, []string{"notes/two", "notes/three"}, paths(`,"tags":["alpha","beta"]`), "any: the default")
	assert.Equal(t, []string{"notes/two"}, paths(`,"tags":["alpha","beta"],"tags_match":"all"`))
	assert.Equal(t, []string{"notes/two"}, paths(`,"tags":["alpha"],"where":{"title":"Port two"}`), "the filters narrow together")

	// The refusals name the parameter, never the text.
	assert.Contains(t, e.fails(toolMemorySearch, `{"query":"реестр порта","tags_match":"nope"}`), "tags_match")
	assert.Contains(t, e.fails(toolMemorySearch, `{"query":"реестр порта","updated_after":"yesterday"}`), "updated_after")
	assert.Contains(t, e.fails(toolMemorySearch, `{"query":"реестр порта","updated_before":""}`), "updated_before")

	// A where past the schema's bounds is refused before the tool, and the refusal carries no text of the
	// call. Seventeen keys is the schema's to refuse, in its own words: the path and the bound.
	manyWhere := map[string]string{}
	for i := range maxWhereKeys + 1 {
		manyWhere["k"+strconv.Itoa(i)] = "v"
	}
	for _, tc := range []struct {
		tool string
		in   map[string]any
	}{
		{toolMemorySearch, map[string]any{"query": "реестр порта", "where": manyWhere}},
		{toolMemoryList, map[string]any{"bundle": "kb", "where": manyWhere}},
	} {
		args, err := json.Marshal(tc.in)
		require.NoError(t, err)
		refused := e.fails(tc.tool, string(args))
		assert.Contains(t, refused, "/properties/where", tc.tool)
		assert.Contains(t, refused, "maxProperties", tc.tool)
		assert.NotContains(t, refused, "реестр порта", "a refusal echoes no text of the call")
	}
	// A value over the bound is refused before the SDK reads the call — the SDK's own refusal quotes the
	// value whole. The answer names where, the length and the bound, and no letter of the value.
	for _, tc := range []struct {
		tool string
		in   map[string]any
	}{
		{toolMemorySearch, map[string]any{"query": "реестр порта"}},
		{toolMemoryList, map[string]any{"bundle": "kb"}},
	} {
		over := marker + strings.Repeat("a", maxWhereValue)
		tc.in["where"] = map[string]string{"title": over}
		args, err := json.Marshal(tc.in)
		require.NoError(t, err)
		refused := e.fails(tc.tool, string(args))
		assert.Contains(t, refused, "where: a value of "+strconv.Itoa(len(over))+" characters, at most "+strconv.Itoa(maxWhereValue), tc.tool)
		assert.NotContains(t, refused, marker, tc.tool+": the length, never the value")
	}
	// The bound is in characters, as the schema counts a string: a value of 256 Cyrillic letters (512 bytes) is
	// within it, and one letter over it is refused as 257 — never as bytes.
	wide := strings.Repeat("я", maxWhereValue)
	assert.Empty(t, paths(`,"where":{"owner":"`+wide+`"}`), "a value at the bound is searched with")
	refused := e.fails(toolMemorySearch, `{"query":"реестр порта","bundle":"kb","where":{"owner":"`+wide+`я"}}`)
	assert.Contains(t, refused, "where: a value of "+strconv.Itoa(maxWhereValue+1)+" characters, at most "+strconv.Itoa(maxWhereValue))
	// A key's length the schema does not name: the tool refuses it by its own word — in characters too.
	assert.Empty(t, paths(`,"where":{"`+wide+`":"v"}`), "a key at the bound is searched with")
	refused = e.fails(toolMemorySearch, `{"query":"реестр порта","bundle":"kb","where":{"`+wide+`я":"v"}}`)
	assert.Contains(t, refused, "where: a key and a value are at most "+strconv.Itoa(maxWhereValue)+" characters")

	// The updated range: what was last written since the cut alone. The two sleeps only widen the gaps a
	// slow machine keeps.
	time.Sleep(3 * time.Millisecond)
	cut := time.Now().UTC().Truncate(time.Millisecond)
	time.Sleep(2 * time.Millisecond)
	f.put(t, "kb", "notes/later", "---\ntype: Note\ntitle: Port later\n---\nреестр порта позже\n")
	cutText := cut.Format(time.RFC3339Nano)
	assert.Equal(t, []string{"notes/later"}, paths(`,"updated_after":"`+cutText+`"`))
	assert.ElementsMatch(t, every, paths(`,"updated_before":"`+cutText+`"`))
	assert.Equal(t, []string{"notes/later"}, paths(`,"updated_after":"`+cutText+`","updated_before":"2999-01-01"`))
}

// A listing's cursor is bound to its where: one answered for a where and sent with another — or with none — is
// refused as a cursor of another listing is, and omitted and an empty object are one where.
func TestListCursorIsBoundToItsWhere(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct{ path, owner string }{{"notes/one", "alice"}, {"notes/two", "bob"}, {"notes/three", "alice"}} {
		f.put(t, "kb", c.path, "---\ntype: Note\ntitle: "+c.path+"\nowner: "+c.owner+"\n---\nзапись "+c.path+"\n")
	}
	e := f.endpoint(t, f.plain[tokenWriter])
	pathsOf := func(out map[string]any) []string {
		rows, ok := out["concepts"].([]any)
		require.True(t, ok, "the answer carries concepts: %v", out)
		paths := make([]string, 0, len(rows))
		for _, r := range rows {
			m, ok := r.(map[string]any)
			require.True(t, ok)
			path, ok := m["path"].(string)
			require.True(t, ok)
			paths = append(paths, path)
		}
		return paths
	}
	next := func(out map[string]any) string {
		cursor, _ := out["next_cursor"].(string)
		return cursor
	}
	withOwner := `"bundle":"kb","limit":1,"where":{"owner":"alice"}`
	first := e.must(toolMemoryList, `{`+withOwner+`}`)
	require.NotEmpty(t, next(first), "more rows of the where follow")
	second := e.must(toolMemoryList, `{`+withOwner+`,"cursor":"`+next(first)+`"}`)
	assert.Equal(t, []string{"notes/three"}, pathsOf(second))
	assert.Empty(t, next(second), "the where's last row")

	for _, args := range []string{`"bundle":"kb","limit":1,"where":{"owner":"bob"}`, `"bundle":"kb","limit":1`} {
		assert.Contains(t, e.fails(toolMemoryList, `{`+args+`,"cursor":"`+next(first)+`"}`), "another listing", args)
	}

	plain := e.must(toolMemoryList, `{"bundle":"kb","limit":1}`)
	empty := e.must(toolMemoryList, `{"bundle":"kb","limit":1,"where":{},"cursor":"`+next(plain)+`"}`)
	assert.Equal(t, []string{"notes/three"}, pathsOf(empty), "omitted and an empty object are one where: the page after notes/one is notes/three, the keys in order")
}

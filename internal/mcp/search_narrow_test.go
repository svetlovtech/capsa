package mcp

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The three that narrow memory_search alone: the excluded paths, the source — a `sources` entry whose
// `resource` starts with it — and the generated range, the document's own date as its frontmatter carries it.
// What is past a bound is refused naming the parameter, never the text.
func TestSearchExcludesPathsKeepsASourceAndReadsTheDocumentsDate(t *testing.T) {
	f := newFixture(t)
	f.put(t, "kb", "notes/one", "---\ntype: Note\ntitle: Port one\n---\nреестр порта один\n")
	f.put(t, "kb", "archive/two", "---\ntype: Note\ntitle: Port two\nsources:\n  - resource: https://example.org/two\n---\nреестр порта два\n")
	f.put(t, "kb", "archive/three", "---\ntype: Note\ntitle: Port three\nsources:\n  - resource: repo://kb/three\n    id: three\n  - resource: https://git.example/p\ngenerated:\n  by: ann\n  at: 2026-02-02T03:04:05Z\n---\nреестр порта три\n")
	f.put(t, "kb", "runbooks/four", "---\ntype: Note\ntitle: Port four\ngenerated:\n  by: ann\n  at: 2026-03-02T03:04:05Z\n---\nреестр порта четыре\n")
	e := f.endpoint(t, f.plain[tokenWriter])
	search := func(extra string) map[string]any {
		return e.must(toolMemorySearch, `{"query":"реестр порта","bundle":"kb"`+extra+`}`)
	}
	paths := func(extra string) []string { return hitPathsOf(t, search(extra)) }
	every := []string{"notes/one", "archive/two", "archive/three", "runbooks/four"}

	assert.ElementsMatch(t, every, paths(""), "the three absent: every concept")

	// An excluded path prefix takes the concepts under it out; several take more; with path_prefix both hold.
	assert.ElementsMatch(t, []string{"notes/one", "runbooks/four"}, paths(`,"exclude_path_prefixes":["archive/"]`), "one excluded prefix")
	assert.ElementsMatch(t, []string{"notes/one"}, paths(`,"exclude_path_prefixes":["archive/","runbooks/"]`), "several")
	assert.Equal(t, []string{"archive/three"}, paths(`,"path_prefix":"archive/","exclude_path_prefixes":["archive/tw"]`), "inside the one, outside the other")
	assert.Empty(t, paths(`,"exclude_path_prefixes":["notes/","archive/","runbooks/"]`), "every path excluded")

	// A source by an exact resource and by a prefix of one; one of two entries; no entry is outside.
	assert.Equal(t, []string{"archive/two"}, paths(`,"source":"https://example.org/two"`), "an exact resource")
	assert.Equal(t, []string{"archive/two"}, paths(`,"source":"https://example.org/"`), "a prefix of one")
	assert.Equal(t, []string{"archive/three"}, paths(`,"source":"https://git.example/"`), "one of two entries")
	assert.Empty(t, paths(`,"source":"ftp://"`), "no entry is outside")

	// The document's own date: inside the range, at each bound, and outside on each side; a concept without
	// the stamp is outside whenever a side is named.
	assert.ElementsMatch(t, []string{"archive/three", "runbooks/four"}, paths(`,"generated_after":"2026-02-02T03:04:05Z"`), "at or after: the bound is kept")
	assert.Equal(t, []string{"archive/three"}, paths(`,"generated_before":"2026-02-02T03:04:05Z"`), "at or before: the bound is kept")
	assert.Empty(t, paths(`,"generated_after":"2026-02-03","generated_before":"2026-03-01"`), "between the two stamps: nothing")
	assert.Equal(t, []string{"runbooks/four"}, paths(`,"generated_after":"2026-03-02"`), "a full date is its midnight UTC")

	// The three narrow together.
	// A concept without the stamp is outside once a side is named.
	assert.Equal(t, []string{"archive/three"}, paths(`,"exclude_path_prefixes":["runbooks/"],"source":"https://","generated_after":"2026-01-01"`))

	// The refusals name the parameter, never the text: a bound that is neither shape, an empty one.
	assert.Contains(t, e.fails(toolMemorySearch, `{"query":"реестр порта","generated_after":"yesterday"}`), "generated_after")
	assert.Contains(t, e.fails(toolMemorySearch, `{"query":"реестр порта","generated_before":""}`), "generated_before")
	// A source past its bound is refused before the SDK reads the call, with the length and the bound and no
	// letter of the value — the SDK's own refusal quotes it whole.
	over := marker + strings.Repeat("a", maxWhereValue)
	refused := e.fails(toolMemorySearch, `{"query":"реестр порта","source":"`+over+`"}`)
	assert.Equal(t, "Error: "+toolMemorySearch+": source: "+strconv.Itoa(len(over))+" characters, at most "+strconv.Itoa(maxWhereValue), refused)
	assert.NotContains(t, refused, marker)
	assert.Empty(t, paths(`,"source":"`+strings.Repeat("f", maxWhereValue)+`"`), "a source at the bound is searched with")
	// Seventeen exclusions is the schema's to refuse, in its own words, and an exclusion past its bound is
	// refused too — never searched with.
	many := make([]string, maxWhereKeys+1)
	for i := range many {
		many[i] = "notes/"
	}
	args, err := json.Marshal(map[string]any{"query": "реестр порта", "exclude_path_prefixes": many})
	require.NoError(t, err)
	refused = e.fails(toolMemorySearch, string(args))
	assert.Contains(t, refused, "/properties/exclude_path_prefixes")
	assert.Contains(t, refused, "maxItems")
	assert.NotContains(t, refused, "реестр порта", "a refusal echoes no text of the call")
	args, err = json.Marshal(map[string]any{"query": "реестр порта", "exclude_path_prefixes": []string{"notes/", over}})
	require.NoError(t, err)
	refused = e.fails(toolMemorySearch, string(args))
	assert.Contains(t, refused, "exclude_path_prefixes", "an exclusion past its bound is refused")
	// An exclusion at the bound excludes nothing under these paths: every concept stays.
	assert.ElementsMatch(t, every, paths(`,"exclude_path_prefixes":["`+strings.Repeat("f", maxWhereValue)+`"]`), "an exclusion at the bound is searched with")
}

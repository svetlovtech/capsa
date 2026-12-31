package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
			out := reader.must(tc.tool, tc.args)
			assert.Equal(t, []store.NearPrefix{{Prefix: "notes/", Count: 2}}, nearPrefixesOf(t, out))
			for _, absent := range []string{"A private sentence", "Another private sentence", "Restore.", "runbooks/"} {
				assert.NotContains(t, out, absent, "prefixes and counts alone, and none of a folder unlike the one asked")
			}
		})
	}

	// A prefix a path starts with is read as it was: the rows, and no hint.
	assert.Nil(t, nearPrefixesOf(t, reader.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/"}`)))
	assert.Nil(t, nearPrefixesOf(t, reader.must(toolMemorySearch, `{"bundle":"ops","query":"beacon","mode":"word","path_prefix":"notes/"}`)))
	// A search that finds nothing under a prefix that exists is an empty answer, not a wrong prefix.
	assert.Nil(t, nearPrefixesOf(t, reader.must(toolMemorySearch, `{"bundle":"ops","query":"zzzzzzzz","mode":"word","path_prefix":"notes/"}`)))
	// Without a prefix there is no hint; a search over every bundle names none: no one trie is theirs.
	assert.Nil(t, nearPrefixesOf(t, reader.must(toolMemoryList, `{"bundle":"ops","prefix":"zzzzzzzz/wwwwwwww"}`)), "a prefix unlike any folder")
	assert.Nil(t, nearPrefixesOf(t, reader.must(toolMemorySearch, `{"query":"zzzzzzzz","mode":"word","path_prefix":"nots/"}`)))
	assert.NotContains(t, reader.must(toolMemoryList, `{"bundle":"ops","prefix":"zzzzzzzz/wwwwwwww"}`), "near_prefixes")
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
	assert.Equal(t, []store.NearPrefix{{Prefix: "notes/", Count: 1}}, nearPrefixesOf(t, r.must(toolMemoryList, `{"bundle":"ops","prefix":"nots/"}`)))
	assert.NotContains(t, r.must(toolMemoryList, `{"bundle":"ops","prefix":"nots/"}`), "runbooks/", "a folder of the bundle the token may not read is never named")
}

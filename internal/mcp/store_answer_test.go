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

// memory_store's answer names a bundle the write made, and every link of the content that leads nowhere.

// storeArgs is memory_store's single shape as the tests write it by hand.
func storeArgs(t *testing.T, bundle, path, content string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"bundle": bundle, "path": path, "content": content})
	require.NoError(t, err)
	return string(raw)
}

// A store into a bundle that does not exist, by a token without a restriction, makes the bundle and says so — the
// first write alone: the next finds the bundle standing. A token restricted to its bundles is refused as before.
func TestStoreAnswerNamesABundleItMade(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	a := e.must(putTool.Name, storeArgs(t, "made-by-the-write", "first/a", noteFile("First", "Made.")))
	assert.Equal(t, "made-by-the-write", a["bundle"])
	assert.Equal(t, true, a["bundle_created"], "the write made the bundle")
	b := e.must(putTool.Name, storeArgs(t, "made-by-the-write", "first/b", noteFile("Second", "Standing.")))
	_, named := b["bundle_created"]
	assert.False(t, named, "the bundle stood: nothing is said of it")

	plain, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "restricted", []string{store.ScopeRead, store.ScopeWrite}, []string{"made-by-the-write"})
	require.NoError(t, err)
	text := f.endpoint(t, plain).fails(putTool.Name, storeArgs(t, "not-its-bundle", "first/a", noteFile("First", "Refused.")))
	assert.Contains(t, text, "bundle not found: not-its-bundle", "the refusal of a token restricted to its bundles")
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"not-its-bundle","path":"first/a"}`), "bundle not found", "no bundle was made")
}

// A link of the content to a path that is not stored is named in the answer, once, as its bundle path; a link whose
// target stands and a URL are not. The write is stored, and nothing warns.
func TestStoreAnswerNamesTheLinksThatLeadNowhere(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	e.must(putTool.Name, singleArgs(t, "target/stands", noteFile("Stands", "There.")))
	a := e.must(putTool.Name, singleArgs(t, "source/a", noteFile("A", "[stands](/target/stands) [nowhere](/target/missing) [site](https://example.com)")))
	assert.Equal(t, []any{"target/missing"}, a["dangling_links"])
	assert.NotContains(t, a, "warning", "a missing target is never a warning")
	assert.Equal(t, 1, versionOf(t, e, "source/a"), "the write is stored")
	b := e.must(putTool.Name, singleArgs(t, "source/b", noteFile("B", "[stands](/target/stands.md#part) [twice](/target/missing#one) [thrice](../target/missing.md)")))
	assert.Equal(t, []any{"target/missing"}, b["dangling_links"], "each path once, in the order of the file")
	c := e.must(putTool.Name, singleArgs(t, "source/c", noteFile("C", "[stands](/target/stands)")))
	_, named := c["dangling_links"]
	assert.False(t, named, "every link resolves: nothing is said")
	// The lint of a write counts errors and warnings; an info of a missing target is no refusal and no count.
	assert.NotContains(t, c, "lint")
}

// A list answers both keys on each of its items, as a single write does.
func TestStoreListAnswerNamesTheBundleItMadeOnEachItem(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	raw, err := json.Marshal(map[string]any{"bundle": "made-by-a-list", "items": []listItem{
		{"list/a", noteFile("A", "[list](/list/b) [gone](/list/gone)"), nil},
		{"list/b", noteFile("B", "text"), nil},
	}})
	require.NoError(t, err)
	a, _ := storeList(t, e, string(raw))
	require.Len(t, a.Stored, 2)
	for i := range a.Stored {
		assert.Equal(t, true, a.Stored[i]["bundle_created"], "item %d", i)
	}
	assert.Equal(t, []any{"list/gone"}, a.Stored[0]["dangling_links"], "a link to an item of the list leads somewhere: the list stands")
	_, named := a.Stored[1]["dangling_links"]
	assert.False(t, named)
}

// A file with more links nowhere than the budget holds: the single shape's answer keeps the first of its paths —
// the longest prefix whose answer fits, in the order of the file — and truncated says that paths went, so the
// ones kept are never read as the whole. The write is stored, and the answer is within the budget.
func TestStoreSingleAnswerFitsTheLinksThatLeadNowhere(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	var body strings.Builder
	paths := make([]any, 0, 200)
	for i := range 200 {
		paths = append(paths, fmt.Sprintf("nowhere/%03d", i))
		fmt.Fprintf(&body, "[one](/nowhere/%03d) ", i)
	}
	args := singleArgs(t, "source/many", noteFile("Many", body.String()))
	whole, _ := e.call(putTool.Name, args)
	require.False(t, whole.Result.IsError, "memory_store failed: %s", whole.Result.Content)
	w := mustJSON(t, string(whole.Result.StructuredContent))
	assert.Equal(t, paths, w["dangling_links"], "under the default budget every path is named")
	_, named := w["truncated"]
	assert.False(t, named, "nothing was cut")

	const budget = 2048
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget, Wake: f.wake})
	sized := f.endpoint(t, f.plain[tokenWriter])
	cut, _ := sized.call(putTool.Name, args)
	require.False(t, cut.Result.IsError, "memory_store failed: %s", cut.Result.Content)
	assert.LessOrEqual(t, len(cut.Result.StructuredContent), budget, "the answer is within the budget")
	a := mustJSON(t, string(cut.Result.StructuredContent))
	kept, _ := a["dangling_links"].([]any)
	require.NotEmpty(t, kept, "the first paths are kept")
	assert.Equal(t, paths[:len(kept)], kept, "in the order of the file")
	assert.Less(t, len(kept), len(paths), "and not all of them")
	assert.Equal(t, true, a["truncated"], "the cut is said")
	assert.Equal(t, 1, versionOf(t, e, "source/many"), "the write is stored")
}

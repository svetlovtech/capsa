package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// cards stores a folder of small concepts — count cards under notes/, a's body longer than b's and c's,
// and one document outside the folder — and gives the reader's endpoint over them.
func cards(t *testing.T, count int) (*fixture, *endpoint) {
	t.Helper()
	f := newFixture(t)
	for i := range count {
		name := fmt.Sprintf("card%02d", i)
		text := strings.Repeat("Lorem ipsum dolor sit amet. ", 1+i%4)
		f.put(t, opsBundle, "notes/"+name, "---\ntype: Note\ntitle: "+name+"\n---\n# "+name+"\n\n"+text)
	}
	f.put(t, opsBundle, "outside", "---\ntype: Note\ntitle: Outside\n---\n# Outside\n\nNot under the prefix.")
	return f, f.endpoint(t, f.plain[tokenReader])
}

// folderPaths is the paths of a page's documents, in their order.
func folderPaths(t *testing.T, page map[string]any) []string {
	t.Helper()
	rows := listed(t, page)
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		p, ok := row["path"].(string)
		require.True(t, ok, "an entry carries its path: %v", row)
		out = append(out, p)
	}
	return out
}

// folder reads a folder page by page until has_more stands false: every path answered, once, in the
// order of the pages; the cursors the pages handed on.
func folder(t *testing.T, e *endpoint, args string) ([]string, []string) {
	t.Helper()
	var paths, cursors []string
	var pages []map[string]any
	for range 20 {
		got := e.must(toolMemoryGet, args)
		pages = append(pages, got)
		paths = append(paths, folderPaths(t, got)...)
		more, _ := got["has_more"].(bool)
		next, _ := got["next_cursor"].(string)
		if !more {
			assert.Empty(t, next, "a last page carries no cursor")
			return paths, cursors
		}
		require.NotEmpty(t, next, "a page that goes on carries a cursor")
		cursors = append(cursors, next)
		args = strings.Replace(args, `"bundle":"ops"`, `"bundle":"ops","cursor":`+fmt.Sprintf("%q", next), 1)
	}
	t.Fatal("the folder never ended")
	return nil, nil
}

// memory_get with a prefix reads a folder in path order, every path once: a page holds as many whole
// files as the budget holds, has_more and next_cursor say it goes on, and the cursor's page starts after
// the last path answered. A prefix with nothing under it answers an empty page and no cursor.
func TestMemoryGetReadsAFolder(t *testing.T) {
	_, e := cards(t, 40)
	paths, cursors := folder(t, e, `{"bundle":"ops","prefix":"notes/"}`)
	want := make([]string, 0, 40)
	for i := range 40 {
		want = append(want, fmt.Sprintf("notes/card%02d", i))
	}
	assert.Equal(t, want, paths, "every path once, in path order")
	if len(cursors) > 0 {
		// The first page alone: its paths, its has_more, and that no path of it stands twice.
		first := e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/"}`)
		assert.True(t, first["has_more"].(bool))
		assert.Equal(t, cursors[0], first["next_cursor"])
		assert.Equal(t, paths[:len(folderPaths(t, first))], folderPaths(t, first))
	}
	// Nothing under the prefix: an empty documents and neither key.
	empty := e.must(toolMemoryGet, `{"bundle":"ops","prefix":"nothing/"}`)
	rows, ok := empty["documents"].([]any)
	require.True(t, ok, "an empty prefix answers documents: %v", empty)
	assert.Empty(t, rows)
	assert.NotContains(t, empty, "next_cursor")
	assert.NotContains(t, empty, "has_more")
}

// A cursor is bound to its listing: one sent with another prefix, another value of include_deprecated,
// without a prefix, or to memory_list's listing of the same prefix is refused, not read as this
// listing's.
func TestMemoryGetFolderCursorIsBoundToItsListing(t *testing.T) {
	_, e := cards(t, 300)
	page := e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/"}`)
	cursor, _ := page["next_cursor"].(string)
	require.NotEmpty(t, cursor)
	quoted := fmt.Sprintf("%q", cursor)
	for _, args := range []string{
		`{"bundle":"ops","prefix":"notes/card01","cursor":` + quoted + `}`,
		`{"bundle":"ops","prefix":"notes/","include_deprecated":true,"cursor":` + quoted + `}`,
		`{"bundle":"ops","prefix":"other/","cursor":` + quoted + `}`,
	} {
		assert.Contains(t, e.fails(toolMemoryGet, args), "the cursor belongs to another listing", args)
	}
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"ops","cursor":`+quoted+`}`), "cursor continues the page a prefix answered")
	// A cursor made by a prefix answers nothing to memory_list's listing of the same prefix.
	assert.Contains(t, e.fails(toolMemoryList, `{"bundle":"ops","prefix":"notes/","cursor":`+quoted+`}`), "the cursor belongs to another listing")
}

// The token's restriction by base holds on a folder as on every read: a bundle outside the token's list
// answers as an unknown one, and the cursor of a refused bundle is refused alike.
func TestMemoryGetFolderHoldsTheBundleRestriction(t *testing.T) {
	f, _ := cards(t, 3)
	f.put(t, "beta", "notes/b", "---\ntype: Note\ntitle: B\n---\n# B\n\nAnother base.")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	e := f.endpoint(t, restricted)
	paths, _ := folder(t, e, `{"bundle":"ops","prefix":"notes/"}`)
	assert.Equal(t, []string{"notes/card00", "notes/card01", "notes/card02"}, paths)
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"beta","prefix":"notes/"}`), "memory_whoami lists the bundles")
	page := e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/","include_deprecated":true}`)
	next, _ := page["next_cursor"].(string)
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"beta","prefix":"notes/","include_deprecated":true,"cursor":`+fmt.Sprintf("%q", next)+`}`), "memory_whoami lists the bundles")
}

// The arguments a prefix takes are the batch's: those of one document are refused before any read.
func TestMemoryGetFolderRefusesTheWindowOfOneDocument(t *testing.T) {
	_, e := cards(t, 3)
	for field, text := range map[string]string{
		`"path":"notes/card00"`:  "prefix stands for path and paths",
		`"paths":["notes/a"]`:    "prefix stands for path and paths",
		`"items":[{"path":"a"}]`: "prefix stands for path and paths",
		`"section":"Plan"`:       "prefix answers whole files",
		`"near":true`:            "prefix answers whole files",
		`"outline":true`:         "prefix answers whole files",
		`"version":1`:            "prefix answers whole files",
		`"offset":1`:             "prefix answers whole files",
		`"limit":1`:              "prefix answers whole files",
	} {
		assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"ops","prefix":"notes/",`+field+`}`), text, field)
	}
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"ops","prefix":" "}`), "prefix is a path prefix")
	// frontmatter, keys and inspect are a list's: answered as on paths.
	thin := e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/","frontmatter":false,"inspect":true}`)
	for _, row := range listed(t, thin) {
		assert.NotContains(t, row, "type")
		assert.NotContains(t, row, "description")
	}
}

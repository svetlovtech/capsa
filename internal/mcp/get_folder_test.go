package mcp

import (
	"fmt"
	"slices"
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
	e := f.endpoint(t, f.plain[tokenReader])
	return f, e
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
func folder(t *testing.T, e *endpoint, args string) (paths, cursors []string) {
	t.Helper()
	for range 20 {
		got := e.must(toolMemoryGet, args)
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

// A write between two pages behaves as docs/mcp.md §5 says: the cursor names the last path a page
// answered and the page that goes on starts after it — a path written before that place is not seen, one
// written after it is, in its place in the path order; read from the start, both are.
func TestMemoryGetFolderWriteBetweenPages(t *testing.T) {
	f, e := cards(t, 300)
	first := e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/"}`)
	next, _ := first["next_cursor"].(string)
	require.NotEmpty(t, next, "a folder of 300 cards goes on")
	paths := folderPaths(t, first)
	last := paths[len(paths)-1]
	before, after := "notes/aaa", last+"x" // before the cursor's place, and between it and the page's first path
	f.put(t, opsBundle, before, "---\ntype: Note\ntitle: Aaa\n---\n# Aaa\n\nWritten before the cursor's place.\n")
	f.put(t, opsBundle, after, "---\ntype: Note\ntitle: After\n---\n# After\n\nWritten after the cursor's place.\n")
	second := e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/","cursor":`+fmt.Sprintf("%q", next)+`}`)
	got := folderPaths(t, second)
	assert.NotContains(t, got, before, "a path written before the cursor's place is not seen")
	assert.Equal(t, after, got[0], "a path written after the cursor's place is answered first")
	assert.True(t, slices.IsSorted(got), "the page stays in path order")
	// Nothing before the cursor's place stands in the page that goes on, and nothing is answered twice.
	kept := folderPaths(t, e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/"}`))
	for _, p := range got {
		assert.NotContains(t, kept, p, "no path twice")
	}
	// From the start the write before the cursor's place is the folder's first file.
	fresh := folderPaths(t, e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/"}`))
	assert.Equal(t, before, fresh[0])
}

// The byte budget holds a folder's page: a file the page cannot hold whole is cut as one call cuts it —
// a window with truncated and next_offset — the page ends after it, has_more stands and the cursor names
// that path, so the page that goes on starts after it; the rest of the file is read with path and offset.
// The page is within the budget.
func TestMemoryGetFolderUnderTheBudget(t *testing.T) {
	f := newFixture(t)
	small := "---\ntype: Note\ntitle: Small\n---\n# Small\n\nA small file.\n"
	f.put(t, opsBundle, "notes/a", small)
	f.put(t, opsBundle, "notes/huge", "---\ntype: Note\ntitle: Huge\n---\n# Huge\n\n"+strings.Repeat("Lorem ipsum dolor sit amet. ", 1500))
	f.put(t, opsBundle, "notes/zlast", small)
	e := f.endpoint(t, f.plain[tokenReader])
	page := e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/"}`)
	rows := listed(t, page)
	require.Len(t, rows, 2, "the page ends after the file it cut: %v", folderPaths(t, page))
	assert.Equal(t, "notes/a", rows[0]["path"])
	assert.Equal(t, false, rows[0]["truncated"], "a file that fits whole stands whole")
	huge := rows[1]
	assert.Equal(t, "notes/huge", huge["path"])
	assert.Equal(t, true, huge["truncated"], "the file over the room is a window")
	offset, ok := huge["next_offset"].(float64)
	require.True(t, ok, "the window says where the file goes on: %v", huge)
	assert.Greater(t, offset, float64(0))
	assert.LessOrEqual(t, len(compact(t, page)), f.srv.opts.MaxResultBytes, "the page is within the byte budget")
	assert.Equal(t, true, page["has_more"], "a file stands after the cut one")
	next, _ := page["next_cursor"].(string)
	require.NotEmpty(t, next, "the cursor names the path of the cut file")
	// The rest of the file is read as one call reads it.
	rest := e.must(toolMemoryGet, fmt.Sprintf(`{"bundle":"ops","path":"notes/huge","offset":%d}`, int(offset)))
	assert.Equal(t, "notes/huge", rest["path"])
	assert.NotEqual(t, "", rest["content"], "the window from next_offset is not empty")
	// The folder goes on after the cut file, and ends.
	second := e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/","cursor":`+fmt.Sprintf("%q", next)+`}`)
	assert.Equal(t, []string{"notes/zlast"}, folderPaths(t, second))
	assert.NotContains(t, second, "has_more")
	assert.NotContains(t, second, "next_cursor")
}

// A page is the listing's, as memory_list's is: the current concepts alone by default — a deprecated
// concept and a task are not current knowledge — and both under include_deprecated, a task being a
// concept and answered as any other.
func TestMemoryGetFolderIncludeDeprecatedAnswersATask(t *testing.T) {
	f, e := cards(t, 2)
	f.put(t, opsBundle, "notes/gone", "---\ntype: Note\ntitle: Gone\nstatus: deprecated\n---\n# Gone\n\nKept for links and history.\n")
	f.put(t, opsBundle, "notes/job", "---\ntype: Task\ntitle: Job\ndescription: Write the changelog\n---\n# Job\n\n1. List the changes\n")
	assert.Equal(t, []string{"notes/card00", "notes/card01"}, folderPaths(t, e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/"}`)))
	rows := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","prefix":"notes/","include_deprecated":true}`))
	paths := make([]string, 0, len(rows))
	for _, row := range rows {
		paths = append(paths, row["path"].(string))
	}
	assert.Equal(t, []string{"notes/card00", "notes/card01", "notes/gone", "notes/job"}, paths)
	assert.Equal(t, "deprecated", rows[2]["status"])
	assert.True(t, strings.HasPrefix(rows[3]["content"].(string), "---\ntype: Task\n"), "a task is answered with its file, as any concept: %v", rows[3]["content"])
}

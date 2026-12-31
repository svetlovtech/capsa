package mcp

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedMap stores what memory_map answers over: a document at the root, three folders — one with a folder under
// it, two levels down — and a Task and a deprecated concept, which the map counts nowhere.
func seedMap(t *testing.T, f *fixture) {
	t.Helper()
	f.put(t, "kb", "readme", "---\ntype: Note\n---\nr\n")
	f.put(t, "kb", "notes/a", "---\ntype: Note\n---\na\n")
	f.put(t, "kb", "notes/deploy/x", "---\ntype: Decision\n---\nx\n")
	f.put(t, "kb", "notes/deploy/y/z", "---\ntype: Note\n---\nz\n")
	f.put(t, "kb", "shots/one", "---\ntype: Asset\n---\nthe text\n")
	f.put(t, "kb", "tasks/x", "---\ntype: Task\nstatus: todo\n---\nt\n")
	f.put(t, "kb", "notes/old", "---\ntype: Note\nstatus: deprecated\n---\nold\n")
}

// memory_map answers a bundle's layout in one page: the root, then its folders by depth and in path order, each
// with the concepts under it, their types and the day of the last write — no title, no content — and the depth
// the page was cut at, the deepest folders first.
func TestMemoryMapAnswersTheFoldersOfABundle(t *testing.T) {
	f := newFixture(t)
	seedMap(t, f)
	e := f.endpoint(t, f.plain[tokenReader])
	got := e.must(toolMemoryMap, `{"bundle":"kb"}`)
	assert.Equal(t, "kb", got["bundle"])
	assert.Equal(t, float64(2), got["depth"])
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	assert.Less(t, len(raw), 3072, "one page is under 3 KB")
	folders, ok := got["folders"].([]any)
	require.True(t, ok)
	require.Len(t, folders, 4, "the root and three folders: two of the first level, one of the second")
	shape := func(i int) [4]any {
		m := folders[i].(map[string]any)
		types := m["types"].([]any)
		names := make([]string, 0, len(types))
		for _, typ := range types {
			names = append(names, typ.(string))
		}
		return [4]any{m["folder"], m["concepts"], names, m["last_write"]}
	}
	want := [][4]any{
		{"/", float64(5), []string{"Asset", "Decision", "Note"}, nil},
		{"notes/", float64(3), []string{"Decision", "Note"}, nil},
		{"shots/", float64(1), []string{"Asset"}, nil},
		{"notes/deploy/", float64(2), []string{"Decision", "Note"}, nil},
	}
	for i := range want {
		row := shape(i)
		want[i][3] = row[3]
		assert.Regexp(t, `^\d{4}-\d{2}-\d{2}$`, row[3], "folder %d: a day", i)
		assert.Equal(t, want[i], row, "the root, then the folders by depth and in path order")
	}
	for _, key := range []string{"title", "description", "content"} {
		assert.NotContains(t, string(raw), `"`+key+`"`, "a map names no content")
	}
	_, truncated := got["truncated"]
	assert.False(t, truncated, "a short page is whole")
	assert.NotContains(t, string(raw), "notes/deploy/y/", "the depth is two: a folder three levels down is not named")

	// A bundle that is not there answers its error, as memory_list does.
	assert.Contains(t, e.fails(toolMemoryMap, `{"bundle":"nope"}`), "memory_map")
}

// A page over the byte budget loses its folders from the end — the deepest first, the root and the first level
// standing while they fit — and says so with the tool that lists what is under one of them.
func TestMemoryMapIsCutToTheBudgetDeepestFirst(t *testing.T) {
	f := newFixture(t)
	seedMap(t, f)
	whole := f.endpoint(t, f.plain[tokenReader]).must(toolMemoryMap, `{"bundle":"kb"}`)
	folders, ok := whole["folders"].([]any)
	require.True(t, ok)
	require.Len(t, folders, 4)
	// The bytes of the page with its first n folders: the budget is set between two of them.
	size := func(n int) int {
		kept := map[string]any{"bundle": "kb", "depth": float64(2), "folders": folders[:n], "truncated": true, "rest_in": "memory_list"}
		raw, err := json.Marshal(kept)
		require.NoError(t, err)
		return len(raw)
	}
	srv := New(f.svc, &Options{Version: testVersion, MaxResultBytes: size(3) + 1})
	e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenReader]}
	got := e.must(toolMemoryMap, `{"bundle":"kb"}`)
	kept, ok := got["folders"].([]any)
	require.True(t, ok)
	assert.Len(t, kept, 3, "the deepest folder went first")
	assert.Equal(t, "notes/deploy/", folders[3].(map[string]any)["folder"], "the one left out")
	assert.Equal(t, "/", kept[0].(map[string]any)["folder"], "the root stands first")
	assert.Equal(t, true, got["truncated"])
	assert.Equal(t, "memory_list", got["rest_in"])
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(raw), size(3)+1, "the answer is within the budget")
}

package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// `bytes` — the content's size — stands on a hit of memory_search and a row of memory_list when `fields` names
// it, and on no default answer: the figure is the file's, the one memory_get answers as content_bytes when its
// window is cut. A projection names it beside others; the keys asked for come, and no other.
func TestBytesIsAskedForByName(t *testing.T) {
	_, e := threeNotes(t)
	file, ok := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)["content"].(string)
	require.True(t, ok)
	cut := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","limit":1,"inspect":true}`)
	size, ok := cut["content_bytes"].(float64)
	require.True(t, ok, "a window of one byte is cut, and names the file's size")
	assert.Equal(t, float64(len(file)), size, "content_bytes is the file's length in bytes")

	hit := e.must(toolMemorySearch, `{"query":"alpha","bundle":"ops","fields":["path","bytes"]}`)
	hits, ok := hit["hits"].([]any)
	require.True(t, ok)
	require.NotEmpty(t, hits)
	first, ok := hits[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "notes/a", first["path"])
	assert.Equal(t, []string{"bytes", "path"}, keysOf(first), "the keys asked for, and no other")
	assert.Equal(t, size, first["bytes"], "a hit's bytes is the file's")

	plain := e.must(toolMemorySearch, `{"query":"alpha","bundle":"ops"}`)
	for _, h := range plain["hits"].([]any) {
		assert.NotContains(t, h, "bytes", "the default listing carries no size")
	}

	row := e.must(toolMemoryList, `{"bundle":"ops","fields":["path","bytes"]}`)
	var found map[string]any
	for _, c := range row["concepts"].([]any) {
		if c.(map[string]any)["path"] == "notes/a" {
			found = c.(map[string]any)
		}
	}
	require.NotNil(t, found)
	assert.Equal(t, []string{"bytes", "path"}, keysOf(found), "the keys asked for, and no other")
	assert.Equal(t, size, found["bytes"], "a row's bytes is the file's")

	whole := e.must(toolMemoryList, `{"bundle":"ops"}`)
	for _, c := range whole["concepts"].([]any) {
		assert.NotContains(t, c, "bytes", "the whole row carries no size")
	}
}

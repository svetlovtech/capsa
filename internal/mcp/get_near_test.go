package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loud is a word said three times. The fake's vector of a text counts its
// words, so a concept sharing loud with another is its nearest.
var loud = strings.Repeat("alpha ", 3)

// memory_get's `near`: the concept's three nearest of its bundle, by their
// vectors, the nearest first. Before the pass the answer says they are not
// made yet; without `near` the keys are absent.
func TestGetAnswersTheNearEdges(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\n---\n# a\n\n"+loud+"beta gamma\n")
	f.put(t, opsBundle, "notes/b", "---\ntype: Note\n---\n# b\n\n"+loud+"beta gamma delta\n")
	f.put(t, opsBundle, "notes/c", "---\ntype: Note\n---\n# c\n\nalpha beta epsilon zeta eta\n")
	f.put(t, opsBundle, "notes/d", "---\ntype: Note\n---\n# d\n\ngamma mu lambda theta iota\n")

	// The vectors are not made yet: no edge is, and the answer says so.
	got := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","near":true}`)
	assert.Equal(t, true, got["near_pending"], "the pass has not run")
	assert.NotContains(t, got, "near")

	_, err := f.svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = f.svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)

	got = e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","near":true}`)
	assert.NotContains(t, got, "near_pending")
	require.Contains(t, got, "near", "the edges are made: the answer carries them")
	near, _ := got["near"].([]any)
	require.Len(t, near, 3, "the three nearest: every other concept of the bundle")
	paths := make([]string, 0, len(near))
	last := 2.0
	for _, row := range near {
		edge, _ := row.(map[string]any)
		paths = append(paths, edge["path"].(string))
		assert.NotEmpty(t, edge["title"], "a title beside the path")
		score, _ := edge["score"].(float64)
		assert.LessOrEqual(t, score, last, "the nearest first")
		last = score
	}
	assert.Equal(t, []string{"notes/b", "notes/c", "notes/d"}, paths, "by the cosine of the vectors the fake makes of the words")

	// Without `near` the keys are absent: an answer that did not ask is as it was.
	got = e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`)
	assert.NotContains(t, got, "near")
	assert.NotContains(t, got, "near_pending")

	// Over the byte budget the content window gives way first, an empty one still leaves no content,
	// and then the farthest near edges go: the two nearest stay, the window is made again with what
	// the cut freed, and the answer says it was cut. The budget is counted from the server's own
	// bytes: the answer with two edges, no content and the widest window, and a few bytes of content.
	f.put(t, opsBundle, "notes/wide", "---\ntype: Note\ndescription: "+strings.Repeat("x", 300)+"\n---\n# wide\n\n"+loud+"beta gamma delta epsilon\n")
	_, err = f.svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = f.svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)
	env, text := e.call(toolMemoryGet, `{"bundle":"ops","path":"notes/wide","near":true}`)
	require.False(t, env.Result.IsError, text)
	var whole map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(text), &whole))
	var full string
	require.NoError(t, json.Unmarshal(whole["content"], &full))
	var edges []json.RawMessage
	require.NoError(t, json.Unmarshal(whole["near"], &edges), string(whole["near"]))
	require.Len(t, edges, 3)
	bare := conceptOutput{}
	widestWindow := jsonBytes(widest(&bare)) - jsonBytes(bare)
	budget := len(text) - (len(whole["content"]) - 2) - (len(edges[2]) + 1) - 1 + widestWindow + 12
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget})
	e = f.endpoint(t, f.plain[tokenReader])
	env, text = e.call(toolMemoryGet, `{"bundle":"ops","path":"notes/wide","near":true}`)
	require.False(t, env.Result.IsError, text)
	assert.LessOrEqual(t, len(text), budget, "the answer is within the budget")
	got = mustJSON(t, text)
	kept, _ := got["near"].([]any)
	require.Len(t, kept, 2, "the two nearest edges stay")
	assert.Equal(t, "notes/b", kept[0].(map[string]any)["path"], "the nearest edge is kept: it shares the most words with notes/wide")
	assert.Equal(t, true, got["truncated"], "the answer says it was cut")
	part, _ := got["content"].(string)
	require.NotEmpty(t, part, "the window is made again with what the cut freed")
	assert.Equal(t, full[:len(part)], part, "the window is the start of the content")
	assert.EqualValues(t, len(part), got["next_offset"], "next_offset is where that content left off")
}

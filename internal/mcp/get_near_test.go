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

	// Over the byte budget the content window gives way first, an empty one still leaves the answer too
	// large, and then the farthest near edges go: the two nearest stay, and the answer says it was cut.
	// The budget is counted from the server's own bytes, so the cut is this and not a near miss.
	f.put(t, opsBundle, "notes/wide", "---\ntype: Note\ndescription: "+strings.Repeat("x", 300)+"\n---\n# wide\n\n"+loud+"beta gamma delta epsilon\n")
	_, err = f.svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = f.svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)
	env, text := e.call(toolMemoryGet, `{"bundle":"ops","path":"notes/wide","near":true}`)
	require.False(t, env.Result.IsError, text)
	var whole, one map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(text), &whole))
	var edges []json.RawMessage
	require.NoError(t, json.Unmarshal(whole["near"], &edges), string(whole["near"]))
	require.Len(t, edges, 3)
	_, cut := e.call(toolMemoryGet, `{"bundle":"ops","path":"notes/wide","limit":1}`)
	require.NoError(t, json.Unmarshal([]byte(cut), &one))
	empty := len(text) - len(whole["near"]) - len(whole["content"]) - 1 // the answer with no content and no edge
	window := len(cut) - empty - len(one["content"])                    // what a cut window adds
	two := len(edges[0]) + len(edges[1]) + 3                            // two edges, as the server writes them
	f.srv = New(f.svc, Options{Version: testVersion, MaxResultBytes: empty + two + window})
	e = f.endpoint(t, f.plain[tokenReader])
	env, text = e.call(toolMemoryGet, `{"bundle":"ops","path":"notes/wide","near":true}`)
	require.False(t, env.Result.IsError, text)
	assert.LessOrEqual(t, len(text), empty+two+window, "the answer is within the budget")
	got = mustJSON(t, text)
	kept, _ := got["near"].([]any)
	require.Len(t, kept, 2, "the two nearest edges stay")
	assert.Equal(t, true, got["truncated"], "and the answer says it was cut")
	assert.Equal(t, "notes/b", kept[0].(map[string]any)["path"], "the nearest edge is kept: it shares the most words with notes/wide")
}

package mcp

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/teststore"

	"github.com/svetlovtech/capsa/internal/service"
)

// The nearest words answer when the words find none, and the tool's answer says so: its fallback is "similar"
// then, and absent when a search answered.
func TestSearchAnswerNamesTheNearestWords(t *testing.T) {
	repo := teststore.Store(t)
	svc := service.New(repo, nil, slog.New(slog.DiscardHandler), service.Config{})
	f := newFixtureWith(t, repo, svc)
	repo.SetNormalisedWords(true)
	f.put(t, "kb", "a", "---\ntype: Note\n---\nnightly backup of the vault\n")
	e := f.endpoint(t, f.plain[tokenWriter])

	out := e.must(toolMemorySearch, `{"bundle":"kb","query":"vauult","mode":"word"}`)
	assert.Equal(t, "similar", out["fallback"], "the answer says the fallback answered")
	assert.Equal(t, true, out["low_confidence"], "nothing was found: read before trusting")
	assert.NotContains(t, out, "fallback_reason", "nothing failed: no reason is named")
	hits, ok := out["hits"].([]any)
	require.True(t, ok)
	assert.Len(t, hits, 1)
	onlyWhere(t, hits)
	out = e.must(toolMemorySearch, `{"bundle":"kb","query":"vault","mode":"word"}`)
	assert.NotContains(t, out, "fallback", "a search's answer names no fallback")
	assert.Equal(t, false, out["low_confidence"], "a search's answer is never low by the fallback")
	hits, ok = out["hits"].([]any)
	require.True(t, ok)
	assert.Len(t, hits, 1)

	// The answer of the nearest words alone is short: at most three of five concepts, each saying where the
	// concept is — its path and its title, and the bundle where the search named none — whatever fields asked
	// for, never the passage, the description or the snippet.
	for _, name := range []string{"b", "c", "d", "e"} {
		f.put(t, "kb", name, "---\ntype: Note\n---\nnightly backup of the vault\n")
	}
	out = e.must(toolMemorySearch, `{"query":"vauult","mode":"word","fields":["text","score"]}`)
	assert.Equal(t, "similar", out["fallback"], "the answer says the fallback answered")
	assert.Equal(t, true, out["low_confidence"], "nothing was found: read before trusting")
	hits, ok = out["hits"].([]any)
	require.True(t, ok)
	require.Len(t, hits, 3, "five concepts are nearest: the answer names three")
	onlyWhere(t, hits)
	first, ok := hits[0].(map[string]any)
	require.True(t, ok)
	assert.Len(t, first, 3, "a hit is the bundle, the path and the title: the search named no base")
	assert.Equal(t, "kb", first["bundle"])
	assert.Equal(t, "a", first["path"])
}

// onlyWhere checks that every hit of an answer says where the concept is and nothing else: its path and its
// title, never the passage, the description, the snippet or the score.
func onlyWhere(t *testing.T, hits []any) {
	t.Helper()
	for i, h := range hits {
		hit, ok := h.(map[string]any)
		require.True(t, ok, "hit %d is an object", i)
		for key := range hit {
			assert.Contains(t, []string{"bundle", "path", "title"}, key, "hit %d says where the concept is and nothing else", i)
		}
		assert.NotEmpty(t, hit["path"], "hit %d", i)
		assert.NotEmpty(t, hit["title"], "hit %d: a title is never empty", i)
	}
}

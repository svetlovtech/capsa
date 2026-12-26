package mcp

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The words as written answer when the normalised words find none, and the tool's answer says so: its
// fallback_reason names them — the contract's sentence — the mode stays the word search's, the answer is a search's
// (a hit carries its passage when asked for) and low_confidence is false, for the plain index's score is judged by
// no line of a base. A query the normalised words answer names no reason.
func TestSearchAnswerNamesTheWordsAsWritten(t *testing.T) {
	repo := teststore.Store(t)
	svc := service.New(repo, nil, slog.New(slog.DiscardHandler), service.Config{})
	f := newFixtureWith(t, repo, svc)
	repo.SetNormalisedWords(true)
	f.put(t, "kb", "list", "---\ntype: Note\n---\nmemoryList answers the concepts a token may read.\n")
	e := f.endpoint(t, f.plain[tokenWriter])

	out := e.must(toolMemorySearch, `{"bundle":"kb","query":"memorylist","mode":"word","fields":["path","text"]}`)
	assert.Equal(t, "the normalised words found nothing; asked as written", out["fallback_reason"], "the answer names the fallback")
	assert.Equal(t, "fts", out["mode"], "the mode stays the word search's")
	assert.Equal(t, false, out["low_confidence"], "the plain index's score is judged by no line of the base")
	assert.NotContains(t, out, "fallback", "a row was found: not the nearest words")
	hits, ok := out["hits"].([]any)
	require.True(t, ok)
	require.Len(t, hits, 1, "the one concept that carries the identifier")
	first, ok := hits[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "list", first["path"], "the gold at the first place")
	assert.Contains(t, first, "text", "a search's answer: the passage is shown when asked for")

	out = e.must(toolMemorySearch, `{"bundle":"kb","query":"memory list","mode":"word"}`)
	assert.NotContains(t, out, "fallback_reason", "the split identifier is the normalised words' find: no reason is named")
	hits, ok = out["hits"].([]any)
	require.True(t, ok)
	assert.Len(t, hits, 1)
}

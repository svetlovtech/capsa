package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Only the nearest words answered: the answer is short — at most maxSimilarHits, the most similar, each
// saying where the concept is and nothing of its text — and low_confidence is true, for no word was found.
// A
// query matched by whole terms is a search's answer: never low by the fallback, and as long as its limit.
func TestAnAnswerOfTheNearestWordsAloneIsShortAndLow(t *testing.T) {
	svc, repo := newService(t, nil)
	repo.SetNormalisedWords(true)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", name, "---\ntype: Note\n---\nnightly backup of the vault\n")
		require.NoError(t, err, name)
	}
	reader := token(t, svc, store.ScopeRead)

	res, err := svc.Search(t.Context(), reader, &Query{Text: "vauult", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	first := float32(-1)
	if len(res.Hits) > 0 {
		first = res.Hits[0].Score
	}
	require.Equal(t, FallbackSimilar, res.Similar, "the answer names the fallback: mode %s, reason %q, %d hits, the first score %v", res.Mode, res.Fallback, len(res.Hits), first)
	assert.True(t, res.LowConfidence, "nothing was found: read before trusting")
	require.Len(t, res.Hits, maxSimilarHits, "five concepts are nearest; the answer names three")
	for _, h := range res.Hits {
		assert.NotEmpty(t, h.Path)
		assert.NotEmpty(t, h.Title, "a title is never empty")
		assert.Empty(t, h.Text)
		assert.Empty(t, h.Snippet)
		assert.Empty(t, h.Description)
		assert.Empty(t, h.Heading)
	}
	res, err = svc.Search(t.Context(), reader, &Query{Text: "vauult", Bundle: "kb", Mode: ModeWord, Limit: 1})
	require.NoError(t, err)
	assert.Len(t, res.Hits, 1, "a limit under the three is the answer's")

	res, err = svc.Search(t.Context(), reader, &Query{Text: "nightly backup", Bundle: "kb", Mode: ModeWord, Limit: 5})
	require.NoError(t, err)
	assert.Empty(t, res.Similar, "a word as written is found by the words: a search's answer")
	assert.False(t, res.LowConfidence, "a base with no history doubts nothing")
	assert.Len(t, res.Hits, 5, "a search's answer is as long as its limit")
	for _, h := range res.Hits {
		assert.NotEmpty(t, h.Snippet)
	}
}

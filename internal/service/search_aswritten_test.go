package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The standby of the word leg. The normaliser cuts a term where a capital stands, so memoryList stands as
// `memory list` in the normalised words and as one term, memorylist, in the plain index over the text as
// written. Asked glued and in lower case (memorylist) the normalised words find nothing and the plain index
// answers: the gold at the first place, the mode the word search's, the fallback named apart — and no doubt,
// for its score is another index's than the base's line. Asked split (memory list) the normalised words find
// it as they always did, and no fallback is named. Asked for a word no index holds, the nearest words answer
// as they did: the plain index stood between them and found nothing.
func TestAGluedIdentifierIsFoundByTheWordsAsWritten(t *testing.T) {
	svc, repo := newService(t, nil)
	repo.SetNormalisedWords(true)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "list", "---\ntype: Note\n---\nmemoryList answers the concepts a token may read.\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "backup", "---\ntype: Note\n---\nThe vault is copied to the standby host nightly.\n")
	require.NoError(t, err)
	reader := token(t, svc, store.ScopeRead)

	res, err := svc.Search(t.Context(), reader, &Query{Text: "memorylist", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1, "the one concept that carries the identifier, and no other")
	assert.Equal(t, "list", res.Hits[0].Path, "the gold at the first place")
	assert.Equal(t, modeFTS, res.Mode, "the mode stays the word search's")
	assert.Equal(t, fallbackAsWrittenReason, res.Fallback, "the answer names the fallback")
	assert.Empty(t, res.Similar, "a row was found: not the nearest words")
	assert.False(t, res.LowConfidence, "the plain index's score is judged by no line of the base")
	assert.NotEmpty(t, res.Hits[0].Snippet, "a search's answer: the passage is shown")

	res, err = svc.Search(t.Context(), reader, &Query{Text: "memory list", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "list", res.Hits[0].Path)
	assert.Empty(t, res.Fallback, "the split identifier is the normalised words' find: no fallback is named")

	res, err = svc.Search(t.Context(), reader, &Query{Text: "vauult", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	assert.Equal(t, FallbackSimilar, res.Similar, "no index holds the word: the nearest words answer, as they did")
	assert.Empty(t, res.Fallback, "the plain index found nothing: its reason is not named")
}

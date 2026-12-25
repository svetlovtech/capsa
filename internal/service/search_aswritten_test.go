package service

import (
	"context"
	"fmt"
	"log/slog"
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

// askingStore is the store with the standby's calls counted: how many times the plain index was asked.
type askingStore struct {
	store.Store
	asked int
}

func (a *askingStore) SearchFTSAsWritten(ctx context.Context, text string, f *store.Filter, limit int) ([]store.Hit, error) {
	a.asked++
	return a.Store.SearchFTSAsWritten(ctx, text, f, limit)
}

// The plain index is asked after an empty answer alone, once. A query the normalised words answer sends no statement
// to the standby; one they cannot match sends one — and the nearest words are asked after it when it answers nothing
// too. The standby's answer is counted in the fallback series under its own class; an answer of the normalised words
// under none.
func TestThePlainIndexIsAskedAfterAnEmptyAnswerAlone(t *testing.T) {
	svc, repo := newService(t, nil)
	repo.SetNormalisedWords(true)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "list", "---\ntype: Note\n---\nmemoryList answers the concepts a token may read.\n")
	require.NoError(t, err)
	asking := &askingStore{Store: repo}
	counted := New(asking, nil, slog.New(slog.DiscardHandler), Config{})
	reader := token(t, svc, store.ScopeRead)
	ask := func(text string) *Result {
		t.Helper()
		res, err := counted.Search(t.Context(), reader, &Query{Text: text, Bundle: "kb", Mode: ModeWord, Door: DoorMCP})
		require.NoError(t, err)
		return res
	}
	const class = `capsa_search_requests_fallback_total{door="mcp",mode="fts",reason="words_as_written"}`

	before := seriesOf(t)
	split := ask("memory list")
	assert.Equal(t, 0, asking.asked, "a query the normalised words answer never asks the plain index")
	assert.Empty(t, split.Fallback)

	glued := ask("memorylist")
	assert.Equal(t, 1, asking.asked, "an empty answer of the normalised words asks the plain index once")
	assert.Equal(t, fallbackAsWrittenReason, glued.Fallback, "its answer names the fallback")

	ask("vauult")
	assert.Equal(t, 2, asking.asked, "a query no index matches asks the plain index once, then the nearest words")
	after := seriesOf(t)
	assert.InDelta(t, 1, after[class]-before[class], 0, "one answer of the plain index: one count of its class")
}

// An answer of the plain index stands in the union as the nearest words do: while no database found a row by any
// leg, and the union names the fallback; a row found anywhere sends it back to nothing. It stands before the
// nearest words: where one database answers by the words as written and another by the nearest words, the union
// answers by the words as written and keeps their mark alone.
func TestAnAnswerOfTheWordsAsWrittenStandsInTheUnionWhileNoDatabaseFoundARow(t *testing.T) {
	home := store.BundleDatabase{Bundle: store.Bundle{ID: "h", Slug: "home"}}
	own := store.BundleDatabase{Bundle: store.Bundle{ID: "o", Slug: "own"}}
	rows := []store.BundleDatabase{home, own}
	hit := func(bundle string, concept int64, score float32) store.Hit {
		return store.Hit{BundleID: bundle, ConceptID: concept, Score: score}
	}
	named := func(hits []store.Hit) []string {
		out := make([]string, 0, len(hits))
		for _, h := range hits {
			out = append(out, fmt.Sprintf("%s%d#%d:%.2f", h.BundleID, h.ConceptID, h.Ord, h.Score))
		}
		return out
	}
	plain := searchState{mode: modeFTS, asWritten: true, hits: []store.Hit{hit("h", 1, 9)}, fallback: fallbackAsWrittenReason, fallbackClass: fallbackAsWritten}
	near := searchState{mode: modeFTS, similar: true, hits: []store.Hit{hit("o", 1, 0.66)}}

	st, err := mergeStates([]searchState{plain, near}, rows)
	require.NoError(t, err)
	assert.Equal(t, []string{"h1#0:9.00"}, named(st.hits), "the words as written stand before the nearest words")
	assert.True(t, st.asWritten, "the union keeps the mark of the words as written")
	assert.False(t, st.similar, "and not the nearest words'")
	assert.Equal(t, fallbackAsWrittenReason, st.fallback, "the union names the fallback")
	assert.Equal(t, &home, st.stores["h"], "a hit keeps the registry's row of its database")

	st, err = mergeStates([]searchState{plain, {mode: modeFTS}}, rows)
	require.NoError(t, err)
	assert.Equal(t, []string{"h1#0:9.00"}, named(st.hits), "a database that answered nothing does not unmark its neighbour's answer")
	assert.True(t, st.asWritten)

	st, err = mergeStates([]searchState{plain, {mode: modeFTS, hits: []store.Hit{hit("o", 2, 7)}}}, rows)
	require.NoError(t, err)
	assert.Equal(t, []string{"o2#0:7.00"}, named(st.hits), "a row the words found in a database stands alone: the plain score is merged with none")
	assert.False(t, st.asWritten, "and the answer names no fallback")
	assert.Empty(t, st.fallback)
}

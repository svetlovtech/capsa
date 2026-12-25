package service

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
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

// The fallback leaves its database's state in the mode of the legs that answered there — a state's mode is the
// merge's contract —, and the answer names the word search's where the words as written are what answered (Search,
// after the merge). So a database whose vectors answered and another whose words as written did are one union: a row
// found anywhere sends the fallback back to nothing, and the vectors' answer stands.
func TestAFallbackOfTheWordsAsWrittenKeepsItsDatabaseInTheModeOfItsLegs(t *testing.T) {
	home := store.BundleDatabase{Bundle: store.Bundle{ID: "h", Slug: "home"}}
	own := store.BundleDatabase{Database: "b_own_da1b528", Bundle: store.Bundle{ID: "o", Slug: "own"}}
	rows := []store.BundleDatabase{home, own}
	plain := searchState{mode: ModeHybrid, asWritten: true, hits: []store.Hit{{BundleID: "h", ConceptID: 1, Score: 9}},
		fallback: fallbackAsWrittenReason, fallbackClass: fallbackAsWritten}
	byVectors := searchState{mode: ModeHybrid, hits: []store.Hit{{BundleID: "o", ConceptID: 1, Score: float32(1.0 / 61.0)}},
		vectors: []store.Hit{{BundleID: "o", ConceptID: 1, Score: 0.8}}, vecScore: map[hitKey]float32{{bundle: "o", concept: 1}: 0.8}}

	st, err := mergeStates([]searchState{plain, byVectors}, rows)
	require.NoError(t, err, "the legs answered in every database: one union, by no leg alone")
	assert.Equal(t, ModeHybrid, st.mode, "the fallback set no mode")
	assert.Equal(t, []store.Hit{{BundleID: "o", ConceptID: 1, Score: 1.0 / 61.0}}, st.hits, "the vectors' answer of the other database stands")
	assert.False(t, st.asWritten, "a row found anywhere sends the fallback back to nothing")
	assert.Empty(t, st.fallback, "and the answer names no fallback")

	// No database found a row: the words as written answer, under the word search's mode.
	st, err = mergeStates([]searchState{plain, {mode: ModeHybrid}}, rows)
	require.NoError(t, err)
	assert.Equal(t, ModeHybrid, st.mode, "the union keeps the legs' mode: the answer's is named after the merge")
	assert.True(t, st.asWritten)
	assert.Equal(t, fallbackAsWrittenReason, st.fallback)
	st.answered()
	assert.Equal(t, modeFTS, st.mode, "the answer of the words as written is the word search's")
	st.asWritten = false
	st.answered()
	assert.Equal(t, modeFTS, st.mode, "the answer's mode is the state's where the words as written answered not")
}

// Two databases and the search names no base: in one the vector leg and the normalised words answer nothing — the
// chunk waits for its vector, and the query is an identifier glued in lower case — and its words as written answer;
// in the other the vectors answer. The answer is the vectors', under `hybrid`, and names no fallback. Before, the
// fallback set its state's mode to the word search's: the union took two modes for the word leg's alone, and the
// answer held no hit.
func TestTheVectorsAnswerOfADatabaseStandsBesideAFallbackOfTheWordsAsWrittenInAnother(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	home.SetNormalisedWords(true)
	open := teststore.BaseOpener(t, dsn)
	normalised := func(ctx context.Context, database string) (store.Store, error) {
		other, err := open(ctx, database)
		if err == nil {
			other.SetNormalisedWords(true)
		}
		return other, err
	}
	cfg := Config{DatabasePerBase: true, OpenDatabase: normalised}
	svc := New(home, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), cfg)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	// The base whose chunk waits for its vector is written with no provider: its vector leg has nothing to rank.
	bare := New(home, nil, slog.New(slog.DiscardHandler), cfg)
	t.Cleanup(func() { _ = bare.CloseBaseStores() })
	ctx := t.Context()
	glued, err := svc.CreateBundle(ctx, "agent", "glued", "", "")
	require.NoError(t, err)
	teststore.DropDatabases(t, db, store.DatabaseName(glued.ID, glued.Slug))
	vault := &store.Bundle{ID: "0b7c2d3e-0000-4000-8000-00000000a51a", Slug: "vault", Title: "Vault", OKFVersion: "0.3", Settings: []byte(`{}`)}
	_, err = home.StoreBundle(ctx, vault, nil)
	require.NoError(t, err)
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, _, err = svc.PutConcept(ctx, writer, "vault", "backup", "---\ntype: Note\n---\nThe vault is copied to the standby host nightly.\n")
	require.NoError(t, err)
	_, _, err = bare.PutConcept(ctx, writer, "glued", "list", "---\ntype: Note\n---\nmemoryList answers the concepts a token may read.\n")
	require.NoError(t, err)
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}

	res, err := svc.Search(ctx, reader, &Query{Text: "memorylist", Mode: ModeHybrid})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1, "the vectors' answer of the one database stands")
	assert.Equal(t, "vault/backup", res.Hits[0].Bundle+"/"+res.Hits[0].Path)
	assert.Equal(t, ModeHybrid, res.Mode, "the legs that answered named the mode: the fallback of another database changed none")
	assert.Empty(t, res.Fallback, "a row found anywhere sends the fallback back to nothing")
	assert.Empty(t, res.Similar)

	// The one database alone: its words as written answer, and the answer is the word search's.
	res, err = svc.Search(ctx, reader, &Query{Text: "memorylist", Mode: ModeHybrid, Bundle: "glued"})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "list", res.Hits[0].Path)
	assert.Equal(t, modeFTS, res.Mode, "the answer's mode where the words as written are what answered")
	assert.Equal(t, fallbackAsWrittenReason, res.Fallback)
}

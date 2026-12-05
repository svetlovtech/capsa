package service

import (
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// chunk is a hit of a known concept and place, with no text.
func chunk(concept int64, ord int) store.Hit { return store.Hit{ConceptID: concept, Ord: ord} }

// keys are the chunks of a fused list, in its order.
func keys(hits []store.Hit) []chunkKey {
	out := make([]chunkKey, len(hits))
	for i := range hits {
		out[i] = chunkKey{hits[i].ConceptID, hits[i].Ord}
	}
	return out
}

// The fusion of two known orders by reciprocal rank: a chunk both legs found
// ranks above one either found alone, whatever its places; among equal sums
// the vector leg's order stands; a chunk's place in its concept is part of
// its identity; a leg is read, not changed; a leg may be empty.
func TestFuseRRFOfTwoKnownHitLists(t *testing.T) {
	a, b, c, d := chunk(1, 0), chunk(2, 0), chunk(3, 0), chunk(4, 0)
	vectors := []store.Hit{a, b, c}
	for i := range vectors {
		vectors[i].Score = 0.9 - float32(i)/10 // cosines
	}
	words := []store.Hit{c, d, a}

	fused := fuseRRF(vectors, words)
	// a and c: the first of one leg and the third of the other, the same sum —
	// the vector leg's first leads. b and d: the second rank of one leg each.
	require.Len(t, fused, 4)
	assert.Equal(t, []chunkKey{{1, 0}, {3, 0}, {2, 0}, {4, 0}}, keys(fused))
	want := []float64{1.0/61 + 1.0/63, 1.0/63 + 1.0/61, 1.0 / 62, 1.0 / 62}
	for i := range fused {
		assert.InDelta(t, want[i], fused[i].Score, 1e-7, "hit %d", i)
	}
	assert.InDelta(t, 0.9, vectors[0].Score, 1e-7, "a leg is read, not changed")
	assert.InDelta(t, 0, a.Score, 1e-7, "nor are the hits it was built from")

	// The words lift a chunk the vectors ranked last above both of their
	// better places.
	fused = fuseRRF([]store.Hit{a, b, c}, []store.Hit{c})
	assert.Equal(t, []chunkKey{{3, 0}, {1, 0}, {2, 0}}, keys(fused))
	assert.InDelta(t, 1.0/63+1.0/61, fused[0].Score, 1e-7)
	assert.InDelta(t, 1.0/61, fused[1].Score, 1e-7)

	// One leg alone is that leg's order, scored by its ranks.
	fused = fuseRRF(nil, words)
	assert.Equal(t, []chunkKey{{3, 0}, {4, 0}, {1, 0}}, keys(fused))
	for i := range fused {
		assert.InDelta(t, 1.0/float64(61+i), fused[i].Score, 1e-7, "hit %d", i)
	}
	assert.Empty(t, fuseRRF(nil, nil))

	// The same concept at another place is another chunk.
	fused = fuseRRF([]store.Hit{chunk(1, 0)}, []store.Hit{chunk(1, 1)})
	assert.Equal(t, []chunkKey{{1, 0}, {1, 1}}, keys(fused))
}

// anotherModel is the fake embedder under another model's name: a vector it
// makes ranks no chunk the fake embedded (Filter.EmbeddingModel).
type anotherModel struct{ *embed.Fake }

func (anotherModel) Name() string { return "another-model" }

// byPath turns an answer into a leg of distinct chunks in its order — the
// paths tell them apart, so a fusion of two answers is made the way the
// service makes it.
func byPath(hits []Hit) []store.Hit {
	out := make([]store.Hit, len(hits))
	for i := range hits {
		out[i] = store.Hit{ConceptID: int64(i) + 1, Path: hits[i].Path}
	}
	return out
}

func paths(hits []Hit) []string {
	out := make([]string, len(hits))
	for i := range hits {
		out[i] = hits[i].Path
	}
	return out
}

// The hybrid through the service, with a server. The setting off, the vector
// order answers and nothing changes. On, the vector search and the word
// search go under one filter and the answer is their fusion — the concepts
// the words found come first, a chunk the vector leg cannot rank (another
// model's vector) is still found by its words, and the confidence is the
// vector leg's. A reranker orders the fused candidates. Without an
// embeddings endpoint, or when the provider fails, the word search answers
// as before (rule 7).
func TestHybridSearchThroughTheService(t *testing.T) {
	repo := store.New(testdb.New(t))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	fake := embed.NewFake(1024)
	off := New(repo, fake, logger, Config{})
	writer := token(t, off, store.ScopeRead, store.ScopeWrite)
	for path, body := range map[string]string{
		"notes/one":   "# One\n\nquasar alpha beta\n",
		"notes/two":   "# Two\n\nquasar\n",
		"notes/three": "# Three\n\ngamma delta epsilon\n",
	} {
		_, _, err := off.PutConcept(t.Context(), writer, "kb", path, "---\ntype: Note\n---\n"+body)
		require.NoError(t, err, path)
	}
	reader := token(t, off, store.ScopeRead)
	query := &Query{Text: "quasar", Bundle: "kb"}

	// Off — the default: the vector order, as it always was.
	vector, err := off.Search(t.Context(), reader, query)
	require.NoError(t, err)
	assert.Equal(t, "vector", vector.Mode)
	require.Len(t, vector.Hits, 3, "the vector search ranks every chunk of its model")

	// The two legs as the product answers them alone.
	plain := New(repo, nil, logger, Config{})
	word, err := plain.Search(t.Context(), reader, query)
	require.NoError(t, err)
	require.Equal(t, "fts", word.Mode)
	require.Len(t, word.Hits, 2, "the word search finds the two concepts that carry the query's word")

	on := New(repo, fake, logger, Config{SearchHybrid: true})
	res, err := on.Search(t.Context(), reader, query)
	require.NoError(t, err)
	assert.Equal(t, "hybrid", res.Mode)
	assert.Empty(t, res.Fallback)
	fused := fuseRRF(byPath(vector.Hits), byPath(word.Hits))
	require.Len(t, fused, 3)
	assert.ElementsMatch(t, paths(word.Hits), paths(res.Hits)[:2], "a chunk both legs found ranks above one either found alone")
	got := make([]string, len(fused))
	for i := range fused {
		got[i] = fused[i].Path
		assert.InDelta(t, fused[i].Score, res.Hits[i].Score, 1e-7, "hit %d", i)
	}
	assert.Equal(t, got, paths(res.Hits), "the fusion of the vector answer's order and the word answer's order")
	assert.Less(t, res.Hits[2].Score, res.Hits[1].Score)
	assert.Equal(t, vector.LowConfidence, res.LowConfidence, "the confidence is the vector leg's")

	// A vector another model made is never ranked; its words still find it.
	other := New(repo, anotherModel{fake}, logger, Config{SearchHybrid: true})
	res, err = other.Search(t.Context(), reader, query)
	require.NoError(t, err)
	assert.Equal(t, "hybrid", res.Mode)
	assert.Equal(t, paths(word.Hits), paths(res.Hits), "the word leg alone: in its order")
	for i := range res.Hits {
		assert.InDelta(t, 1.0/float64(61+i), res.Hits[i].Score, 1e-7, "hit %d", i)
	}
	assert.True(t, res.LowConfidence, "no vector is behind it")

	// The reranker orders the fused candidates: the first two concepts of the
	// fused order, their best chunk each.
	rr := &fakeReranker{order: []int{0, 1, 2, 3}}
	reranked := New(repo, fake, logger, Config{SearchHybrid: true, Reranker: rr, RerankCandidates: 2})
	res, err = reranked.Search(t.Context(), reader, query)
	require.NoError(t, err)
	assert.Equal(t, "hybrid+rerank", res.Mode)
	require.Len(t, rr.texts, 2, "the fused order's first two concepts went to the reranker")
	for _, text := range rr.texts {
		assert.Contains(t, text, "quasar", "a concept the words found")
	}
	assert.False(t, res.LowConfidence, "a reranked order carries other scores")

	// Rule 7 stays: no endpoint, or a provider that fails — the words answer.
	down := embed.NewFake(1024)
	down.Err = errors.New("provider down")
	for name, svc := range map[string]*Service{
		"no endpoint":    New(repo, nil, logger, Config{SearchHybrid: true}),
		"provider fails": New(repo, down, logger, Config{SearchHybrid: true}),
	} {
		res, err = svc.Search(t.Context(), reader, query)
		require.NoError(t, err, name)
		assert.Equal(t, "fts", res.Mode, name)
		assert.Equal(t, paths(word.Hits), paths(res.Hits), name)
	}
	res, err = New(repo, nil, logger, Config{SearchHybrid: true}).Search(t.Context(), reader, query)
	require.NoError(t, err)
	assert.Equal(t, "no embedding provider configured", res.Fallback)
	res, err = New(repo, down, logger, Config{SearchHybrid: true}).Search(t.Context(), reader, query)
	require.NoError(t, err)
	assert.Equal(t, "embedding provider failed: provider down", res.Fallback)
}

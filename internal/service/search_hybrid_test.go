package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// wordless is a store whose word search is down, for a leg's failure alone.
type wordless struct{ store.Store }

func (s wordless) SearchFTS(_ context.Context, _ string, _ *store.Filter, _ int) ([]store.Hit, error) {
	return nil, errors.New("word search down")
}

// The hybrid is the search's default: a query that names no leg asks both, and the answer is
// the fusion — its mode says hybrid, its scores are the ranks' shares, and the query log's row
// says hybrid.
func TestSearchHybridIsTheDefault(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc, repo := newService(t, fake)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", fixtureDeploy, "---\ntype: Playbook\n---\nДеплой идёт через ansible\n")
	require.NoError(t, err)
	_, err = svc.IndexPending(t.Context(), 10)
	require.NoError(t, err)

	for _, mode := range []string{"", ModeHybrid} {
		res, err := svc.Search(t.Context(), writer, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Mode: mode})
		require.NoError(t, err)
		assert.Equal(t, ModeHybrid, res.Mode, "mode %q", mode)
		assert.Empty(t, res.Fallback, "both legs answered: nothing fell back")
		require.Len(t, res.Hits, 1)
		assert.InDelta(t, 2.0/61.0, res.Hits[0].Score, 1e-6,
			"the chunk both legs ranked first carries its two shares")
		assert.Equal(t, ModeVector, res.Hits[0].Source, "the vector leg placed it")
		assert.False(t, res.LowConfidence, "a clear candidate on the cosine's scale")
	}
	queries, err := repo.RecentQueries(t.Context(), 5)
	require.NoError(t, err)
	require.NotEmpty(t, queries)
	assert.Equal(t, ModeHybrid, queries[0].Mode, "the query log's row says hybrid")
}

// The hybrid carries a chunk that waits for its vector: the word leg places it, the answer
// names the word leg as its source, and the answer is low-confident — the vector leg has no
// cosine behind that hit.
func TestSearchHybridCarriesAChunkThatWaitsForItsVector(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc, _ := newService(t, fake)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", fixtureDeploy, "---\ntype: Playbook\n---\nДеплой идёт через ansible\n")
	require.NoError(t, err)
	// This write's chunks stay pending: the provider fails while it is made.
	fake.Err = errors.New("provider down")
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/waiting", "---\ntype: Note\n---\nДеплой идёт через ansible, а этот файл ждёт вектор\n")
	require.NoError(t, err)
	fake.Err = nil

	res, err := svc.Search(t.Context(), writer, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb"})
	require.NoError(t, err)
	assert.Equal(t, ModeHybrid, res.Mode)
	placed := map[string]string{}
	for _, h := range res.Hits {
		placed[h.Path] = h.Source
	}
	assert.Equal(t, ModeWord, placed["notes/waiting"], "a chunk the vectors do not have, found by its words")
	assert.Equal(t, ModeVector, placed[fixtureDeploy], "the vectored chunk is the vector leg's")
	assert.False(t, res.LowConfidence, "the vector leg's own view is clear: a word-only hit is not low by itself")
}

// A mode that names no leg is refused before anything is asked. The three the service takes
// are the default and the two legs by name.
func TestSearchRefusesAnUnknownMode(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc, _ := newService(t, fake)
	reader := token(t, svc, store.ScopeRead)
	for _, mode := range []string{"nope", "vector+fts", "fts"} {
		_, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployAnsibleRu, Mode: mode})
		require.ErrorIs(t, err, ErrInvalidMode, mode)
	}
	for _, mode := range []string{ModeHybrid, ModeVector, ModeWord} {
		_, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployAnsibleRu, Mode: mode})
		require.NoError(t, err, mode, "the three modes are the search's own")
	}
}

// One leg failing leaves the other to answer, and the reason names which: the words failing
// alone is the vectors' order with the lexical pass, named; both failing is the error.
func TestSearchHybridLegFallbacks(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	up := teststore.Store(t)
	svc := New(wordless{up}, fake, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", fixtureDeploy, "---\ntype: Playbook\n---\nДеплой идёт через ansible\n")
	require.NoError(t, err)

	res, err := svc.Search(t.Context(), writer, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb"})
	require.NoError(t, err)
	require.Equal(t, ModeVector, res.Mode, "the words failed alone: the vectors' order answers")
	require.Contains(t, res.Fallback, "word search failed")
	assert.NotEmpty(t, res.Hits)
	assert.False(t, res.LowConfidence, "the fallback names the leg, and the vector's confidence stands")

	// Both legs failing is the error, and no answer stands in for it.
	down := embedtest.NewFake(store.VectorDim)
	down.Err = errors.New("provider down")
	_, err = New(wordless{up}, down, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{}).
		Search(t.Context(), writer, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "word search down")
}

// A configured reranker orders the fused candidates by the vectors' switch: the mode says
// hybrid+rerank, and the fused score of a hit stays beside the reranker's.
func TestSearchHybridReranksTheFusedOrder(t *testing.T) {
	rr := &fakeReranker{order: []int{0, 1, 2, 3, 4}}
	fake := embedtest.NewFake(store.VectorDim)
	svc := New(teststore.Store(t), fake, slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config{Reranker: rr, RerankCandidates: 20, RerankVector: true})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for _, path := range []string{fixtureDeploy, "restore", "triage"} {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", path, "---\ntype: Playbook\n---\n"+path+" деплой ansible\n")
		require.NoError(t, err)
	}
	res, err := svc.Search(t.Context(), writer, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb"})
	require.NoError(t, err)
	assert.Equal(t, ModeHybrid+rerankSuffix, res.Mode)
	assert.Equal(t, "fake-reranker", res.Reranker)
	require.NotEmpty(t, res.Hits)
	require.NotNil(t, res.Hits[0].SearchScore, "the fused score stays beside the reranker's")
	assert.Less(t, *res.Hits[0].SearchScore, float32(0.1), "a fused score is a rank's share, not a cosine")
	for i := 1; i < len(res.Hits); i++ {
		assert.GreaterOrEqual(t, res.Hits[i-1].Score, res.Hits[i].Score, "the reranker's scores descend")
	}
	for _, h := range res.Hits {
		assert.Nil(t, h.Cosine, "%s: a reranked answer carries no cosine, as it carries no confidence", h.Path)
	}
}

// vectorless is a store whose vector search is down, for the other leg's failure alone.
type vectorless struct{ store.Store }

func (s vectorless) SearchVector(_ context.Context, _ []float32, _ *store.Filter, _ int) ([]store.Hit, error) {
	return nil, errors.New("vector search down")
}

// The provider's failure and the store's are two things, and the reason names the one that happened. In
// the hybrid either leaves the words the answer: the provider's failure says the provider, the store's says
// the vector search and never the provider. The vector search by name keeps what it always had: the
// provider's failure is the words' to stand in for, the store's is the error.
func TestSearchNamesTheFailureOfTheVectorLeg(t *testing.T) {
	up := teststore.Store(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	seed := New(up, embedtest.NewFake(store.VectorDim), log, Config{})
	writer := token(t, seed, store.ScopeRead, store.ScopeWrite)
	_, _, err := seed.PutConcept(t.Context(), writer, "kb", "deploy", "---\ntype: Playbook\n---\nThe deploy goes through ansible\n")
	require.NoError(t, err)
	weak := embedtest.NewFake(store.VectorDim)
	weak.Err = errors.New("provider down")
	asked := &Query{Text: "ansible deploy", Bundle: "kb"}

	res, err := New(vectorless{up}, embedtest.NewFake(store.VectorDim), log, Config{}).Search(t.Context(), writer, asked)
	require.NoError(t, err)
	assert.Equal(t, modeFTS, res.Mode, "the words answer the vector leg's failure")
	assert.NotEmpty(t, res.Hits)
	assert.Contains(t, res.Fallback, "vector search failed")
	assert.NotContains(t, res.Fallback, "embedding provider failed", "the store failed, not the provider")

	res, err = New(up, weak, log, Config{}).Search(t.Context(), writer, asked)
	require.NoError(t, err)
	assert.Equal(t, modeFTS, res.Mode)
	assert.Contains(t, res.Fallback, "embedding provider failed")

	named := &Query{Text: "ansible deploy", Bundle: "kb", Mode: ModeVector}
	res, err = New(up, weak, log, Config{}).Search(t.Context(), writer, named)
	require.NoError(t, err)
	assert.Equal(t, modeFTS, res.Mode, "by name, the provider's failure is still the words' to stand in for")
	_, err = New(vectorless{up}, embedtest.NewFake(store.VectorDim), log, Config{}).Search(t.Context(), writer, named)
	require.Error(t, err, "the store's failure is answered, as it always was")
	assert.Contains(t, err.Error(), "vector search down")
}

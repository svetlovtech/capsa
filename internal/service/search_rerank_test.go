package service

import (
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// The limit cuts a reranked answer after the reranker ordered it: the slice the kept hits go to is
// sized by the scores and never by the limit, and nothing of it reaches an answer. The order is the
// reranker's, best first, with the reranker's scores.
func TestRerankCutsToTheLimitAfterTheScores(t *testing.T) {
	hits := make([]store.Hit, 6)
	for i := range hits {
		hits[i] = store.Hit{BundleID: "kb", ConceptID: int64(i + 1)}
	}
	concepts := func(out []store.Hit) []int64 {
		ids := make([]int64, 0, len(out))
		for _, h := range out {
			ids = append(ids, h.ConceptID)
		}
		return ids
	}
	scoresOf := func(out []store.Hit) []float32 {
		scores := make([]float32, 0, len(out))
		for _, h := range out {
			scores = append(scores, h.Score)
		}
		return scores
	}

	cases := []struct {
		name   string
		order  []int
		limit  int
		want   []int64
		scores []float32
	}{
		{name: "the scores outnumber the limit", order: []int{5, 4, 3, 2, 1, 0}, limit: 2, want: []int64{6, 5}, scores: []float32{0.9, 0.8}},
		{name: "the limit is over the scores", order: []int{1, 2, 0}, limit: 5, want: []int64{2, 3, 1}, scores: []float32{0.9, 0.8, 0.7}},
		{name: "a limit of nothing", order: []int{0, 1, 2}, limit: 0, want: []int64{}, scores: []float32{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(nil, embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)),
				Config{Reranker: &fakeReranker{order: tc.order}, RerankCandidates: 20})
			out, err := svc.search.rerank(t.Context(), "query", hits, tc.limit)
			require.NoError(t, err)
			assert.Equal(t, tc.want, concepts(out))
			assert.InDeltaSlice(t, tc.scores, scoresOf(out), 1e-6)
		})
	}
}

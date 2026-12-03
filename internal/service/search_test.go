package service

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

func quietService(t *testing.T, provider embed.Provider, cfg Config) *Service {
	t.Helper()
	return New(store.New(testdb.New(t)), provider, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg)
}

// seedMany stores n single-chunk concepts that all match the query words.
func seedMany(t *testing.T, svc *Service, n int) {
	t.Helper()
	writer := token(t, svc, store.ScopeWrite)
	for i := range n {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", fmt.Sprintf("notes/%03d", i),
			fmt.Sprintf("---\ntype: Note\ntitle: note %03d\n---\nДеплой идёт через ansible, заметка %03d.\n", i, i))
		require.NoError(t, err)
	}
}

// The answer honours the limit asked for: 0 is the default, anything else is
// clamped to 1..MaxLimit (the tool schema promises 1–50). A limit below the
// default used to be raised to it, so `limit: 1` answered eight hits.
func TestSearchHonoursTheLimitAskedFor(t *testing.T) {
	fake := embed.NewFake(1024)
	svc := quietService(t, fake, Config{})
	seedMany(t, svc, 60)
	reader := token(t, svc, store.ScopeRead)
	for _, tc := range []struct {
		limit, want int
	}{
		{1, 1}, {5, 5}, {50, 50}, {60, 50}, {0, 8}, {-3, 1},
	} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: "деплой ansible", Bundle: "kb", Limit: tc.limit})
		require.NoError(t, err)
		assert.Equal(t, "vector", res.Mode)
		assert.Len(t, res.Hits, tc.want, "limit %d", tc.limit)
	}

	// The full-text fallback honours it the same way.
	fake.Err = errors.New("provider down")
	for _, limit := range []int{1, 5, 50} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: "деплой ansible", Bundle: "kb", Limit: limit})
		require.NoError(t, err)
		assert.Equal(t, "fts", res.Mode)
		assert.Len(t, res.Hits, limit, "limit %d", limit)
	}
}

// The limit is the answer's, not the candidate pool's: the pool the reranker
// and the diversifier work on stays as wide as before, and only the answer is
// cut to the limit.
func TestSearchLimitCutsOnlyTheAnswer(t *testing.T) {
	// The reranker sees the candidate pool, never the limit.
	rr := &fakeReranker{order: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}}
	svc := quietService(t, embed.NewFake(1024), Config{Reranker: rr, RerankCandidates: 20})
	seedMany(t, svc, 60)
	reader := token(t, svc, store.ScopeRead)
	for _, limit := range []int{1, 5} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: "деплой ansible", Bundle: "kb", Limit: limit})
		require.NoError(t, err)
		assert.Equal(t, "vector+rerank", res.Mode)
		assert.Len(t, res.Hits, limit)
		assert.Equal(t, 20, rr.seen, "limit %d: twenty candidates went to the reranker", limit)
	}

	// The diversifier keeps its window: three concepts of four equal chunks
	// each answer five hits, and no more than two of them come from one
	// concept among the first five.
	plain := quietService(t, embed.NewFake(1024), Config{})
	writer := token(t, plain, store.ScopeWrite)
	body := strings.Repeat("Деплой идёт через ansible. ", 200)
	require.Greater(t, len(chunkInputs(body)), 2, "a long body is several chunks")
	for _, name := range []string{"alpha", "beta", "gamma"} {
		_, _, err := plain.PutConcept(t.Context(), writer, "kb", name, "---\ntype: Note\ntitle: "+name+"\n---\n"+body)
		require.NoError(t, err)
	}
	res, err := plain.Search(t.Context(), writer, &Query{Text: "деплой ansible", Bundle: "kb", Limit: 5})
	require.NoError(t, err)
	require.Len(t, res.Hits, 5)
	perConcept := map[string]int{}
	for _, h := range res.Hits {
		perConcept[h.Path]++
	}
	counts := make([]int, 0, len(perConcept))
	for _, n := range perConcept {
		counts = append(counts, n)
	}
	slices.Sort(counts)
	assert.Equal(t, []int{1, 2, 2}, counts, "no concept gives more than two of the first five")
}

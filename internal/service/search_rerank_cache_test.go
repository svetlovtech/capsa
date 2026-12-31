package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With the test server: a search asks the reranker for a query over its candidates once — the same search again
// is answered from the cache, with the same scores; a version change, another query and a failed call ask again.
// The cache's clock is the fixture's, as the breaker's is.

// cachedFixture is the breaker's fixture with the cache on: an hour, by the fixture's clock.
func cachedFixture(t *testing.T, rr *fakeReranker) *rerankBreakerFixture {
	t.Helper()
	f := newRerankBreakerFixture(t, rr)
	f.svc.search.rerankCache = newRerankCache(time.Hour)
	f.svc.search.rerankCache.now = func() time.Time { return time.Unix(0, f.clock.Load()) }
	return f
}

func pathsAndScores(res *Result) (paths []string, scores []float32) {
	for _, h := range res.Hits {
		paths = append(paths, h.Path)
		scores = append(scores, h.Score)
	}
	return paths, scores
}

func TestASearchAsksTheRerankerOnceForAQueryOverItsCandidates(t *testing.T) {
	rr := &fakeReranker{order: []int{2, 0, 1}}
	f := cachedFixture(t, rr)

	first := f.search(t)
	assert.Equal(t, modeFTS+rerankSuffix, first.Mode)
	assert.Equal(t, 1, rr.calls)
	paths, scores := pathsAndScores(first)
	require.Len(t, paths, 3, "the three concepts are candidates")

	// The same question again: the reranker is asked nothing, and the answer is the one the call gave.
	second := f.search(t)
	assert.Equal(t, 1, rr.calls, "answered from the cache")
	assert.Equal(t, modeFTS+rerankSuffix, second.Mode, "the mode says a reranker ordered it")
	assert.Equal(t, "fake-reranker", second.Reranker)
	againPaths, againScores := pathsAndScores(second)
	assert.Equal(t, paths, againPaths)
	assert.Equal(t, scores, againScores)

	// Another query is another key: asked, and the answer is this call's.
	rr.order = []int{0, 1, 2}
	other, err := f.svc.Search(t.Context(), f.token, &Query{Text: "Alpha  beta gamma", Bundle: "kb", Limit: 5, Mode: ModeWord})
	require.NoError(t, err)
	assert.Equal(t, 2, rr.calls, "another query is asked")
	assert.Equal(t, modeFTS+rerankSuffix, other.Mode)
	otherPaths, _ := pathsAndScores(other)
	assert.NotEqual(t, paths, otherPaths, "this call's order")

	// The first question once more: still the cache's, by its own scores.
	f.search(t)
	assert.Equal(t, 2, rr.calls, "the first query is still answered from the cache")

	// The span over: asked again.
	f.clock.Add(time.Hour.Nanoseconds())
	f.search(t)
	assert.Equal(t, 3, rr.calls, "past the span the reranker is asked")

	// The cache off: every search is a call.
	f.svc.search.rerankCache = nil
	f.search(t)
	f.search(t)
	assert.Equal(t, 5, rr.calls)
}

func TestASearchAsksTheRerankerAgainWhenACandidateChanged(t *testing.T) {
	rr := &fakeReranker{order: []int{2, 0, 1}}
	f := cachedFixture(t, rr)
	f.search(t)
	f.search(t)
	assert.Equal(t, 1, rr.calls)

	// A concept written again stands at another version: the key is another, though the hits are the same.
	rr.order = []int{0, 1, 2}
	_, _, err := f.svc.PutConcept(t.Context(), f.token, "kb", "a", "---\ntype: Note\n---\nalpha alpha alpha\n")
	require.NoError(t, err)
	res := f.search(t)
	assert.Equal(t, 2, rr.calls, "a version change is asked")
	assert.Equal(t, modeFTS+rerankSuffix, res.Mode)
	paths, _ := pathsAndScores(res)
	assert.Equal(t, []string{"a", "b", "c"}, paths, "this call's order")

	f.search(t)
	assert.Equal(t, 2, rr.calls, "and the new versions are cached")
}

func TestACachedAnswerLeavesTheBreakerAndTheFallbackAsTheyWere(t *testing.T) {
	rr := &fakeReranker{order: []int{2, 0, 1}}
	f := cachedFixture(t, rr)
	f.search(t)
	assert.Equal(t, 1, rr.calls)

	// A 4xx leaves the breaker closed: the reranker failed, the leg's order answers, and nothing is stored.
	rr.err = errors.New("rerank: status 400")
	failed := f.search(t)
	assert.Equal(t, 2, rr.calls)
	assert.Equal(t, "reranker failed: rerank fake-reranker: rerank: status 400", failed.Fallback)
	assert.Equal(t, modeFTS, failed.Mode, "the search's own order stands")
	f.search(t)
	assert.Equal(t, 3, rr.calls, "a failed call stored nothing: asked again, the fallback again")
	assert.Zero(t, f.failures(), "a 4xx opens no breaker")

	// A failure time can change opens the breaker: the next search inside the pause asks nothing, cache or not.
	rr.err = context.DeadlineExceeded
	f.search(t)
	assert.Equal(t, 4, rr.calls)
	assert.EqualValues(t, 1, f.failures())
	f.clock.Add(5 * time.Second.Nanoseconds())
	res := f.search(t)
	assert.Equal(t, 4, rr.calls, "inside the pause the reranker is asked nothing")
	assert.True(t, len(res.Fallback) > 0 && res.Fallback[:17] == "reranker not asked", "the pause's reason answers: %q", res.Fallback)

	// The pause over, the probe is a miss — the failures stored nothing — and the answer closes the breaker.
	rr.err, rr.order = nil, []int{1, 2, 0}
	f.clock.Store(f.began.Add(providerPause).UnixNano())
	res = f.search(t)
	assert.Equal(t, 5, rr.calls, "the probe asked once")
	assert.Equal(t, modeFTS+rerankSuffix, res.Mode)

	// A hit is no call: the breaker records nothing, and stays closed with its count as it was.
	f.search(t)
	assert.Equal(t, 5, rr.calls)
	assert.Zero(t, f.failures())
	assert.Equal(t, modeFTS+rerankSuffix, f.search(t).Mode)
}

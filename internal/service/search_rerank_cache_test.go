package service

import (
	"context"
	"errors"
	"strings"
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
	for i := range res.Hits {
		paths = append(paths, res.Hits[i].Path)
		scores = append(scores, res.Hits[i].Score)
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
	before := f.search(t)
	f.search(t)
	assert.Equal(t, 1, rr.calls)

	// A concept written again stands at another version: the key is another, though the hits are the same.
	rr.order = []int{0, 1, 2}
	_, _, err := f.svc.PutConcept(t.Context(), f.token, "kb", "a", "---\ntype: Note\n---\nalpha one beta two\n")
	require.NoError(t, err)
	res := f.search(t)
	assert.Equal(t, 2, rr.calls, "a version change is asked")
	assert.Equal(t, modeFTS+rerankSuffix, res.Mode)
	paths, scores := pathsAndScores(res)
	assert.ElementsMatch(t, []string{"a", "b", "c"}, paths, "the same three candidates")
	_, oldScores := pathsAndScores(before)
	assert.InDeltaSlice(t, []float32{0.9, 0.8, 0.7}, scores, 1e-6, "this call's scores, descending")
	_ = oldScores

	f.search(t)
	assert.Equal(t, 2, rr.calls, "and the new versions are cached")
}

// searchText is one search by the words for the text given.
func (f *rerankBreakerFixture) searchText(t *testing.T, text string) *Result {
	t.Helper()
	res, err := f.svc.Search(t.Context(), f.token, &Query{Text: text, Bundle: "kb", Limit: 5, Mode: ModeWord})
	require.NoError(t, err)
	return res
}

func TestACachedAnswerLeavesTheBreakerAndTheFallbackAsTheyWere(t *testing.T) {
	rr := &fakeReranker{order: []int{2, 0, 1}}
	f := cachedFixture(t, rr)
	f.search(t)
	assert.Equal(t, 1, rr.calls)

	// Another question, and a 4xx: the breaker stays closed, the reranker failed, the leg's order answers,
	// and nothing is stored — asked again, the fallback again.
	rr.err = errors.New("rerank: status 400")
	const asked = "Alpha  beta gamma"
	failed := f.searchText(t, asked)
	assert.Equal(t, 2, rr.calls)
	assert.Equal(t, "reranker failed: rerank fake-reranker: rerank: status 400", failed.Fallback)
	assert.Equal(t, modeFTS, failed.Mode, "the search's own order stands")
	f.searchText(t, asked)
	assert.Equal(t, 3, rr.calls, "a failed call stored nothing")
	assert.Zero(t, f.failures(), "a 4xx opens no breaker")

	// A failure time can change opens the breaker: inside the pause the next search asks nothing, cache or not.
	const timedOut = "alpha beta gamma!"
	rr.err = context.DeadlineExceeded
	f.searchText(t, timedOut)
	assert.Equal(t, 4, rr.calls)
	assert.EqualValues(t, 1, f.failures())
	f.clock.Add(5 * time.Second.Nanoseconds())
	res := f.searchText(t, timedOut)
	assert.Equal(t, 4, rr.calls, "inside the pause the reranker is asked nothing")
	assert.True(t, strings.HasPrefix(res.Fallback, "reranker not asked"), "the pause's reason answers: %q", res.Fallback)

	// The pause over, the probe is a miss — the failures stored nothing — and the answer closes the breaker.
	rr.err, rr.order = nil, []int{1, 2, 0}
	f.clock.Store(f.began.Add(providerPause).UnixNano())
	res = f.searchText(t, timedOut)
	assert.Equal(t, 5, rr.calls, "the probe asked once")
	assert.Equal(t, modeFTS+rerankSuffix, res.Mode)

	// A hit is no call: the breaker records nothing and stays closed with its count as it was.
	res = f.search(t)
	assert.Equal(t, 5, rr.calls, "the first question again: the cache answers")
	assert.Equal(t, modeFTS+rerankSuffix, res.Mode)
	f.searchText(t, timedOut)
	assert.Equal(t, 5, rr.calls, "the probe's answer is cached too")
	assert.Zero(t, f.failures())
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
}

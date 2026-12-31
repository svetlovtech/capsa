package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
)

// Unit: the reranker's cache keeps scores by a digest of the reranker's name, the query and the candidates in
// their order. Anything that would change the call changes the key; the entry is the scores alone, copied both
// ways; an entry lives for the span and the least recently used goes at the bound. No server: the cache alone.

// cacheFixture is a cache of an hour whose clock is the test's.
func cacheFixture(t *testing.T) (*rerankCache, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	c := newRerankCache(time.Hour)
	c.now = func() time.Time { return now }
	return c, &now
}

func cacheCandidates() []store.Hit {
	return []store.Hit{
		{BundleSlug: "kb", Path: "a", Ord: 0, Version: 3},
		{BundleSlug: "kb", Path: "b", Ord: 1, Version: 1},
	}
}

func TestRerankCacheAnswersTheSameScoresOnce(t *testing.T) {
	c, _ := cacheFixture(t)
	scores := []rerank.Score{{Index: 1, Value: 0.9}, {Index: 0, Value: 0.4}}
	cand := cacheCandidates()
	key := rerankKey("rerank:m", "query", cand)
	c.put(key, scores)

	got, ok := c.get(key)
	require.True(t, ok, "a hit")
	assert.Equal(t, scores, got, "the stored scores")
	assert.Equal(t, 1, c.len())

	// A copy both ways: a caller changing what it was given changes nothing the next hit answers.
	got[0].Value = 0.1
	scores[1].Value = 0.7
	again, ok := c.get(key)
	require.True(t, ok)
	assert.Equal(t, []rerank.Score{{Index: 1, Value: 0.9}, {Index: 0, Value: 0.4}}, again)

	_, ok = c.get(rerankKey("rerank:m", "another query", cand))
	assert.False(t, ok, "another query is a miss")
	_, ok = c.get(rerankKey("rerank:other", "query", cand))
	assert.False(t, ok, "another reranker is a miss")
}

func TestRerankCacheKeyMovesWithWhatWouldChangeTheCall(t *testing.T) {
	c, _ := cacheFixture(t)
	base := rerankKey("rerank:m", "query", cacheCandidates())
	c.put(base, []rerank.Score{{Index: 0, Value: 0.9}})

	cases := map[string][]store.Hit{
		"a version change":       {{BundleSlug: "kb", Path: "a", Ord: 0, Version: 4}, {BundleSlug: "kb", Path: "b", Ord: 1, Version: 1}},
		"another place":          {{BundleSlug: "kb", Path: "a", Ord: 1, Version: 3}, {BundleSlug: "kb", Path: "b", Ord: 1, Version: 1}},
		"another path":           {{BundleSlug: "kb", Path: "c", Ord: 0, Version: 3}, {BundleSlug: "kb", Path: "b", Ord: 1, Version: 1}},
		"another bundle":         {{BundleSlug: "other", Path: "a", Ord: 0, Version: 3}, {BundleSlug: "kb", Path: "b", Ord: 1, Version: 1}},
		"another order":          {{BundleSlug: "kb", Path: "b", Ord: 1, Version: 1}, {BundleSlug: "kb", Path: "a", Ord: 0, Version: 3}},
		"one candidate the more": {{BundleSlug: "kb", Path: "a", Ord: 0, Version: 3}, {BundleSlug: "kb", Path: "b", Ord: 1, Version: 1}, {BundleSlug: "kb", Path: "c", Ord: 0, Version: 1}},
	}
	for name, cand := range cases {
		t.Run(name, func(t *testing.T) {
			_, ok := c.get(rerankKey("rerank:m", "query", cand))
			assert.False(t, ok, "a miss")
		})
	}
	// No boundary of two fields makes two inputs one: a query's text ending where a candidate's path would begin.
	a := rerankKey("m", "x", []store.Hit{{BundleSlug: "kb", Path: "a", Version: 1}})
	b := rerankKey("m", "x\u0000kb\u0000a", []store.Hit{{BundleSlug: "kb", Path: "a", Version: 1}})
	assert.NotEqual(t, a, b)
	_, ok := c.get(base)
	assert.True(t, ok, "the key as it was still answers")
}

func TestRerankCacheForgetsAnEntryPastItsSpan(t *testing.T) {
	c, now := cacheFixture(t)
	key := rerankKey("rerank:m", "query", cacheCandidates())
	c.put(key, []rerank.Score{{Index: 0, Value: 0.9}})
	*now = now.Add(59 * time.Minute)
	_, ok := c.get(key)
	assert.True(t, ok, "inside the hour")
	*now = now.Add(time.Minute)
	_, ok = c.get(key)
	assert.False(t, ok, "the hour over: a miss")
	assert.Zero(t, c.len(), "and the entry is gone")
	c.put(key, []rerank.Score{{Index: 0, Value: 0.8}})
	_, ok = c.get(key)
	assert.True(t, ok, "stored again under the same key")
	assert.Equal(t, 1, c.len())
}

func TestRerankCacheKeepsTheBound(t *testing.T) {
	c, _ := cacheFixture(t)
	hit := cacheCandidates()[:1]
	key := func(i int) [32]byte {
		return rerankKey("rerank:m", "query", append(append([]store.Hit{}, hit...), store.Hit{Path: "p", Ord: i}))
	}
	for i := range rerankCacheEntries {
		c.put(key(i), []rerank.Score{{Index: 0, Value: 0.9}})
	}
	require.Equal(t, rerankCacheEntries, c.len())
	// A read keeps an entry: the first one, read now, outlives the bound.
	_, ok := c.get(key(0))
	require.True(t, ok)
	c.put(key(rerankCacheEntries), []rerank.Score{{Index: 0, Value: 0.9}})
	assert.Equal(t, rerankCacheEntries, c.len(), "the bound stands")
	_, ok = c.get(key(0))
	assert.True(t, ok, "the one read lately stays")
	_, ok = c.get(key(1))
	assert.False(t, ok, "the least recently used went")
	_, ok = c.get(key(rerankCacheEntries))
	assert.True(t, ok, "the new one is in")
}

func TestARerankCacheOfNoSpanAnswersNothing(t *testing.T) {
	c := newRerankCache(0)
	key := rerankKey("rerank:m", "query", cacheCandidates())
	_, ok := c.get(key)
	assert.False(t, ok, "a span of zero answers nothing")
	c.put(key, nil)
	_, ok = c.get(key)
	assert.False(t, ok, "an entry is past its span at once")
}

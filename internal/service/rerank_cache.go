package service

// The reranker's cache: the scores a reranker gave a query over its candidates, asked once while the candidates'
// versions stand.

import (
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
)

// rerankCacheEntries is how many answers the cache keeps: 4,096, as the query vectors' cache keeps vectors —
// the scores of twenty candidates each, under 1 MB a process.
const rerankCacheEntries = 4096

// rerankCache keeps the scores the reranker gave a query over its candidates, so the same question asked again
// while the candidates' versions stand costs no call. The key is a digest of what decides the answer: the
// reranker's name, the query's text and the candidates in their order — a chunk's bundle, path, place and
// version. The entry is the scores alone: no text is kept, and nothing of it reaches a log line. A hit answers
// the scores the call would have and nothing more — the breaker is asked before the cache and records a call
// alone, a failed call stores nothing, and the floor and the cut to the limit run on every answer. An entry
// lives for the cache's span from the hour it was stored; at the bound the least recently used goes first.
type rerankCache struct {
	span time.Duration
	now  func() time.Time
	mu   sync.Mutex
	// items is by the key; recent orders the same elements, the most recently used at the front.
	items  map[[sha256.Size]byte]*list.Element
	recent *list.List
}

type rerankItem struct {
	key    [sha256.Size]byte
	scores []rerank.Score
	at     time.Time
}

// newRerankCache makes a cache whose entries live for span; the clock is the search's.
func newRerankCache(span time.Duration) *rerankCache {
	return &rerankCache{span: span, now: time.Now,
		items: make(map[[sha256.Size]byte]*list.Element, rerankCacheEntries), recent: list.New()}
}

// rerankKey is the digest of an answer's inputs: the reranker's name, the query's text and the candidates in their
// order, each by its bundle, path, place and version — the version of the concept standing behind the chunk, so a
// write makes another key. Every field is written behind its length: no two inputs share a digest by a boundary.
func rerankKey(name, query string, cand []store.Hit) [sha256.Size]byte {
	h := sha256.New()
	var n [8]byte
	field := func(s string) {
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	number := func(v int) {
		binary.BigEndian.PutUint64(n[:], uint64(v)) //nolint:gosec // G115: a chunk's place and a version are counts, never negative
		h.Write(n[:])
	}
	field(name)
	field(query)
	for i := range cand {
		field(cand[i].BundleSlug)
		field(cand[i].Path)
		number(cand[i].Ord)
		number(cand[i].Version)
	}
	var key [sha256.Size]byte
	copy(key[:], h.Sum(nil))
	return key
}

// get answers a copy of the stored scores when the key stands and is young enough; an entry past its span is
// forgotten on the read that finds it.
func (c *rerankCache) get(key [sha256.Size]byte) ([]rerank.Score, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	item := el.Value.(*rerankItem)
	if c.now().Sub(item.at) >= c.span {
		c.recent.Remove(el)
		delete(c.items, key)
		return nil, false
	}
	c.recent.MoveToFront(el)
	return slices.Clone(item.scores), true
}

// put stores a copy of the scores under the key, at the front; the least recently used entry goes at the bound.
func (c *rerankCache) put(key [sha256.Size]byte, scores []rerank.Score) {
	item := &rerankItem{key: key, scores: slices.Clone(scores), at: c.now()}
	c.mu.Lock()
	defer c.mu.Unlock()
	// Two misses of one key can land together: the earlier element goes before the new one takes its place, or
	// it stays in the list as an orphan whose eviction takes the live entry's slot.
	if old, ok := c.items[key]; ok {
		c.recent.Remove(old)
	}
	c.items[key] = c.recent.PushFront(item)
	for len(c.items) > rerankCacheEntries {
		oldest := c.recent.Back()
		if oldest == nil {
			break
		}
		c.recent.Remove(oldest)
		delete(c.items, oldest.Value.(*rerankItem).key)
	}
}

// len is how many entries stand: a count, for a test.
func (c *rerankCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

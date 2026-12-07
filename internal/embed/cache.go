package embed

// A cache of query vectors: the one round trip a repeated search can skip.

import (
	"container/list"
	"context"
	"crypto/sha256"
	"math"
	"strings"
	"sync"
	"sync/atomic"
)

// DefaultQueryCacheEntries is how many query vectors a provider keeps: 4,096
// vectors of 1024 dimensions in fp16 (2,048 B a vector) is 8 MB a process,
// plus about a hundred bytes of bookkeeping each. The researcher proposed
// 1,024 in float32 at the same RAM (retrieval-cost-and-quality.md §3.H).
const DefaultQueryCacheEntries = 4096

// Cached is a Provider that keeps the vectors of the queries it was asked
// for, so that a search repeated while nothing changed is not sent to the
// provider again: one round trip less — about 0.4 s on a local model and
// 1.3 s hosted for the 8B one (docs/design.md §4.4) — and the call's price.
//
// What it holds is a vector, never an answer: the bundle restriction and
// every filter still run on each search, and nothing of the cache reaches a
// log — only the counts (Stats). Documents are not cached (they pass
// straight through): a document's vector is reused where it is stored, by
// the chunk-level reuse of a write. There is no time-to-live: a vector does
// not go stale, and a model switch is another key.
//
// Every answer is in fp16, the first one too: a vector is rounded before it
// is returned and again when it is read back, so a query's answer is the
// same the first time and every time after — and the search, which widens
// each coordinate to the f32 the graph's index takes, could not have told
// the difference.
//
// The key is the model's name, the query's kind and the normalised text —
// trimmed, white space collapsed, case kept (the model sees the text as
// sent); not Unicode-normalised, which would need a dependency the module
// does not take. The vectors are kept in fp16: it holds twice the entries
// in the RAM, and an fp16 value widens to f32 exactly, so the graph's
// index is asked with the vector the cache holds.
type Cached struct {
	p      Provider
	n      int
	mu     sync.Mutex
	items  map[[sha256.Size]byte]*list.Element
	recent *list.List // front: the most recently used; back: the first to go
	hits   atomic.Int64
	misses atomic.Int64
}

// cacheItem is one cached query vector: its key and its coordinates in fp16.
type cacheItem struct {
	key [sha256.Size]byte
	vec []uint16
}

// NewCached wraps p with a cache of up to n query vectors (n of 1 or less
// disables the cache: every call goes to p). Name and Dim are p's.
func NewCached(p Provider, n int) *Cached {
	return &Cached{p: p, n: n, items: make(map[[sha256.Size]byte]*list.Element, n), recent: list.New()}
}

// Name identifies the wrapped provider.
func (c *Cached) Name() string { return c.p.Name() }

// Dim returns the wrapped provider's vector size.
func (c *Cached) Dim() int { return c.p.Dim() }

// Inner is the wrapped provider.
func (c *Cached) Inner() Provider { return c.p }

// Stats is how many query vectors the cache answered and how many it asked
// the provider for: counts, never a text or a vector.
func (c *Cached) Stats() (hits, misses int64) {
	return c.hits.Load(), c.misses.Load()
}

// Embed answers the queries it has seen from the cache and asks p for the
// rest, in one call; documents go to p as they are.
func (c *Cached) Embed(ctx context.Context, texts []string, kind Kind) ([][]float32, error) {
	if c.n <= 0 || kind != Query || len(texts) == 0 {
		return c.p.Embed(ctx, texts, kind) //nolint:wrapcheck // the provider's error as it is: a wrapper must not change what the caller reads from it
	}
	model := c.p.Name()
	out := make([][]float32, len(texts))
	var missing []int
	var missingTexts []string
	for i, text := range texts {
		if v, ok := c.lookup(cacheKey(model, text, kind)); ok {
			out[i] = v
			continue
		}
		missing = append(missing, i)
		missingTexts = append(missingTexts, text)
	}
	if len(missing) > 0 {
		vecs, err := c.p.Embed(ctx, missingTexts, kind)
		if err != nil {
			return nil, err //nolint:wrapcheck // the provider's error, as the caller would have had it without the cache
		}
		for j, v := range vecs {
			out[missing[j]] = fromFP16(toFP16(v))
			c.remember(cacheKey(model, missingTexts[j], kind), v)
		}
	}
	return out, nil
}

// lookup returns a copy of a cached vector, and marks it recently used.
// A copy: a caller is free to change what it was given.
func (c *Cached) lookup(key [sha256.Size]byte) ([]float32, bool) {
	c.mu.Lock()
	el, ok := c.items[key]
	if ok {
		c.recent.MoveToFront(el)
	}
	c.mu.Unlock()
	c.count(ok)
	if !ok {
		return nil, false
	}
	return fromFP16(el.Value.(*cacheItem).vec), true
}

// remember keeps a vector, evicting the least recently used past the bound.
func (c *Cached) remember(key [sha256.Size]byte, v []float32) {
	item := &cacheItem{key: key, vec: toFP16(v)}
	c.mu.Lock()
	// Two misses of one text can land together: the earlier element goes
	// before the new one takes its place, or it would stay in the list as
	// an orphan and its eviction would take the live entry's slot.
	if old, ok := c.items[key]; ok {
		c.recent.Remove(old)
	}
	c.items[key] = c.recent.PushFront(item)
	for len(c.items) > c.n {
		oldest := c.recent.Back()
		if oldest == nil {
			break
		}
		c.recent.Remove(oldest)
		delete(c.items, oldest.Value.(*cacheItem).key)
	}
	c.mu.Unlock()
}

// count books a lookup. A miss is counted once per text not found.
func (c *Cached) count(hit bool) {
	if hit {
		c.hits.Add(1)
	} else {
		c.misses.Add(1)
	}
}

// cacheKey is what a cached vector answers to: the model, the kind and the
// normalised text, hashed.
func cacheKey(model, text string, kind Kind) [sha256.Size]byte {
	h := sha256.New()
	h.Write([]byte(model))
	h.Write([]byte{0})
	h.Write([]byte{kindCode(kind)})
	h.Write([]byte{0})
	h.Write([]byte(normaliseQuery(text)))
	var key [sha256.Size]byte
	copy(key[:], h.Sum(nil))
	return key
}

// kindCode is a query kind as one byte of the key: 0 a query, 1 a document.
func kindCode(kind Kind) byte {
	if kind == Document {
		return 1
	}
	return 0
}

// normaliseQuery is a query as the cache compares them: trimmed, with runs
// of white space one space. Case is kept — the model sees the text as sent.
func normaliseQuery(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// toFP16 is a vector in IEEE 754 binary16.
func toFP16(v []float32) []uint16 {
	out := make([]uint16, len(v))
	for i, x := range v {
		out[i] = float32ToFP16(x)
	}
	return out
}

// fromFP16 is a vector back from binary16.
func fromFP16(v []uint16) []float32 {
	out := make([]float32, len(v))
	for i, h := range v {
		out[i] = fp16ToFloat32(h)
	}
	return out
}

// float32ToFP16 rounds a float32 to the nearest binary16, ties to even; a
// magnitude too large for binary16 is an infinity, one too small a zero.
func float32ToFP16(f float32) uint16 {
	b := math.Float32bits(f)
	sign := uint16(b>>16) & 0x8000
	exp := int32(b>>23) & 0xff
	man := b & 0x7fffff
	switch exp {
	case 0xff: // an infinity or a NaN
		return sign | 0x7c00 | uint16(man>>13)
	case 0: // a float32 zero or subnormal: below binary16's range
		return sign
	}
	return sign | fp16Rounded(exp-127+15, man)
}

// fp16Rounded rounds the biased binary16 exponent and the float32 mantissa
// of a finite non-zero value into its sixteen bits, ties to even: too large
// an exponent an infinity, below half the smallest subnormal a zero, the
// subnormal range on its ten mantissa bits, the normal range on thirteen.
func fp16Rounded(e int32, man uint32) uint16 {
	if e >= 0x1f {
		return 0x7c00
	}
	if e < -10 { // below half the smallest subnormal (2^-25): a signed zero
		return 0
	}
	if e <= 0 { // a binary16 subnormal
		return fp16Subnormal(e, man)
	}
	ret, rem := man>>13, man&0x1fff
	if rem > 0x1000 || (rem == 0x1000 && ret&1 == 1) {
		ret++
		if ret == 0x400 { // the mantissa rounded up into the exponent
			ret, e = 0, e+1
			if e >= 0x1f {
				return 0x7c00
			}
		}
	}
	return uint16(e)<<10 | uint16(ret) //nolint:gosec // G115: e is a biased binary16 exponent under 0x1f here, ret at most 0x3ff
}

// fp16Subnormal rounds a float32 that lands in binary16's subnormal range on
// the format's ten mantissa bits, ties to even.
func fp16Subnormal(e int32, man uint32) uint16 {
	m, shift := man|0x800000, uint32(14-e) //nolint:gosec // G115: e in -10..0 here, so 14-e is 14 to 24
	ret, rem, half := m>>shift, m&((1<<shift)-1), uint32(1)<<(shift-1)
	if rem > half || (rem == half && ret&1 == 1) {
		ret++
	}
	return uint16(ret) //nolint:gosec // G115: ret is at most 0x400 here, a subnormal's ten bits
}

// fp16ToFloat32 is a binary16 as a float32: exact, binary16 being a part of
// the float32 format.
func fp16ToFloat32(h uint16) float32 {
	sign := uint32(h&0x8000) << 16
	exp, man := uint32(h>>10)&0x1f, uint32(h&0x3ff)
	switch exp {
	case 0x1f:
		return math.Float32frombits(sign | 0x7f800000 | man<<13)
	case 0:
		if man == 0 {
			return math.Float32frombits(sign)
		}
		e := int32(-14)
		for man&0x400 == 0 {
			man, e = man<<1, e-1
		}
		return math.Float32frombits(sign | uint32(e+127)<<23 | (man&0x3ff)<<13)
	}
	return math.Float32frombits(sign | (exp-15+127)<<23 | man<<13)
}

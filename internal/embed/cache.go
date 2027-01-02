package embed

import (
	"container/list"
	"context"
	"crypto/sha256"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultQueryCacheEntries is how many query vectors a provider keeps: 4,096 vectors of 1024 dimensions in fp16
// are 8 MB a process.
const DefaultQueryCacheEntries = 4096

// Cached is a Provider that keeps the vectors of the queries it was asked for, so a search repeated while nothing
// changed costs no round trip. It holds a vector, never an answer: the bundle restriction and every filter run on
// each search, and only the counts (stats) reach a log. Documents pass through. The key is the model's name, the
// kind and the normalised text (trimmed, white space collapsed, case kept), so a model switch is another key and
// nothing goes stale. Every vector is rounded to fp16 before it is stored, the first answer too, so a query's
// answer is the same the first time and every time after.
type Cached struct {
	p      Provider
	n      int
	mu     sync.Mutex
	items  map[[sha256.Size]byte]*list.Element
	recent *list.List // front: the most recently used; back: the first to go
	hits   atomic.Int64
	misses atomic.Int64
}

type cacheItem struct {
	key [sha256.Size]byte
	vec []uint16
}

// NewCached wraps p with a cache of up to n query vectors; n of 1 or less disables it.
func NewCached(p Provider, n int) *Cached {
	return &Cached{p: p, n: n, items: make(map[[sha256.Size]byte]*list.Element, n), recent: list.New()}
}

// Name identifies the wrapped provider.
func (c *Cached) Name() string { return c.p.Name() }

// Dim returns the wrapped provider's vector size.
func (c *Cached) Dim() int { return c.p.Dim() }

// Timeout is how long one of the wrapped provider's requests gets; zero where it names no time.
func (c *Cached) Timeout() time.Duration {
	timeout, _ := TimeoutOf(c.p)
	return timeout
}

// Inner is the wrapped provider.
func (c *Cached) Inner() Provider { return c.p }

// Stats is how many query vectors the cache answered and how many it asked the provider for: counts, never a text.
func (c *Cached) stats() (hits, misses int64) {
	return c.hits.Load(), c.misses.Load()
}

// Embed answers the queries it has seen from the cache and asks p for the rest in one call; documents go to p as they are.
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
	if len(missing) == 0 {
		requests.With(outcomeCached).Inc()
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

// Modalities is the wrapped provider's declaration.
func (c *Cached) Modalities() Modality { return modalitiesOf(c.p) }

// EmbedImage answers the pictures it has seen from the cache and asks the wrapped provider for the rest, when it takes
// them. A picture's vector is a document's — under one model the same bytes are the same vector — so every picture is
// cached, where a text's documents pass through. The key is the model's name, the media type and the bytes' hash: the
// cache holds a key and a vector, never the bytes and never a text. With the cache disabled everything goes to p.
func (c *Cached) EmbedImage(ctx context.Context, images []Image) ([][]float32, error) {
	inner, ok := ImageEmbedderOf(c.p)
	if !ok {
		return nil, ErrNoImage
	}
	if c.n <= 0 || len(images) == 0 {
		return inner.EmbedImage(ctx, images) //nolint:wrapcheck // the provider's error, as the caller would have had it without the cache
	}
	model := c.p.Name()
	out := make([][]float32, len(images))
	var missing []int
	var ask []Image
	for i, img := range images {
		if v, ok := c.lookup(imageKey(model, img)); ok {
			out[i] = v
			continue
		}
		missing = append(missing, i)
		ask = append(ask, img)
	}
	if len(missing) == 0 {
		requests.With(outcomeCached).Inc()
	}
	if len(missing) > 0 {
		vecs, err := inner.EmbedImage(ctx, ask)
		if err != nil {
			return nil, err //nolint:wrapcheck // the provider's error, as the caller would have had it without the cache
		}
		for j, v := range vecs {
			out[missing[j]] = fromFP16(toFP16(v))
			c.remember(imageKey(model, ask[j]), v)
		}
	}
	return out, nil
}

// lookup returns a copy of a cached vector, since a caller may change what it was given, and marks it recently used.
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

func (c *Cached) remember(key [sha256.Size]byte, v []float32) {
	item := &cacheItem{key: key, vec: toFP16(v)}
	c.mu.Lock()
	// Two misses of one text can land together: the earlier element goes before the new one takes its place, or it
	// stays in the list as an orphan whose eviction takes the live entry's slot.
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

func (c *Cached) count(hit bool) {
	cacheLookups.With().Inc()
	if hit {
		c.hits.Add(1)
		cacheHits.With().Inc()
	} else {
		c.misses.Add(1)
	}
}

// cacheKey is what a cached vector answers to: the model, the kind and the normalised text, hashed.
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

// imageKey is what a cached picture's vector answers to: the model, the media type and the bytes, hashed.
func imageKey(model string, img Image) [sha256.Size]byte {
	h := sha256.New()
	h.Write([]byte(model))
	h.Write([]byte{0, 2})
	h.Write([]byte(img.MediaType))
	h.Write([]byte{0})
	h.Write(img.Data)
	var key [sha256.Size]byte
	copy(key[:], h.Sum(nil))
	return key
}

func kindCode(kind Kind) byte {
	if kind == Document {
		return 1
	}
	return 0
}

// normaliseQuery is a query as the cache compares them: trimmed, runs of white space one space; case is kept, as the model sees the text.
func normaliseQuery(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func toFP16(v []float32) []uint16 {
	out := make([]uint16, len(v))
	for i, x := range v {
		out[i] = float32ToFP16(x)
	}
	return out
}

func fromFP16(v []uint16) []float32 {
	out := make([]float32, len(v))
	for i, h := range v {
		out[i] = fp16ToFloat32(h)
	}
	return out
}

// float32ToFP16 rounds a float32 to the nearest binary16, ties to even; a magnitude too large is an infinity, one too small a zero.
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

// fp16Rounded packs the biased binary16 exponent and the float32 mantissa of a finite non-zero value into its sixteen bits, ties to even.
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

func fp16Subnormal(e int32, man uint32) uint16 {
	m, shift := man|0x800000, uint32(14-e) //nolint:gosec // G115: e in -10..0 here, so 14-e is 14 to 24
	ret, rem, half := m>>shift, m&((1<<shift)-1), uint32(1)<<(shift-1)
	if rem > half || (rem == half && ret&1 == 1) {
		ret++
	}
	return uint16(ret) //nolint:gosec // G115: ret is at most 0x400 here, a subnormal's ten bits
}

// fp16ToFloat32 is a binary16 as a float32: exact, binary16 being a part of the float32 format.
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

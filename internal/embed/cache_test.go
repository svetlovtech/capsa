package embed

import (
	"context"
	"math"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	queryDeploy      = "deploy"
	queryHowToDeploy = "how to deploy"
)

// countingProvider is the Fake behind a counter: how many texts reached it.
type countingProvider struct {
	*Fake
	calls atomic.Int32
}

func (p *countingProvider) Embed(ctx context.Context, texts []string, kind Kind) ([][]float32, error) {
	p.calls.Add(int32(len(texts)))
	return p.Fake.Embed(ctx, texts, kind)
}

func newCounting() (*countingProvider, *Cached) {
	p := &countingProvider{Fake: NewFake(1024)}
	return p, NewCached(p, 3)
}

// A hit skips the provider, a miss asks it, and the vectors are the
// provider's own.
func TestQueryCacheHitsAndMisses(t *testing.T) {
	p, c := newCounting()
	v1, err := c.Embed(t.Context(), []string{queryHowToDeploy}, Query)
	require.NoError(t, err)
	assert.Equal(t, int32(1), p.calls.Load(), "a miss asks the provider")
	v2, err := c.Embed(t.Context(), []string{queryHowToDeploy}, Query)
	require.NoError(t, err)
	assert.Equal(t, int32(1), p.calls.Load(), "a hit does not")
	assert.Equal(t, v1, v2, "the cached vector is the provider's, to fp16")
	hits, misses := c.Stats()
	assert.EqualValues(t, 1, hits)
	assert.EqualValues(t, 1, misses)
	// A batch: the missing ones are asked for together, answers keep order.
	_, err = c.Embed(t.Context(), []string{queryHowToDeploy, "how to restore", queryHowToDeploy}, Query)
	require.NoError(t, err)
	assert.Equal(t, int32(2), p.calls.Load(), "one call for the one new text")
	hits, misses = c.Stats()
	assert.EqualValues(t, 3, hits)
	assert.EqualValues(t, 2, misses)
	assert.Equal(t, "fake", c.Name())
	assert.Equal(t, 1024, c.Dim())
}

// The bound evicts the least recently used; a hit keeps an entry alive.
func TestQueryCacheEvictsTheLeastRecentlyUsed(t *testing.T) {
	_, c := newCounting() // three entries
	for _, q := range []string{"a", "b", "c"} {
		_, err := c.Embed(t.Context(), []string{q}, Query)
		require.NoError(t, err)
	}
	_, err := c.Embed(t.Context(), []string{"a"}, Query) // a is used again: b is now the oldest
	require.NoError(t, err)
	_, err = c.Embed(t.Context(), []string{"d"}, Query) // evicts b
	require.NoError(t, err)
	_, err = c.Embed(t.Context(), []string{"a"}, Query)
	require.NoError(t, err)
	hits, _ := c.Stats()
	assert.EqualValues(t, 2, hits, "a survived")
	_, err = c.Embed(t.Context(), []string{"b"}, Query)
	require.NoError(t, err)
	_, misses := c.Stats()
	assert.EqualValues(t, 5, misses, "b was evicted and asked for again")
	c.mu.Lock()
	assert.Len(t, c.items, 3, "never more than the bound")
	c.mu.Unlock()
	// A bound of zero disables the cache: every call reaches the provider.
	p, off := newCounting()
	off.n = 0
	_, err = off.Embed(t.Context(), []string{"x"}, Query)
	require.NoError(t, err)
	_, err = off.Embed(t.Context(), []string{"x"}, Query)
	require.NoError(t, err)
	assert.Equal(t, int32(2), p.calls.Load())
}

// Two models do not share a cache entry: the model's name is in the key,
// so a vector made by one model is never answered for another — the same
// rule the chunk identity enforces below.
func TestQueryCacheDoesNotShareBetweenModels(t *testing.T) {
	fake := &countingProvider{Fake: NewFake(1024)}
	p := &renaming{Provider: fake, name: "model-a"}
	c := NewCached(p, 10)
	_, err := c.Embed(t.Context(), []string{queryDeploy}, Query)
	require.NoError(t, err)
	p.name = "model-b"
	_, err = c.Embed(t.Context(), []string{queryDeploy}, Query)
	require.NoError(t, err)
	assert.Equal(t, int32(2), fake.calls.Load(), "asked again for the other model")
	p.name = "model-a"
	_, err = c.Embed(t.Context(), []string{queryDeploy}, Query)
	require.NoError(t, err)
	assert.Equal(t, int32(2), fake.calls.Load(), "and the first model's vector is still there")
}

// renaming is a provider that answers to a name it can change.
type renaming struct {
	Provider
	name string
}

func (p *renaming) Name() string { return p.name }

// Documents are never cached: a document's vector is reused where it is
// stored, by the chunk-level reuse of a write.
func TestQueryCacheKeepsQueriesOnly(t *testing.T) {
	p, c := newCounting()
	for range 2 {
		_, err := c.Embed(t.Context(), []string{"the same document"}, Document)
		require.NoError(t, err)
	}
	assert.Equal(t, int32(2), p.calls.Load())
	hits, _ := c.Stats()
	assert.Zero(t, hits)
	c.mu.Lock()
	assert.Empty(t, c.items)
	c.mu.Unlock()
}

// The key is the normalised text: trimmed, white space collapsed, case
// kept — the model sees the text as sent, and "Deploy" is not "deploy" to it.
func TestQueryCacheKey(t *testing.T) {
	_, c := newCounting()
	_, err := c.Embed(t.Context(), []string{"  how   to\ndeploy "}, Query)
	require.NoError(t, err)
	_, err = c.Embed(t.Context(), []string{queryHowToDeploy}, Query)
	require.NoError(t, err)
	_, err = c.Embed(t.Context(), []string{"How to deploy"}, Query)
	require.NoError(t, err)
	hits, misses := c.Stats()
	assert.EqualValues(t, 1, hits, "white space and the ends do not count")
	assert.EqualValues(t, 2, misses, "case does")
	assert.Equal(t, queryHowToDeploy, normaliseQuery("  how \t to \n deploy \n"))
	assert.Empty(t, normaliseQuery("   "))
	// A different kind is a different key even for the same text.
	assert.NotEqual(t, cacheKey("m", "x", Query), cacheKey("m", "x", Document))
	assert.NotEqual(t, cacheKey("m", "x", Query), cacheKey("m2", "x", Query))
}

// A cached vector is a copy: what a caller does with it does not reach the
// next caller.
func TestQueryCacheHandsOutCopies(t *testing.T) {
	_, c := newCounting()
	v1, err := c.Embed(t.Context(), []string{queryDeploy}, Query)
	require.NoError(t, err)
	v1[0][0] = 99
	v2, err := c.Embed(t.Context(), []string{queryDeploy}, Query)
	require.NoError(t, err)
	assert.NotEqual(t, float32(99), v2[0][0])
}

// Many searches at once: no race, no lost entry, the bound holds.
func TestQueryCacheUnderConcurrency(t *testing.T) {
	c := NewCached(NewFake(64), 50)
	var wg sync.WaitGroup
	texts := make([]string, 200)
	for i := range texts {
		texts[i] = string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('a'+(i/676)%26))
	}
	for w := range 8 {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := range 200 {
				_, err := c.Embed(t.Context(), []string{texts[(i*7+w)%len(texts)]}, Query)
				assert.NoError(t, err)
			}
		}(w)
	}
	wg.Wait()
	c.mu.Lock()
	assert.LessOrEqual(t, len(c.items), 50)
	assert.Equal(t, len(c.items), c.recent.Len(), "the list and the map agree")
	c.mu.Unlock()
	hits, misses := c.Stats()
	assert.EqualValues(t, 8*200, hits+misses)
}

// An entry is 2 bytes a coordinate: 4,096 vectors of 1024 dimensions in
// fp16 is 8 MB, where float32 would take 16.
func TestQueryCacheKeepsFP16(t *testing.T) {
	_, c := newCounting()
	_, err := c.Embed(t.Context(), []string{queryDeploy}, Query)
	require.NoError(t, err)
	c.mu.Lock()
	var size int
	for _, el := range c.items {
		size = len(el.Value.(*cacheItem).vec) * 2
	}
	c.mu.Unlock()
	assert.Equal(t, 2*1024, size, "bytes a vector")
	assert.Equal(t, DefaultQueryCacheEntries*2*1024, 8<<20, "the default bound is 8 MB of vectors")
}

// fp16 is IEEE 754 binary16: the known codes, the round-to-nearest-even at
// the halfway points, the overflow to an infinity and the underflow to a
// zero, and an exact decode.
func TestFP16(t *testing.T) {
	for f, want := range map[float32]uint16{
		0:                             0x0000,
		float32(math.Copysign(0, -1)): 0x8000,
		1:                             0x3c00,
		-1:                            0xbc00,
		0.5:                           0x3800,
		65504:                         0x7bff, // the largest finite binary16
		0.1:                           0x2e66,
		1.5:                           0x3e00,
		2:                             0x4000,
		float32(math.Inf(1)):          0x7c00,
		float32(math.Inf(-1)):         0xfc00,
		1e-5:                          0x00a8, // a binary16 subnormal: 168 × 2^-24
	} {
		assert.Equal(t, want, float32ToFP16(f), "fp16 of %v", f)
	}
	// Exactly representable values come back equal; the others within half
	// a unit in the last place (2^-11 relative).
	for f, code := range map[float32]uint16{1: 0x3c00, -1: 0xbc00, 0.5: 0x3800, 1.5: 0x3e00, 2: 0x4000, 65504: 0x7bff} {
		assert.InDelta(t, f, fp16ToFloat32(code), 1e-9, "back from %v", f)
	}
	assert.InDelta(t, 0.1, fp16ToFloat32(0x2e66), 0.1*math.Pow(2, -11))
	assert.InDelta(t, 1e-5, fp16ToFloat32(float32ToFP16(1e-5)), 1.0/(1<<25), "a subnormal's step is absolute: 2^-25")
	// Halfway cases round to even: 2049 is halfway between 2048 and 2050.
	assert.Equal(t, uint16(0x6800), float32ToFP16(2048), "2048")
	assert.Equal(t, uint16(0x6800), float32ToFP16(2049), "2049 ties down to even")
	assert.Equal(t, uint16(0x6802), float32ToFP16(2051), "2051 ties up to even")
	assert.Equal(t, uint16(0x6801), float32ToFP16(2050), "2050")
	// Too large is an infinity; too small a signed zero.
	assert.Equal(t, uint16(0x7c00), float32ToFP16(65520))
	assert.Equal(t, uint16(0x7bff), float32ToFP16(65519.99), "just under the largest finite one")
	assert.Equal(t, uint16(0x8000), float32ToFP16(-1e-30))
	assert.Equal(t, uint16(0), float32ToFP16(1e-30))
	// The smallest subnormal and its half: 2^-25 ties to zero (even).
	assert.Equal(t, uint16(0x0001), float32ToFP16(1.0/(1<<24)))
	assert.Equal(t, uint16(0x0000), float32ToFP16(1.0/(1<<25)))
	assert.Equal(t, uint16(0x0002), float32ToFP16(3.0/(1<<25)))
	assert.InDelta(t, float32(1.0/(1<<24)), fp16ToFloat32(0x0001), 1e-9)
	// A NaN stays a NaN, its payload's top bits kept.
	assert.True(t, math.IsNaN(float64(fp16ToFloat32(float32ToFP16(float32(math.NaN()))))))
	// Random normal vectors: the round trip is within half a unit in the
	// last place (2^-11 relative), which is all fp16 promises.
	rng := rand.New(rand.NewSource(7))
	for range 10_000 {
		v := float32(rng.NormFloat64()) * float32(math.Pow(2, float64(rng.Intn(60)-30)))
		// The finite range only: past 65504 an infinity is the answer (above).
		if math.IsInf(float64(v), 0) || v == 0 || math.Abs(float64(v)) > 65504 {
			continue
		}
		back := fp16ToFloat32(float32ToFP16(v))
		// Within half a unit in the last place: relative for normals, and
		// never more than half the smallest step (2^-25) for subnormals,
		// which fp16 rounds to a step — or, below half of it, to zero.
		require.InDelta(t, v, back, math.Max(math.Abs(float64(v))*math.Pow(2, -11), math.Pow(2, -25)), "%v", v)
	}
	// The fake's vectors survive the cache within that bound.
	f := NewFake(1024)
	raw, err := f.Embed(t.Context(), []string{"deploy the harbor stack"}, Query)
	require.NoError(t, err)
	for i := range raw[0] {
		assert.InDelta(t, raw[0][i], fp16ToFloat32(float32ToFP16(raw[0][i])), math.Max(math.Abs(float64(raw[0][i]))*math.Pow(2, -11), 6e-8))
	}
}

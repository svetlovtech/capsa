package storetest

// The suite of the created range on a search: the range's own cases, in both modes. The range's seed is a write of
// the test's own — no door of the store takes when a concept was first written — so each store's file gives the
// way, beside the store.

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Dater writes when a concept — named by its key, the slug of its bundle, a slash and its path — was first written:
// the test's own write on the store's server, where the store reads the clock at a write and nothing else sets it.
type Dater func(tb testing.TB, st store.Store, key string, at time.Time)

// Dated gives a test an empty store and the way a created time is written on it.
type Dated func(tb testing.TB) (store.Store, Dater)

// datedBase is where a dated litter's year starts.
var datedBase = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

// datedYear is how long a dated litter's writes are spread over.
const datedYear = 365 * 24 * time.Hour

// datedAt is when concept i of n was first written: the year's share
// (7i mod n) — 7 shares no factor with a litter's size, so the shares are a
// permutation and any stretch of the year keeps its share of the ranking.
func datedAt(i, n int) time.Time {
	return datedBase.Add(datedShare((7*i)%n, n))
}

// datedShare is the share x/n of the year, as a duration. The product is
// made in whole milliseconds: in nanoseconds a year overflows — in int64 at
// 293 shares, in uint64 at 585 — and the times land where they were not put.
func datedShare(x, n int) time.Duration {
	const yearMillis = int64(datedYear / time.Millisecond)
	return time.Duration(yearMillis*int64(x)/int64(n)) * time.Millisecond
}

// datedVec is concept i's chunk vector: as near to the query unit(0) as
// (n − i) / n — no two as near, so the exact order of the litter is i
// ascending.
func datedVec(i, n int) []float32 {
	c := float32(n-i) / float32(n)
	v := make([]float32, store.VectorDim)
	v[0] = c
	v[1+i%(store.VectorDim-1)] = float32(math.Sqrt(1 - float64(c)*float64(c)))
	return v
}

// datedPath is concept i's path.
func datedPath(i int) string { return fmt.Sprintf("notes/%05d", i) }

// datedChunk is the text of every chunk of a dated litter: the same words,
// so the word search ranks them all and ties only by the path.
func datedChunk(i int) string { return "строка номер " + datedPath(i) }

// seedDated stores n concepts of the bundle, each with one chunk made by
// "m", and writes when each was first written — the dater's write.
func seedDated(t *testing.T, r store.Store, date Dater, b *store.Bundle, n int) {
	t.Helper()
	for i := range n {
		c := seedConcept(t, r, b, &concept{path: datedPath(i), typ: typeNote, chunks: []store.ChunkInput{{Text: datedChunk(i)}}})
		seedVectors(t, r, c, "m", datedVec(i, n))
		date(t, r, b.Slug+"/"+datedPath(i), datedAt(i, n))
	}
}

// rangeOf is the range that keeps the shares [0, to) of a litter's year: the
// share `to` opens at the instant its bound stops a millisecond short of.
func rangeOf(n, to int) (after, before time.Time) {
	return datedBase.Add(datedShare(0, n)), datedBase.Add(datedShare(to, n) - time.Millisecond)
}

// keptBy reports whether the filter's range keeps concept i of a litter of n.
func keptBy(i, n int, f *store.Filter) bool {
	at := datedAt(i, n)
	if !f.CreatedAfter.IsZero() && at.Before(f.CreatedAfter) {
		return false
	}
	if !f.CreatedBefore.IsZero() && at.After(f.CreatedBefore) {
		return false
	}
	return true
}

// datedModes are the store's two searches over one filter.
func datedModes(t *testing.T, r store.Store) []struct {
	name string
	run  func(f *store.Filter, limit int) ([]store.Hit, error)
} {
	t.Helper()
	return []struct {
		name string
		run  func(f *store.Filter, limit int) ([]store.Hit, error)
	}{
		{modeVector, func(f *store.Filter, limit int) ([]store.Hit, error) {
			f.EmbeddingModel = "m"
			return r.SearchVector(t.Context(), unitAt(0), f, limit)
		}},
		{"words", func(f *store.Filter, limit int) ([]store.Hit, error) {
			return r.SearchFTS(t.Context(), "строка номер", f, limit)
		}},
	}
}

// CreatedRange is the suite of the created range on a search (store.Filter.CreatedAfter, CreatedBefore): what it
// keeps, in both modes, and the token's restriction inside it.
func CreatedRange(t *testing.T, open Dated) {
	t.Helper()

	// A created range that keeps every concept leaves the answer as it was: in
	// both modes the top hits, in their order, are the search's own.
	t.Run("a range that keeps every concept changes no hit", func(t *testing.T) {
		r, date := open(t)
		kb := seedBundle(t, r, "kb")
		const concepts = 12
		seedDated(t, r, date, kb, concepts)
		after, before := rangeOf(concepts, concepts)
		for _, m := range datedModes(t, r) {
			for _, limit := range []int{concepts, concepts / 2} {
				plain, err := m.run(&store.Filter{}, limit)
				require.NoError(t, err, m.name)
				all, err := m.run(&store.Filter{CreatedAfter: after, CreatedBefore: before}, limit)
				require.NoError(t, err, m.name)
				require.Len(t, all, limit, "%s: limit %d", m.name, limit)
				assert.Equal(t, hitPaths(plain), hitPaths(all), "%s: limit %d: a range that keeps every concept", m.name, limit)
			}
		}
	})

	// A created range is a prefilter in both modes: a tenth of the year leaves
	// the tenth's concepts alone as candidates — no hit outside, whatever the
	// limit — one bound alone keeps its side, a range nothing was written in is
	// an empty answer, and the token's restriction holds inside it.
	t.Run("a search is narrowed to the created range", func(t *testing.T) {
		r, date := open(t)
		kb := seedBundle(t, r, "kb")
		ops := seedBundle(t, r, slugOps)
		const concepts = 30
		seedDated(t, r, date, kb, concepts)
		seedDated(t, r, date, ops, concepts)
		after, before := rangeOf(concepts, concepts/10)
		mid := datedBase.Add(datedYear / 2)
		noneAfter := datedBase.Add(datedYear)
		// 7 × 15 is the middle share of a litter of 30: a concept first written
		// at the bound's own instant is kept — at or after.
		require.True(t, datedAt(15, concepts).Equal(mid), "the fixture: a concept on the bound's instant")
		ranges := []struct {
			name string
			f    store.Filter
		}{
			{"a tenth of the year", store.Filter{CreatedAfter: after, CreatedBefore: before}},
			{"written since the year's middle", store.Filter{CreatedAfter: mid}},
			{"written before the year's middle", store.Filter{CreatedBefore: mid}},
		}
		for _, m := range datedModes(t, r) {
			for i := range ranges {
				rng := &ranges[i]
				hits, err := m.run(&rng.f, 50)
				require.NoError(t, err, "%s: %s", m.name, rng.name)
				require.NotEmpty(t, hits, "%s: %s", m.name, rng.name)
				// Both modes rank the litter in the order of its paths — the
				// vectors by their distance, the words by their tie — and a
				// path's two bundles by the older concept first.
				var want []string
				for i := range concepts {
					if keptBy(i, concepts, &rng.f) {
						want = append(want, datedPath(i), datedPath(i))
					}
				}
				got := hitPaths(hits)
				assert.Equal(t, want, got, "%s: %s: the kept concepts alone, in order", m.name, rng.name)
				for i := 0; i < len(hits)-1; i += 2 {
					assert.Less(t, hits[i].ConceptID, hits[i+1].ConceptID, "%s: %s: a path's two bundles, the older concept first", m.name, rng.name)
				}
				narrowed, err := m.run(&rng.f, 1)
				require.NoError(t, err, "%s: %s", m.name, rng.name)
				require.Len(t, narrowed, 1, "%s: %s: the limit", m.name, rng.name)
				assert.Contains(t, want, narrowed[0].Path, "%s: %s: the limit spends itself on a kept concept", m.name, rng.name)
				restricted, err := m.run(&store.Filter{CreatedAfter: after, CreatedBefore: before, BundleIDs: []string{ops.ID}}, 50)
				require.NoError(t, err, "%s: the restriction inside the range", m.name)
				require.Len(t, restricted, concepts/10, "%s: the restriction holds inside the range", m.name)
				for i := range restricted {
					assert.Equal(t, slugOps, restricted[i].BundleSlug, "%s: the restriction holds inside the range", m.name)
				}
			}
			hits, err := m.run(&store.Filter{CreatedAfter: noneAfter}, 50)
			require.NoError(t, err, m.name)
			assert.Empty(t, hits, "%s: a range nothing was written in", m.name)
		}
	})

	// The token's restriction holds inside a created range in both modes: with
	// a bundle named, the named one alone inside it; a bundle named outside it
	// answers as an unknown one — nothing.
	t.Run("the token's bundle restriction holds inside the created range", func(t *testing.T) {
		r, date := open(t)
		kb := seedBundle(t, r, "kb")
		ops := seedBundle(t, r, slugOps)
		const concepts = 20
		seedDated(t, r, date, kb, concepts)
		seedDated(t, r, date, ops, concepts)
		after, before := rangeOf(concepts, concepts/2)
		named := []struct {
			name string
			f    store.Filter
		}{
			{"a bundle named inside the restriction", store.Filter{BundleID: kb.ID, BundleIDs: []string{kb.ID, ops.ID}}},
			{"a bundle named outside the restriction", store.Filter{BundleID: ops.ID, BundleIDs: []string{kb.ID}}},
		}
		for _, m := range datedModes(t, r) {
			for i := range named {
				n := &named[i]
				in := n.f
				in.CreatedAfter, in.CreatedBefore = after, before
				hits, err := m.run(&in, 50)
				require.NoError(t, err, "%s: %s", m.name, n.name)
				if n.f.BundleID == ops.ID {
					assert.Empty(t, hits, "%s: %s: a foreign bundle answers as an unknown one", m.name, n.name)
					continue
				}
				require.NotEmpty(t, hits, "%s: %s", m.name, n.name)
				kept := 0
				for i := range concepts {
					if keptBy(i, concepts, &in) {
						kept++
					}
				}
				require.Len(t, hits, kept, "%s: %s: the named bundle's kept concepts alone", m.name, n.name)
				for i := range hits {
					assert.Equal(t, "kb", hits[i].BundleSlug, "%s: %s: no hit of another bundle", m.name, n.name)
				}
			}
		}
	})
}

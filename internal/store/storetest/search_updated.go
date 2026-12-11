package storetest

// The suite of the updated range on a search: store.Filter.UpdatedAfter and UpdatedBefore, the time
// of a concept's last write, in both modes. The range's seed is a write of the test's own — no door
// of the store takes when a concept was last written — so each store's file gives the way, beside
// the store, as the created range's suite does.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// updatedKeptBy reports whether the filter's updated range keeps concept i of a litter of n.
func updatedKeptBy(i, n int, f *store.Filter) bool {
	at := datedAt(i, n)
	if !f.UpdatedAfter.IsZero() && at.Before(f.UpdatedAfter) {
		return false
	}
	if !f.UpdatedBefore.IsZero() && at.After(f.UpdatedBefore) {
		return false
	}
	return true
}

// UpdatedRange is the suite of the updated range on a search: what it keeps, in both modes, and the
// token's restriction inside it. The dater writes the time of a last change, not of a first write.
func UpdatedRange(t *testing.T, open Dated) {
	t.Helper()

	// An updated range that keeps every concept leaves the answer as it was:
	// in both modes the top hits, in their order, are the search's own.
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
				all, err := m.run(&store.Filter{UpdatedAfter: after, UpdatedBefore: before}, limit)
				require.NoError(t, err, m.name)
				require.Len(t, all, limit, "%s: limit %d", m.name, limit)
				assert.Equal(t, hitPaths(plain), hitPaths(all), "%s: limit %d: a range that keeps every concept", m.name, limit)
			}
		}
	})

	// An updated range is a prefilter in both modes: a tenth of the year keeps
	// its tenth alone as candidates — no hit outside, whatever the limit — one
	// bound alone keeps its side, a range nothing was written in is an empty
	// answer, and the token's restriction holds inside it.
	t.Run("a search is narrowed to the updated range", func(t *testing.T) {
		r, date := open(t)
		kb := seedBundle(t, r, "kb")
		ops := seedBundle(t, r, slugOps)
		const concepts = 30
		seedDated(t, r, date, kb, concepts)
		seedDated(t, r, date, ops, concepts)
		after, before := rangeOf(concepts, concepts/10)
		noneAfter := datedBase.Add(datedYear)
		ranges := []struct {
			name string
			f    store.Filter
		}{
			{"a tenth of the year", store.Filter{UpdatedAfter: after, UpdatedBefore: before}},
			{"changed since the year's middle", store.Filter{UpdatedAfter: datedBase.Add(datedYear / 2)}},
			{"changed before the year's middle", store.Filter{UpdatedBefore: datedBase.Add(datedYear / 2)}},
		}
		for _, m := range datedModes(t, r) {
			for i := range ranges {
				rng := &ranges[i]
				hits, err := m.run(&rng.f, 50)
				require.NoError(t, err, "%s: %s", m.name, rng.name)
				require.NotEmpty(t, hits, "%s: %s", m.name, rng.name)
				var want []string
				for i := range concepts {
					if updatedKeptBy(i, concepts, &rng.f) {
						want = append(want, datedPath(i), datedPath(i))
					}
				}
				got := hitPaths(hits)
				assert.Equal(t, want, got, "%s: %s: the kept concepts alone", m.name, rng.name)
				narrowed, err := m.run(&rng.f, 1)
				require.NoError(t, err, "%s: %s", m.name, rng.name)
				require.Len(t, narrowed, 1, "%s: %s: the limit", m.name, rng.name)
				assert.Contains(t, want, narrowed[0].Path, "%s: %s: the limit spends itself on a kept concept", m.name, rng.name)
				restricted, err := m.run(&store.Filter{UpdatedAfter: after, UpdatedBefore: before, BundleIDs: []string{ops.ID}}, 50)
				require.NoError(t, err, "%s: the restriction inside the range", m.name)
				require.Len(t, restricted, concepts/10, "%s: the restriction holds inside the range", m.name)
				for i := range restricted {
					assert.Equal(t, slugOps, restricted[i].BundleSlug, "%s: the restriction holds inside the range", m.name)
				}
			}
			hits, err := m.run(&store.Filter{UpdatedAfter: noneAfter}, 50)
			require.NoError(t, err, m.name)
			assert.Empty(t, hits, "%s: a range nothing was written in", m.name)
		}
	})

	// The token's bundle restriction holds inside an updated range in both
	// modes: with a bundle named, the named one alone inside it; a bundle named
	// outside it answers as an unknown one — nothing.
	t.Run("the token's bundle restriction holds inside the updated range", func(t *testing.T) {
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
				in.UpdatedAfter, in.UpdatedBefore = after, before
				hits, err := m.run(&in, 50)
				require.NoError(t, err, "%s: %s", m.name, n.name)
				if n.f.BundleID == ops.ID {
					assert.Empty(t, hits, "%s: %s: a foreign bundle answers as an unknown one", m.name, n.name)
					continue
				}
				require.NotEmpty(t, hits, "%s: %s", m.name, n.name)
				for _, h := range hits {
					assert.Equal(t, n.f.BundleID, h.BundleID, "%s: %s: the named bundle alone", m.name, n.name)
				}
			}
		}
	})
}

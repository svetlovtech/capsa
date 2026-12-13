package storetest

// The suite of the updated range on a search: store.Filter.UpdatedAfter and UpdatedBefore, the time
// of a concept's last write, in both modes. The range's seed is a write of the test's own — no door
// of the store takes when a concept was last written — so each store's file gives the way, beside
// the store, as the created range's suite does. The body is search_dated.go's driver.

import (
	"testing"
	"time"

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
func UpdatedRange(t *testing.T, open DatedStore) {
	t.Helper()
	runRangeSuite(t, open, rangeBounds{
		noun:       "updated",
		sinceLabel: "changed",
		set: func(f *store.Filter, after, before time.Time) {
			f.UpdatedAfter, f.UpdatedBefore = after, before
		},
		keeps: updatedKeptBy,
	})
}

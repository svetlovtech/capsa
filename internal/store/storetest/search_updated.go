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
		get: func(f *store.Filter) (time.Time, time.Time) {
			return f.UpdatedAfter, f.UpdatedBefore
		},
	})
}

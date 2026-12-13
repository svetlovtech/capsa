package storetest

// The suite of the created range on a search: the range's own cases, in both modes. The range's seed is a write of
// the test's own — no door of the store takes when a concept was first written — so each store's file gives the
// way, beside the store. The body is search_dated.go's driver.

import (
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// CreatedRange is the suite of the created range on a search (store.Filter.CreatedAfter, CreatedBefore): what it
// keeps, in both modes, and the token's restriction inside it.
func CreatedRange(t *testing.T, open DatedStore) {
	t.Helper()
	runRangeSuite(t, open, rangeBounds{
		noun:       "created",
		sinceLabel: "written",
		set: func(f *store.Filter, after, before time.Time) {
			f.CreatedAfter, f.CreatedBefore = after, before
		},
		get: func(f *store.Filter) (time.Time, time.Time) {
			return f.CreatedAfter, f.CreatedBefore
		},
		ordered: true,
	})
}

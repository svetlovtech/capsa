package store_test

import (
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/storetest"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The searches' suite — the two searches, the literal lookup, the created
// range and a store at another width — over the HelixDB store.
func TestSuiteSearch(t *testing.T) {
	storetest.Search(t, newEmptyStore)
	storetest.CreatedRange(t, newDatedStore)
	storetest.AnotherWidth(t, atWidth)
}

// atWidth is an empty store with the vectors dim wide, on a graph whose
// indexes are built at that width: another than the first one, or none at all.
func atWidth(tb testing.TB, dim uint) store.Store {
	tb.Helper()
	c := testdb.New(tb)
	if dim > 0 {
		c = testdb.NewDim(tb, dim)
	}
	return store.NewDim(c, dim)
}

// newDatedStore is an empty store and the way a concept's created time is
// written on its graph: the test's own write, since the store reads the
// server's clock at a write and no door of it takes that time.
func newDatedStore(tb testing.TB) (store.Store, storetest.Dater) {
	tb.Helper()
	c := testdb.New(tb)
	return store.New(c), func(tb testing.TB, _ store.Store, key string, at time.Time) {
		tb.Helper()
		if _, err := c.Cypher(tb.Context(), "date_concept", "MATCH (c:Concept {key: $key}) SET c.created_at = $at",
			map[string]any{"key": key, "at": at.UnixMilli()}); err != nil {
			tb.Fatalf("the created time of a concept: %v", err)
		}
	}
}

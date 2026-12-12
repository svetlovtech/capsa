package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The read of the nearest paths holds in the home's store and in a base's database of its own alike: the suite
// runs over both, the second on a database of its own, as a base's is.
func TestSuiteNearestPaths(t *testing.T) {
	t.Run("the home's store", func(t *testing.T) { storetest.NearestPaths(t, newEmptyStore) })
	t.Run("a database of its own", func(t *testing.T) { storetest.NearestPaths(t, newOwnDatabaseStore) })
}

// newOwnDatabaseStore is a store on a database of its own, opened as the home's is: what the store of a base's
// database is. Every call is another empty database.
func newOwnDatabaseStore(tb testing.TB) store.Store {
	tb.Helper()
	return newEmptyStore(tb)
}

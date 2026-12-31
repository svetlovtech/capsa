package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The read of the nearest prefixes holds in the home's store and in a base's database of its own alike: the
// suite runs over both, the second on a database of its own, as a base's is.
func TestSuiteNearestPrefixes(t *testing.T) {
	t.Run("the home's store", func(t *testing.T) { storetest.NearestPrefixes(t, newEmptyStore) })
	t.Run("a database of its own", func(t *testing.T) { storetest.NearestPrefixes(t, newOwnDatabaseStore) })
}

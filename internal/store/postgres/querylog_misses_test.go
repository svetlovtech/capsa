package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The query log's list of what the agents asked and did not find, over the PostgreSQL store.
func TestSuiteQueryMisses(t *testing.T) {
	storetest.QueryMisses(t, newEmptyStore)
}

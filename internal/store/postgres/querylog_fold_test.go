package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite of the query log's fold and prune over the PostgreSQL store.
func TestSuiteQueryLogFold(t *testing.T) {
	storetest.QueryLogFold(t, newEmptyStore)
}

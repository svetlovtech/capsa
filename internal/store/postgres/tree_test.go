package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suites of a bundle's tree and map over the PostgreSQL store.
func TestSuiteTree(t *testing.T) {
	storetest.Tree(t, newEmptyStore)
	storetest.Map(t, newEmptyStore)
}

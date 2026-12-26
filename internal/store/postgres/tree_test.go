package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite of a bundle's tree over the PostgreSQL store.
func TestSuiteTree(t *testing.T) {
	storetest.Tree(t, newEmptyStore)
}

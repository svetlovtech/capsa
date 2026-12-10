package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// newEmptyStore is the HelixDB store on an empty graph with every index
// built — the test's alone. The suite's files by family (suite_*_test.go)
// give it to storetest, which imports the store: so they are the external
// test package. A family adds its own file and edits none.
func newEmptyStore(tb testing.TB) store.Store {
	tb.Helper()
	return store.New(testdb.New(tb))
}

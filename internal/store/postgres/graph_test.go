package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite's graph of a bundle over the PostgreSQL store.
func TestSuiteGraph(t *testing.T) {
	storetest.Graph(t, newEmptyStore)
}

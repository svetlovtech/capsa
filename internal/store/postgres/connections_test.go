package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The family of the connections, over the PostgreSQL store.
func TestSuiteConnections(t *testing.T) {
	storetest.Connections(t, newEmptyStore)
}

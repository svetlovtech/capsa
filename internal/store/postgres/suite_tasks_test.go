package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The tasks' suite over the PostgreSQL store.
func TestSuiteTasks(t *testing.T) {
	storetest.Tasks(t, newEmptyStore)
}

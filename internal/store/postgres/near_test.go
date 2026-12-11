package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite's near edges over the PostgreSQL store.
func TestSuiteNear(t *testing.T) {
	storetest.Near(t, newEmptyStore)
}

package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The core's suite over the PostgreSQL store.
func TestSuiteCore(t *testing.T) {
	storetest.Core(t, newEmptyStore)
}

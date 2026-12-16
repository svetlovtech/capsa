package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The family of the versions' retention over the PostgreSQL store.
func TestSuiteVersionsPrune(t *testing.T) {
	storetest.VersionsPrune(t, newEmptyStore)
}

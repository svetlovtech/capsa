package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The recent documents' suite over the PostgreSQL store.
func TestSuiteRecent(t *testing.T) {
	storetest.Recent(t, newEmptyStore)
}

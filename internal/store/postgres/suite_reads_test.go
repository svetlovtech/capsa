package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite of a concept's reads over the PostgreSQL store.
func TestSuiteReads(t *testing.T) {
	storetest.Reads(t, newEmptyStore)
}

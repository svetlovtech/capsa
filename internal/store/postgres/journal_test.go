package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The journal's suite over the PostgreSQL store.
func TestSuiteJournal(t *testing.T) {
	storetest.Journal(t, newEmptyStore)
}

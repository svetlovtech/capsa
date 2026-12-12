package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The journal's suite over the PostgreSQL store.
func TestSuiteJournal(t *testing.T) {
	storetest.Journal(t, newEmptyStore)
}

// TestSuiteJournalOfAnAccount is the suite of a page narrowed to a session's rows, as storetest writes it.
func TestSuiteJournalOfAnAccount(t *testing.T) {
	storetest.JournalOfAnAccount(t, newEmptyStore)
}

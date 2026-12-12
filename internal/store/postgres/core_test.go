package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The core's suite over the PostgreSQL store, and its part that reads the audit log.
func TestSuiteCore(t *testing.T) {
	storetest.Core(t, newEmptyStore)
	storetest.CoreAudit(t, newEmptyStore)
}

// The family of a list of concepts stored in one transaction, over the PostgreSQL store.
func TestSuiteWriteList(t *testing.T) {
	storetest.WriteList(t, newEmptyStore)
}

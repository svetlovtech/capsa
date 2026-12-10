package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite of the installation's own records over the PostgreSQL store. The walk of the query log is bounded by
// the rows it keeps: the token's bundles are a filter of its statement.
func TestSuiteUsage(t *testing.T) {
	storetest.Usage(t, newEmptyStore)
}

func TestSuiteTokens(t *testing.T) {
	storetest.Tokens(t, newEmptyStore)
}

func TestSuiteAudit(t *testing.T) {
	storetest.Audit(t, newEmptyStore)
}

func TestSuiteChanges(t *testing.T) {
	storetest.Changes(t, newEmptyStore)
}

func TestSuitePulse(t *testing.T) {
	storetest.Pulse(t, newEmptyStore, storetest.BoundByKept)
}

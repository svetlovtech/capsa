package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite of the audit log, of the change feed and of the pulse over the HelixDB store. The walk of the query
// log is bounded there by the rows it reads: the restriction is cut in the store.
func TestSuiteAudit(t *testing.T) {
	storetest.Audit(t, newEmptyStore)
}

func TestSuiteChanges(t *testing.T) {
	storetest.Changes(t, newEmptyStore)
}

func TestSuitePulse(t *testing.T) {
	storetest.Pulse(t, newEmptyStore, storetest.BoundByRead)
}

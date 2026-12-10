package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite of the change feed and of a concept write's audit row over the HelixDB store.
func TestSuiteChanges(t *testing.T) {
	storetest.Changes(t, newEmptyStore)
}

func TestSuiteWriteAudit(t *testing.T) {
	storetest.WriteAudit(t, newEmptyStore)
}

func TestSuiteChangeTicks(t *testing.T) {
	storetest.ChangeTicks(t, newEmptyStore)
}

func TestSuiteQueryLogRow(t *testing.T) {
	storetest.QueryLogRow(t, newEmptyStore)
}

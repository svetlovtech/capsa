package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The audit log's and the change feed's suite over the HelixDB store.
func TestSuiteAudit(t *testing.T) {
	storetest.Audit(t, newEmptyStore)
}

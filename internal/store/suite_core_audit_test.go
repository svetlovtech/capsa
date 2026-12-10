package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The core's suite as far as it reads the change feed, over the HelixDB store.
func TestSuiteCoreAudit(t *testing.T) {
	storetest.CoreAudit(t, newEmptyStore)
}

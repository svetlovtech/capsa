package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite's near edges over the store on the graph.
func TestSuiteNear(t *testing.T) {
	storetest.Near(t, newEmptyStore)
}

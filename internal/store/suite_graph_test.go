package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite's graph of a bundle over the store on the graph.
func TestSuiteGraph(t *testing.T) {
	storetest.Graph(t, newEmptyStore)
}

package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The usage's suite over the HelixDB store.
func TestSuiteUsage(t *testing.T) {
	storetest.Usage(t, newEmptyStore)
}

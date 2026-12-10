package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The query log's suite over the HelixDB store.
func TestSuiteQueryLog(t *testing.T) {
	storetest.QueryLog(t, newEmptyStore)
}

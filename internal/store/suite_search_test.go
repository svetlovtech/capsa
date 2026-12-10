package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The searches' suite — the word search and the literal lookup — over the
// HelixDB store.
func TestSuiteSearch(t *testing.T) {
	storetest.Search(t, newEmptyStore)
}

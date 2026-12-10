package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The tokens' suite over the HelixDB store.
func TestSuiteTokens(t *testing.T) {
	storetest.Tokens(t, newEmptyStore)
}

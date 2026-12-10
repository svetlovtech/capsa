package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The literal search's suite over the HelixDB store.
func TestSuiteLiteral(t *testing.T) {
	storetest.Literal(t, newEmptyStore)
}

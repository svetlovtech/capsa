package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The pulse's suite over the HelixDB store.
func TestSuitePulse(t *testing.T) {
	storetest.Pulse(t, newEmptyStore)
}

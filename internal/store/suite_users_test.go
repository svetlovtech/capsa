package store_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The users' suite over the HelixDB store.
func TestSuiteUsers(t *testing.T) {
	storetest.Users(t, newEmptyStore)
}

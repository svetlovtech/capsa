package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The family of the plugins' state, over the PostgreSQL store.
func TestSuitePlugins(t *testing.T) {
	storetest.Plugins(t, newEmptyStore)
	storetest.Assets(t, newEmptyStore)
}

package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The freshness's suite over the PostgreSQL store.
func TestSuiteFreshness(t *testing.T) {
	storetest.Freshness(t, newEmptyStore)
}

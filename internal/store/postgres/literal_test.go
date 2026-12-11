package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The literal search's suite over the PostgreSQL store.
func TestSuiteLiteral(t *testing.T) {
	storetest.Literal(t, newEmptyStore)
}

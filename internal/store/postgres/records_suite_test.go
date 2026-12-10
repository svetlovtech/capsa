package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite of the usage rows and of the tokens over the PostgreSQL store.
func TestSuiteUsage(t *testing.T) {
	storetest.Usage(t, newEmptyStore)
}

func TestSuiteTokens(t *testing.T) {
	storetest.Tokens(t, newEmptyStore)
}

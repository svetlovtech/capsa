package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The ledger of the answers' bytes over the PostgreSQL store.
func TestSuiteAnswerLedger(t *testing.T) {
	storetest.AnswerLedger(t, newEmptyStore)
}

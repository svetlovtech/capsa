package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite of the installation's own records over the PostgreSQL store.
func TestSuiteUsage(t *testing.T) {
	storetest.Usage(t, newEmptyStore)
}

func TestSuiteTokens(t *testing.T) {
	storetest.Tokens(t, newEmptyStore)
}

func TestSuiteWebhook(t *testing.T) {
	storetest.Webhook(t, newEmptyStore)
}

func TestSuiteAudit(t *testing.T) {
	storetest.Audit(t, newEmptyStore)
}

func TestSuiteChanges(t *testing.T) {
	storetest.Changes(t, newEmptyStore)
}

func TestSuiteWriteAudit(t *testing.T) {
	storetest.WriteAudit(t, newEmptyStore)
}

func TestSuiteChangeTicks(t *testing.T) {
	storetest.ChangeTicks(t, newEmptyStore)
}

func TestSuiteQueryLogRow(t *testing.T) {
	storetest.QueryLogRow(t, newEmptyStore)
	storetest.QueryLogScores(t, newEmptyStore)
}

func TestSuiteAcronyms(t *testing.T) {
	storetest.Acronyms(t, newEmptyStore)
}

package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The links' suite — the neighbours, the dependencies, the relink pass — over the PostgreSQL store.
func TestSuiteLinks(t *testing.T) {
	storetest.Links(t, newEmptyStore)
}

package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The suite of a search listing's two reads over the PostgreSQL store.
func TestSuiteListingMeta(t *testing.T) {
	storetest.ListingMeta(t, newEmptyStore)
}

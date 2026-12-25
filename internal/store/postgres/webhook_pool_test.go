package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// newStoreAtThePool is newEmptyStore with the pool as the server opens it: bounded at its own size by the
// server's opener, so a statement beyond the bound waits for a connection to end. The suite's families that
// depend on the bound are given this one; the rest run as before.
func newStoreAtThePool(tb testing.TB) store.Store {
	tb.Helper()
	p := testdb.NewPG(tb)
	db, err := postgres.Open(p.URL)
	if err != nil {
		tb.Fatalf("open the database %s: %v", p.Name, err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	for _, extension := range []string{"vector", "pg_textsearch"} {
		if _, err := db.ExecContext(tb.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension); err != nil {
			tb.Fatalf("the extension %s: %v", extension, err)
		}
	}
	s, err := postgres.New(tb.Context(), db)
	if err != nil {
		tb.Fatalf("the store on PostgreSQL: %v", err)
	}
	return s
}

// The suite of a token's webhook over the pool at its own size: what a bounded pool shows and an unbounded one
// hides — a listing's counts never wait for a connection the listing holds.
func TestSuiteWebhookAtThePool(t *testing.T) {
	storetest.WebhookListingUnderThePool(t, newStoreAtThePool)
}

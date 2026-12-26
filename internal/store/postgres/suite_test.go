package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// newEmptyStore is the PostgreSQL store on an empty database, with the schema applied and the two extensions
// the schema and the searches need — the test's alone. The suite's files by family give it to storetest, which
// imports the store: so they are the external test package. A family adds its own file and edits none.
func newEmptyStore(tb testing.TB) store.Store {
	tb.Helper()
	db := testdb.NewPG(tb).DB(tb)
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

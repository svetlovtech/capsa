package postgres_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// A base's move into a database of its own, over the PostgreSQL store. The home is a database of the test's own,
// as newEmptyStore makes one, on the server testdb gives — whose role may make a database; the move stands the
// template itself, as it does for a server. What the move stood — the template and the base's database — is
// dropped whatever the test ends with: the server is the binary's, shared with every test after this one.
func TestSuiteBaseMove(t *testing.T) {
	pg := testdb.NewPG(t)
	db := pg.DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		if _, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension); err != nil {
			t.Fatalf("the extension %s: %v", extension, err)
		}
	}
	home, err := postgres.New(t.Context(), db)
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	dropAfter(t, db, store.TemplateDatabase)
	open := func(ctx context.Context, database string) (store.Store, error) {
		dsn, err := postgres.InDatabase(pg.URL, database)
		if err != nil {
			return nil, err
		}
		ddb, err := postgres.Open(dsn)
		if err != nil {
			return nil, err
		}
		st, err := postgres.New(ctx, ddb)
		if err != nil {
			_ = ddb.Close()
			return nil, err
		}
		dropAfter(t, db, database) //nolint:contextcheck // the cleanup outlives this context: its own is the test's end
		t.Cleanup(func() { _ = st.Close() })
		return st, nil
	}
	storetest.BaseMove(t, func(testing.TB) (store.Store, string, store.OpenDatabase) {
		return home, pg.URL, open
	})
}

// dropAfter drops a database of the server when the test ends, whatever it ends with: a cleanup runs after the
// test's context is cancelled, so it takes one of its own.
func dropAfter(tb testing.TB, db *sql.DB, database string) {
	tb.Helper()
	tb.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+database+`" WITH (FORCE)`)
	})
}

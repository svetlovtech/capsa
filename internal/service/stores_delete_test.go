package service

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// A base in a database of its own is deleted with its database: its store is closed first, the home's row goes as
// every base's does — one request, with its audit row naming the database — and the database is dropped after, so a
// row never names a database that is gone. The base's database is made here by hand, from template0 with both
// extensions, and the opener is the store's own open on its address: the making of a base by the service is another
// test's.
func TestABaseInItsOwnDatabaseIsDeletedWithIt(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	ctx := t.Context()
	const name = "b_deleted_da1b528"
	_, err := db.ExecContext(ctx, `CREATE DATABASE "b_deleted_da1b528" TEMPLATE template0`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "b_deleted_da1b528" WITH (FORCE)`)
	})
	own, err := sql.Open("pgx", mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	for _, extension := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		_, err = own.ExecContext(ctx, `CREATE EXTENSION `+extension)
		require.NoError(t, err)
	}
	require.NoError(t, own.Close())

	// The registry's row in the home names the database; the row in the base's own database names none.
	row, err := home.StoreBundle(ctx, &store.Bundle{ID: "6ec3bd1c-0000-4000-8000-00000000dead", Slug: "runet", Title: "Runet", OKFVersion: "0.3",
		Settings: []byte(`{}`), Database: name}, nil)
	require.NoError(t, err)
	require.Equal(t, name, row.Database)
	opener := func(_ context.Context, database string) (store.Store, error) {
		other, err := postgres.InDatabase(dsn, database)
		if err != nil {
			return nil, err
		}
		return teststore.StoreOnDSN(t, other), nil
	}
	svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: opener})
	st, err := svc.storeOf(ctx, row)
	require.NoError(t, err, "opened at the first request: the ledger runs in the base's database")
	_, err = st.StoreBundle(ctx, &store.Bundle{ID: row.ID, Slug: row.Slug, Title: row.Title, OKFVersion: row.OKFVersion, Settings: row.Settings}, nil)
	require.NoError(t, err)
	require.NoError(t, svc.DeleteBundle(ctx, "agent", "runet"))
	_, err = home.GetBundle(ctx, "runet")
	assert.ErrorIs(t, err, store.ErrNotFound, "the registry's row is gone")
	stands, err := home.HasDatabase(ctx, name)
	require.NoError(t, err)
	assert.False(t, stands, "the database is dropped")
	assert.Empty(t, svc.baseStores.open, "its store is closed")
	audit := mustAudit(t, home, "bundle.delete", "runet")
	assert.Contains(t, string(audit.Detail), `"database": `+strconv.Quote(name), "the audit row names the database")
}

// mustInDatabase is the connection string of a database on the home's server.
func mustInDatabase(t *testing.T, dsn, database string) string {
	t.Helper()
	other, err := postgres.InDatabase(dsn, database)
	require.NoError(t, err)
	return other
}

package teststore

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// StandTemplate stands the template on the server of the home's database as capsa serve does: an empty database with
// both extensions, the ledger applied in it, and no store left open on it. The template is dropped when the test ends.
func StandTemplate(t *testing.T, db *sql.DB, dsn string) {
	t.Helper()
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `DROP DATABASE IF EXISTS "`+store.TemplateDatabase+`" WITH (FORCE)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE DATABASE "`+store.TemplateDatabase+`" TEMPLATE template0`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.TemplateDatabase+`" WITH (FORCE)`)
	})
	other, err := postgres.InDatabase(dsn, store.TemplateDatabase)
	require.NoError(t, err)
	require.NoError(t, postgres.CreateExtensions(ctx, other))
	template := StoreOnDSN(t, other)
	require.NoError(t, template.Close())
}

// BaseOpener opens a database of the registry as a store, as a start of capsa opens it. The value is what a
// configuration's OpenDatabase takes. The type is written out, not the configuration's: a package whose tests
// reach this one may import the configuration's and never the other way round.
func BaseOpener(t *testing.T, dsn string) func(context.Context, string) (store.Store, error) {
	t.Helper()
	return func(_ context.Context, database string) (store.Store, error) {
		other, err := postgres.InDatabase(dsn, database)
		if err != nil {
			return nil, err //nolint:wrapcheck // the store's own error, answered as a configuration's opener answers it
		}
		return StoreOnDSN(t, other), nil //nolint:contextcheck // opened on the test's context, as StoreOnDSN opens every store
	}
}

// DropDatabases drops the named databases when the test ends: by a context of its own, bounded, with its error
// checked. The test's context is cancelled before its cleanups run, so a DROP sent under it never reaches the
// server, and the database stays on an adopted one.
func DropDatabases(t *testing.T, db *sql.DB, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, err := db.ExecContext(ctx, `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			assert.NoError(t, err)
		})
	}
}

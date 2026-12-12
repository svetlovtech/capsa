package postgres

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A database is made from a template and dropped, from the home's own pool: its files are the template's — both
// extensions stand in it — and a name of another shape is refused before any statement is sent. The template is
// left here as an administrator leaves one, and the two databases are dropped whatever the test ends with.
func TestADatabaseIsMadeFromATemplateAndDropped(t *testing.T) {
	s, db, dsn := openedURL(t)
	ctx := t.Context()
	const template, base = "capsa_tpl_databases", "b_kb_da1b528"
	_, err := db.ExecContext(ctx, `CREATE DATABASE "capsa_tpl_databases" TEMPLATE template0`)
	require.NoError(t, err)
	// The template's extensions go in through its own connection, as a template is left by an administrator.
	tpl, err := sql.Open(driver, mustInDatabase(t, dsn, template))
	require.NoError(t, err)
	for _, ext := range []string{VectorExt, TextSearchExt} {
		_, err = tpl.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS `+ext)
		require.NoError(t, err)
	}
	require.NoError(t, tpl.Close())
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "b_kb_da1b528" WITH (FORCE)`)
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "capsa_tpl_databases" WITH (FORCE)`)
	})

	role, may, err := s.CreateDatabaseRight(ctx)
	require.NoError(t, err)
	assert.True(t, may, "the tests' role may: it is the container's superuser, or PG_BIN's, which the image made")
	assert.NotEmpty(t, role)

	stands, err := s.HasDatabase(ctx, base)
	require.NoError(t, err)
	assert.False(t, stands)
	assert.ErrorIs(t, s.CreateDatabase(ctx, "b-kb", template), ErrDatabaseName, "refused before any statement")
	assert.ErrorIs(t, s.CreateDatabase(ctx, base, "capsa-tpl"), ErrDatabaseName, "the template's name too")

	require.NoError(t, s.CreateDatabase(ctx, base, template))
	stands, err = s.HasDatabase(ctx, base)
	require.NoError(t, err)
	assert.True(t, stands)
	assert.EqualError(t, s.CreateDatabase(ctx, base, template), "make the database "+base+": postgres: the server answered SQLSTATE 42P04", "a name that stands is refused by the server")

	// The database's files are the template's: the template's extensions were copied with them.
	own, err := sql.Open(driver, mustInDatabase(t, dsn, base))
	require.NoError(t, err)
	var installed []string
	require.NoError(t, own.QueryRowContext(ctx, `SELECT array_agg(extname ORDER BY extname) FROM pg_extension`).Scan(&installed))
	require.NoError(t, own.Close())
	assert.Contains(t, installed, "vector")
	assert.Contains(t, installed, "pg_textsearch")

	require.NoError(t, s.DropDatabase(ctx, base))
	stands, err = s.HasDatabase(ctx, base)
	require.NoError(t, err)
	assert.False(t, stands)
	assert.ErrorIs(t, s.DropDatabase(ctx, base+"-x"), ErrDatabaseName)
	assert.EqualError(t, s.DropDatabase(ctx, base), "drop the database "+base+": postgres: the server answered SQLSTATE 3D000")
}

// mustInDatabase is the connection string of a database on the test server.
func mustInDatabase(t *testing.T, dsn, database string) string {
	t.Helper()
	other, err := InDatabase(dsn, database)
	require.NoError(t, err)
	return other
}

// The extensions the schema needs are made in a database made empty — the template, from template0 — by its own
// connection string: both stand in it afterwards, and the statement is sent again for none. A string that is not
// in the URL form is refused before anything is sent. The database is dropped whatever the test ends with.
func TestTheExtensionsAreMadeInADatabaseMadeEmpty(t *testing.T) {
	s, db, dsn := openedURL(t)
	const fresh = "capsa_extensions_fresh"
	_, err := db.ExecContext(t.Context(), `CREATE DATABASE "capsa_extensions_fresh" TEMPLATE template0`)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DropDatabase(context.Background(), fresh) })
	assert.ErrorIs(t, CreateExtensions(t.Context(), "capsa"), ErrNotURL)

	require.NoError(t, CreateExtensions(t.Context(), mustInDatabase(t, dsn, fresh)))
	require.NoError(t, CreateExtensions(t.Context(), mustInDatabase(t, dsn, fresh)), "sent again: nothing stands in the way")
	own, err := sql.Open(driver, mustInDatabase(t, dsn, fresh))
	require.NoError(t, err)
	var installed []string
	require.NoError(t, own.QueryRowContext(t.Context(), `SELECT array_agg(extname ORDER BY extname) FROM pg_extension`).Scan(&installed))
	require.NoError(t, own.Close())
	assert.Contains(t, installed, VectorExt)
	assert.Contains(t, installed, TextSearchExt)
}

// A role without CREATEDB may not make a database: the right is read as no, with the role's name, and the server
// refuses the making. The role logs in with no password: the server of PG_IMAGE and of PG_BIN trusts every local
// role, as capsa's image is run for the tests.
func TestARoleWithoutCreatedbMayNotMakeADatabase(t *testing.T) {
	s, db, dsn := openedURL(t)
	ctx := t.Context()
	const limited = "pgdb_databases_limited"
	_, err := db.ExecContext(ctx, `CREATE ROLE "pgdb_databases_limited" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	// What the role is granted below names it: the grants go before the role does, or the server keeps the role and
	// the next run on this server refuses to make it again.
	t.Cleanup(func() { dropRole(t, db, limited) })
	// The store's open takes the ledger's lock and reads its table: the role is given the tables that stand —
	// it may not create in the schema, and nothing here does — and the making of a database needs no privilege on
	// them.
	_, err = db.ExecContext(ctx, `GRANT ALL ON ALL TABLES IN SCHEMA public TO "pgdb_databases_limited"`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO "pgdb_databases_limited"`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `GRANT USAGE ON SCHEMA public TO "pgdb_databases_limited"`)
	require.NoError(t, err)

	own, err := url.Parse(dsn)
	require.NoError(t, err)
	own.User = url.User(limited)
	pool, err := Open(own.String())
	require.NoError(t, err)
	other, err := New(ctx, pool)
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })

	role, may, err := other.CreateDatabaseRight(ctx)
	require.NoError(t, err)
	assert.Equal(t, limited, role)
	assert.False(t, may)

	err = other.CreateDatabase(ctx, "b_limited_da1b528", "capsa_tpl_none")
	require.Error(t, err)
	var refused *Error
	require.True(t, errors.As(err, &refused))
	assert.Equal(t, "42501", refused.SQLState)
	assert.Contains(t, err.Error(), "make the database b_limited_da1b528")
	stands, err := s.HasDatabase(ctx, "b_limited_da1b528")
	require.NoError(t, err)
	assert.False(t, stands, "nothing was made")
}

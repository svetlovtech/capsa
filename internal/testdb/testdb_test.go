package testdb

import (
	"context"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const memoryTables = `SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename LIKE 'memory\_%'`

// querier is what a pool connection and a plain connection have in common.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// count runs one counting query on a connection to a scratch database.
func count(t *testing.T, q querier, sql string) int {
	t.Helper()
	var n int
	require.NoError(t, q.QueryRow(t.Context(), sql).Scan(&n))
	return n
}

// Create hands out an empty database with pgvector; New one with the schema
// too, the way the binary applies it.
func TestScratchDatabases(t *testing.T) {
	empty := Create(t)
	conn, err := pgx.Connect(t.Context(), empty)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(t.Context()) })
	assert.Zero(t, count(t, conn, memoryTables), "a fresh scratch database has no schema")
	assert.Equal(t, 1, count(t, conn, `SELECT count(*) FROM pg_extension WHERE extname = 'vector'`), "but it has pgvector")

	migrated := New(t)
	poolConn, err := migrated.Acquire(t.Context())
	require.NoError(t, err)
	t.Cleanup(poolConn.Release)
	assert.Positive(t, count(t, poolConn, memoryTables), "New applies the migrations")
}

func TestDSN(t *testing.T) {
	u, err := url.Parse(DSN(t))
	require.NoError(t, err)
	assert.Equal(t, "postgres", u.Scheme)
	assert.Equal(t, "/capsa_", u.Path[:len("/capsa_")], "the scratch databases are told apart by their name")
}

func TestDropDatabaseWithoutAName(t *testing.T) {
	// A DSN that names no database must not drop the maintenance one.
	dropDatabase(t, "postgres://u:p@127.0.0.1:1/")
	dropDatabase(t, "postgres://u:p@127.0.0.1:1")
	dropDatabase(t, "://")
}

func TestEnvOr(t *testing.T) {
	t.Setenv("TESTDB_X", "set")
	assert.Equal(t, "set", envOr("TESTDB_X", "fallback"))
	assert.Equal(t, "fallback", envOr("TESTDB_X_UNSET", "fallback"))
	t.Setenv("TESTDB_EMPTY", "")
	assert.Equal(t, "fallback", envOr("TESTDB_EMPTY", "fallback"), "an empty value is an unset one")
}

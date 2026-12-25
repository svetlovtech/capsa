package postgres

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// indexDefinition is how the database defines the index of the vector search, "" when it is not there.
func indexDefinition(t *testing.T, db *sql.DB) string {
	t.Helper()
	var def string
	err := db.QueryRowContext(t.Context(), `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, vectorIndex).Scan(&def)
	if errors.Is(err, sql.ErrNoRows) {
		return ""
	}
	require.NoError(t, err)
	return def
}

// indexOID is the identity of the index of the vector search, 0 when it is not there. An index dropped and built
// again has its predecessor's definition word for word, and not its identity.
func indexOID(t *testing.T, db *sql.DB) uint32 {
	t.Helper()
	var oid uint32
	err := db.QueryRowContext(t.Context(), `SELECT oid FROM pg_class WHERE relname = $1 AND relkind = 'i'`, vectorIndex).Scan(&oid)
	if errors.Is(err, sql.ErrNoRows) {
		return 0
	}
	require.NoError(t, err)
	return oid
}

// The index of the vector search is built when a store opens, at its width: a store of no width builds none, a
// second start changes nothing, and a store of another width takes the index to its own.
func TestTheIndexOfTheVectorSearchIsBuiltOverTheConfiguredWidth(t *testing.T) {
	// A database from nothing: the stand's template carries an index built at the width the binary ships, and this
	// is about the index a store's open builds in a database without one.
	db := testdb.BarePG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+extension)
		require.NoError(t, err)
	}
	ctx := t.Context()
	_, err := NewDim(ctx, db, 0)
	require.NoError(t, err)
	require.Zero(t, indexOID(t, db), "no width: no index")

	narrow, err := NewDim(ctx, db, 3)
	require.NoError(t, err)
	def := indexDefinition(t, db)
	require.Contains(t, def, "USING hnsw")
	require.Contains(t, def, "vector(3)")
	oid := indexOID(t, db)
	require.Positive(t, oid)
	require.NoError(t, narrow.ensureVectorIndex(ctx))
	require.Equal(t, oid, indexOID(t, db), "a second start changes nothing: the index is the same one")

	require.NoError(t, (&Store{db: db, dim: 4}).ensureVectorIndex(ctx))
	def = indexDefinition(t, db)
	require.Contains(t, def, "vector(4)")
	require.NotContains(t, def, "vector(3)")
	require.NotEqual(t, oid, indexOID(t, db), "another width builds the index anew")
}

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

// The index of the vector search is built at the store's width: a store of no width builds none, a second start
// changes nothing, and a store of another width takes the index to its own.
func TestTheIndexOfTheVectorSearchIsBuiltOverTheConfiguredWidth(t *testing.T) {
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+extension)
		require.NoError(t, err)
	}
	ctx := t.Context()
	narrow, err := NewDim(ctx, db, 3)
	require.NoError(t, err)

	require.NoError(t, (&Store{db: db}).ensureVectorIndex(ctx))
	require.Empty(t, indexDefinition(t, db), "no width: no index")

	require.NoError(t, narrow.ensureVectorIndex(ctx))
	def := indexDefinition(t, db)
	require.Contains(t, def, "USING hnsw")
	require.Contains(t, def, "vector(3)")
	require.NoError(t, narrow.ensureVectorIndex(ctx))
	require.Equal(t, def, indexDefinition(t, db), "a second start changes nothing")

	require.NoError(t, (&Store{db: db, dim: 4}).ensureVectorIndex(ctx))
	def = indexDefinition(t, db)
	require.Contains(t, def, "vector(4)")
	require.NotContains(t, def, "vector(3)")
}

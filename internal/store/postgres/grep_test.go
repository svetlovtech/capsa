package postgres_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// indexesOnChunks is how many indexes stand on the table of chunks.
func indexesOnChunks(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM pg_indexes WHERE tablename = 'chunks'`).Scan(&n))
	return n
}

// The grep builds no index: EnsureSubstring answers nil and changes nothing, at every call. The indexes that stand
// on the chunks after the schema are the same and no more, however often it is asked.
func TestEnsureSubstringBuildsNothing(t *testing.T) {
	db := newEmptyDB(t)
	s, err := postgres.New(t.Context(), db)
	require.NoError(t, err)
	before := indexesOnChunks(t, db)
	require.Positive(t, before, "the schema's own indexes stand")

	for range 2 {
		require.NoError(t, s.EnsureSubstring(t.Context()))
	}
	require.Equal(t, before, indexesOnChunks(t, db), "no index is built for the grep")
}

package postgres_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// wordsIndex is the name of the word search's index in the schema: the package's own constant, repeated because
// this is the external test package.
const wordsIndex = "chunks_by_words"

// databaseWithoutWords is an empty database of the test's with pgvector alone — made from nothing, for the stand's
// template carries the word search's extension in every copy: the ledger brings the tables to it, and the word
// search's extension is not there.
func databaseWithoutWords(t *testing.T) *sql.DB {
	t.Helper()
	db := testdb.BarePG(t).DB(t)
	_, err := db.ExecContext(t.Context(), `CREATE EXTENSION vector`)
	require.NoError(t, err)
	return db
}

// hasWordsIndex says whether the database holds the word search's index.
func hasWordsIndex(t *testing.T, db *sql.DB) bool {
	t.Helper()
	var there bool
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = $1)`, wordsIndex).Scan(&there))
	return there
}

// appliedVersions is what the ledger holds, in the order of its versions.
func appliedVersions(t *testing.T, db *sql.DB) []int {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT version FROM schema_migrations ORDER BY version`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var v int
		require.NoError(t, rows.Scan(&v))
		out = append(out, v)
	}
	require.NoError(t, rows.Err())
	return out
}

// The word search's extension is the administrator's or the image's. A database without it is brought no further
// than the tables: the migration that needs the extension is refused, and the refusal says which extension by the
// migration's name and the server's code alone. Nothing of it is left, so the same start stands once the
// extension is installed.
func TestAStoreRefusesADatabaseWithoutTheWordSearchExtension(t *testing.T) {
	db := databaseWithoutWords(t)

	_, err := postgres.New(t.Context(), db)

	var refused *postgres.MigrationFailedError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, 2, refused.Version)
	require.Equal(t, "0A000", refused.SQLState)
	require.ErrorContains(t, err, "pg_textsearch")
	require.False(t, hasWordsIndex(t, db), "the refused migration left its index")
	require.Equal(t, []int{1}, appliedVersions(t, db), "nothing after the refused migration was applied")

	_, err = db.ExecContext(t.Context(), `CREATE EXTENSION pg_textsearch`)
	require.NoError(t, err)
	_, err = postgres.New(t.Context(), db)
	require.NoError(t, err)
	require.True(t, hasWordsIndex(t, db))
}

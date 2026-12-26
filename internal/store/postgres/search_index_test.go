package postgres

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// opened is a database of the test's with both extensions and the schema, and a store on it: the schema's own
// width, the vector index built with it.
func opened(tb testing.TB) (*Store, *sql.DB) {
	tb.Helper()
	return openOn(tb, testdb.NewPG(tb).DB(tb))
}

// openOn is opened, on the database given.
func openOn(tb testing.TB, db *sql.DB) (*Store, *sql.DB) {
	tb.Helper()
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(tb.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(tb, err)
	}
	s, err := New(tb.Context(), db)
	require.NoError(tb, err)
	return s, db
}

// indexStands says whether the database holds the index.
func indexStands(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var there bool
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = $1)`, name).Scan(&there))
	return there
}

// auditRows is how many rows the audit log holds.
func auditRows(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_log`).Scan(&n))
	return n
}

// The index of the normalised word search is built when the setting is turned on, and by nothing else: a store
// that opens without it has none; turned on twice, the index is the one; no audit row is written for a build.
func TestTheNormalisedIndexIsBuiltWhenTheSettingIsTurnedOn(t *testing.T) {
	s, db := opened(t)
	require.False(t, indexStands(t, db, normWordsIndex), "off: no index")

	s.SetNormalisedWords(true)
	require.NoError(t, s.normErr)
	require.True(t, indexStands(t, db, normWordsIndex))
	var def string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, normWordsIndex).Scan(&def))
	require.Contains(t, def, "USING bm25")
	require.Contains(t, def, "text_norm")

	s.SetNormalisedWords(true)
	require.NoError(t, s.normErr, "a second turn changes nothing")
	require.Zero(t, auditRows(t, db), "no audit row")

	s.SetNormalisedWords(false)
	require.False(t, s.norm)
	require.True(t, indexStands(t, db, normWordsIndex), "turned off, the index stands: nothing is dropped")
}

// A created range's lower bound with a fraction of a millisecond is taken up to the next one: the millisecond it
// falls in is before it. A whole millisecond stands where it is, and the upper bound is the millisecond itself.
func TestALowerBoundWithAFractionOfAMillisecondGoesUpToTheNext(t *testing.T) {
	whole := time.Date(2026, 3, 4, 5, 6, 7, 800_000_000, time.UTC)
	assert.Equal(t, whole, lowerBound(whole), "a whole millisecond stands")
	assert.Equal(t, whole.Add(time.Millisecond), lowerBound(whole.Add(500*time.Microsecond)), "half a millisecond more: its own millisecond is not admitted")
	assert.Equal(t, whole.Add(time.Millisecond), lowerBound(whole.Add(time.Microsecond)), "a microsecond more: the same")
	assert.Equal(t, whole, lowerBound(whole.Add(-time.Microsecond)), "a fraction below a whole one is taken up to it")
}

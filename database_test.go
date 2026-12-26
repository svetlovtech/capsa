package capsa

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// versions is the numbers of the migrations this binary carries, ascending.
func versions(t *testing.T) []int {
	t.Helper()
	migrations, err := postgres.Load(mustSchema(t))
	require.NoError(t, err)
	out := make([]int, 0, len(migrations))
	for _, m := range migrations {
		out = append(out, m.Version)
	}
	return out
}

// hasLedgerTable says whether the database holds the ledger's table.
func hasLedgerTable(t *testing.T, db *sql.DB) bool {
	t.Helper()
	var has bool
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&has))
	return has
}

// What a database is, read and left as it stands: a database no capsa started on has every migration pending and
// no ledger's table after the reading; the door's pass brings it to the head, and the reading says so.
func TestInspectDatabaseReadsAndChangesNothing(t *testing.T) {
	p := bareDoorDatabase(t)
	db := p.DB(t)

	facts, state, err := InspectDatabase(t.Context(), p.URL)
	require.NoError(t, err)
	assert.NotEmpty(t, facts.Version)
	assert.Len(t, facts.Extensions, 2, "the two extensions, with their versions")
	assert.True(t, facts.Preloaded)
	assert.Empty(t, state.Applied)
	assert.Equal(t, versions(t), state.Pending)
	assert.False(t, hasLedgerTable(t, db), "the reading made the ledger's table")

	st, _, _, err := doorConfig(p.URL).NewStore(t.Context())
	require.NoError(t, err)
	require.NoError(t, st.Close())

	after, state, err := InspectDatabase(t.Context(), p.URL)
	require.NoError(t, err)
	assert.Equal(t, postgres.State{Applied: versions(t)}, state)
	assert.Equal(t, facts, after)
}

// A missing extension and a library not loaded are facts, not errors: what refuses them is the door.
func TestInspectDatabaseReadsWhatIsMissingAsAFact(t *testing.T) {
	t.Run("no extension installed", func(t *testing.T) {
		p := testdb.BarePG(t)
		facts, state, err := InspectDatabase(t.Context(), p.URL)
		require.NoError(t, err)
		assert.Empty(t, facts.Extensions)
		assert.False(t, facts.Preloaded)
		assert.Equal(t, versions(t), state.Pending)
	})
	t.Run("the library not loaded", func(t *testing.T) {
		p := testdb.PlainPG(t)
		facts, _, err := InspectDatabase(t.Context(), p.URL)
		require.NoError(t, err)
		assert.Len(t, facts.Extensions, 2)
		assert.False(t, facts.Preloaded)
	})
}

// The refusals are the door's, reached by their type, with the versions read before them; a database that does
// not answer is said as a start says it, and no address reaches the error.
func TestInspectDatabaseRefusesAsTheDoorDoes(t *testing.T) {
	t.Run("a ledger ahead of the binary", func(t *testing.T) {
		p := doorDatabase(t)
		st, _, _, err := doorConfig(p.URL).NewStore(t.Context())
		require.NoError(t, err)
		require.NoError(t, st.Close())
		_, err = p.DB(t).ExecContext(t.Context(), `INSERT INTO schema_migrations (version, name, checksum) VALUES (9999, 'future', 'x')`)
		require.NoError(t, err)
		_, state, err := InspectDatabase(t.Context(), p.URL)
		var ahead *postgres.LedgerAheadError
		require.ErrorAs(t, err, &ahead)
		assert.Equal(t, 9999, ahead.Applied)
		assert.Contains(t, state.Applied, 9999)
		assert.Empty(t, state.Pending)
	})
	t.Run("a string that is not the URL form", func(t *testing.T) {
		_, _, err := InspectDatabase(t.Context(), "capsa:5432/capsa")
		require.ErrorIs(t, err, postgres.ErrNotURL)
		assert.NotContains(t, err.Error(), "5432", "the value is not echoed: one carries a password")
	})
	t.Run("nothing answers", func(t *testing.T) {
		_, _, err := InspectDatabase(t.Context(), "postgres://127.0.0.1:1/capsa")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not answer")
		_, kept := errors.AsType[*postgres.Error](err)
		assert.True(t, kept, "the class is kept for errors.As: %v", err)
		assert.NotContains(t, err.Error(), "127.0.0.1", "no address reaches an error")
	})
}

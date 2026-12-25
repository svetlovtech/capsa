package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

var stateFiles = map[string]string{
	"0001_one.sql": "CREATE TABLE one (k text)",
	"0002_two.sql": "CREATE TABLE two (k text)",
}

// A database no capsa started on has no ledger's table: nothing is applied and every migration is pending, and
// the reading makes no table.
func TestReadStateOfADatabaseWithoutTheLedger(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	state, err := ReadState(t.Context(), db, files(stateFiles))
	require.NoError(t, err)
	require.Empty(t, state.Applied)
	require.Equal(t, []int{1, 2}, state.Pending)
	require.False(t, hasTable(t, db, "schema_migrations"), "the reading made the ledger's table")
}

// After Apply the ledger is at the binary's head: every version applied, nothing pending.
func TestReadStateAfterApplyIsAtTheHead(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	require.NoError(t, Apply(t.Context(), db, files(stateFiles)))
	state, err := ReadState(t.Context(), db, files(stateFiles))
	require.NoError(t, err)
	require.Equal(t, State{Applied: []int{1, 2}}, state)
	rows := ledger(t, db)
	require.Equal(t, []int{1, 2}, numbersOf(rows), "the reading changed the ledger")
	for _, row := range rows {
		require.True(t, row.applied, "the reading changed row %d", row.version)
	}
}

// What this binary carries and the ledger does not hold is pending, in the order of the numbers; a number below the
// last that another family wrote is left as it is and refuses nothing.
func TestReadStateNamesWhatIsPending(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	require.NoError(t, Apply(t.Context(), db, files(map[string]string{
		"0001_one.sql":   stateFiles["0001_one.sql"],
		"0003_three.sql": "CREATE TABLE three (k text)",
	})))
	state, err := ReadState(t.Context(), db, files(map[string]string{
		"0001_one.sql":   stateFiles["0001_one.sql"],
		"0002_two.sql":   stateFiles["0002_two.sql"],
		"0003_three.sql": "CREATE TABLE three (k text)",
		"0004_four.sql":  "CREATE TABLE four (k text)",
	}))
	require.NoError(t, err)
	require.Equal(t, []int{1, 3}, state.Applied)
	require.Equal(t, []int{2, 4}, state.Pending)
	require.False(t, hasTable(t, db, "four"), "the reading applied a migration")
}

// The refusals are Apply's: a ledger a newer capsa wrote and an applied migration whose file changed. The versions
// read before the refusal stand in the State.
func TestReadStateRefusesAsApplyDoes(t *testing.T) {
	t.Run("a ledger ahead", func(t *testing.T) {
		db := testdb.BarePG(t).DB(t)
		require.NoError(t, Apply(t.Context(), db, files(stateFiles)))
		_, err := db.ExecContext(context.Background(), `INSERT INTO schema_migrations (version, name, checksum) VALUES (9, 'nine', 'its checksum')`)
		require.NoError(t, err)
		state, err := ReadState(t.Context(), db, files(stateFiles))
		var ahead *LedgerAheadError
		require.ErrorAs(t, err, &ahead)
		require.Equal(t, &LedgerAheadError{Applied: 9, Known: 2}, ahead)
		require.Equal(t, []int{1, 2, 9}, state.Applied)
		require.Empty(t, state.Pending)
	})
	t.Run("a changed file", func(t *testing.T) {
		db := testdb.BarePG(t).DB(t)
		require.NoError(t, Apply(t.Context(), db, files(stateFiles)))
		_, err := db.ExecContext(context.Background(), `UPDATE schema_migrations SET checksum = 'another' WHERE version = 2`)
		require.NoError(t, err)
		state, err := ReadState(t.Context(), db, files(stateFiles))
		var changed *MigrationChangedError
		require.ErrorAs(t, err, &changed)
		require.Equal(t, &MigrationChangedError{Version: 2, Name: "two", Detail: "another checksum"}, changed)
		require.Equal(t, []int{1, 2}, state.Applied)
	})
}

// A statement the server refuses is told by its code alone, as the store's are: the server's message is left at
// the store, and capsa's own words name what was read.
func TestReadStateCarriesTheCodeOfARefusedStatement(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	require.NoError(t, Apply(t.Context(), db, files(stateFiles)))
	// A table of another shape: the reading's statement is refused.
	_, _ = db.ExecContext(context.Background(), `ALTER TABLE schema_migrations RENAME TO ledger_of_another_shape`)
	_, _ = db.ExecContext(context.Background(), `CREATE TABLE schema_migrations (other text)`)
	_, raw := db.ExecContext(context.Background(), `SELECT version, name, checksum FROM schema_migrations`)
	require.ErrorContains(t, raw, "does not exist", "the server quotes the column it did not find")
	_, err := ReadState(t.Context(), db, files(stateFiles))
	refused, ok := errors.AsType[*Error](err)
	require.True(t, ok, "the error is the store's own: %v", err)
	require.Equal(t, "42703", refused.SQLState)
	require.NotContains(t, err.Error(), "does not exist", "the server's message, which quotes a column, reached the error")
}

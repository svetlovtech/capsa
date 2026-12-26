package postgres

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

// ledgerRow is one row of schema_migrations as the tests read it.
type ledgerRow struct {
	version  int
	name     string
	checksum string
	// applied says applied_at was written.
	applied bool
}

func ledger(t *testing.T, db *sql.DB) []ledgerRow {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT version, name, checksum, applied_at IS NOT NULL FROM schema_migrations ORDER BY version`)
	require.NoError(t, err)
	defer rows.Close()
	var out []ledgerRow
	for rows.Next() {
		var r ledgerRow
		require.NoError(t, rows.Scan(&r.version, &r.name, &r.checksum, &r.applied))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

// hasTable: the database holds a table of that name.
func hasTable(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	var has bool
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&has))
	return has
}

// rowsOf counts the rows of a table.
func rowsOf(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM `+table).Scan(&n))
	return n
}

// An empty database is brought to the schema: every migration is applied in its order, a file of several
// statements runs whole, and each has its row with the checksum of its file.
func TestApplyBringsAnEmptyDatabaseToTheSchema(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	fsys := files(map[string]string{
		"0002_two.sql": "CREATE TABLE two (k text); INSERT INTO two VALUES ('a')",
		"0001_one.sql": "CREATE TABLE one (k text)",
	})
	require.NoError(t, Apply(t.Context(), db, fsys))
	require.True(t, hasTable(t, db, "one"))
	require.True(t, hasTable(t, db, "two"))
	require.Equal(t, 1, rowsOf(t, db, "two"))
	ms, err := Load(fsys)
	require.NoError(t, err)
	require.Equal(t, []ledgerRow{
		{version: 1, name: "one", checksum: ms[0].Checksum, applied: true},
		{version: 2, name: "two", checksum: ms[1].Checksum, applied: true},
	}, ledger(t, db))
}

// Applying again changes nothing: no migration runs twice and no row is written anew.
func TestApplyingTwiceChangesNothing(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	fsys := files(map[string]string{"0001_one.sql": "CREATE TABLE one (k text); INSERT INTO one VALUES ('a')"})
	require.NoError(t, Apply(t.Context(), db, fsys))
	before := appliedAt(t, db)
	require.NoError(t, Apply(t.Context(), db, fsys))
	require.Equal(t, 1, rowsOf(t, db, "one"))
	require.Equal(t, before, appliedAt(t, db))
}

func appliedAt(t *testing.T, db *sql.DB) time.Time {
	t.Helper()
	var at time.Time
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT applied_at FROM schema_migrations WHERE version = 1`).Scan(&at))
	return at
}

// A migration that fails leaves neither its table nor its row, and the next migration after it is not applied:
// applying again answers the same refusal.
func TestAMigrationThatFailsLeavesNothingAndStopsTheOnesAfterIt(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	fsys := files(map[string]string{
		"0001_one.sql":   "CREATE TABLE one (k text)",
		"0002_two.sql":   "CREATE TABLE two (k text); SELECT 1 / 0",
		"0003_three.sql": "CREATE TABLE three (k text)",
	})
	err := Apply(t.Context(), db, fsys)
	var refused *MigrationFailedError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, &MigrationFailedError{Version: 2, Name: "two", SQLState: "22012"}, refused)
	require.True(t, hasTable(t, db, "one"))
	require.False(t, hasTable(t, db, "two"), "the failed migration's table was made before it failed: the transaction took it back")
	require.False(t, hasTable(t, db, "three"), "nothing after the failed migration was applied")
	require.Equal(t, []int{1}, numbersOf(ledger(t, db)))
	err = Apply(t.Context(), db, fsys)
	require.ErrorAs(t, err, &refused)
	require.Equal(t, 2, refused.Version)
	require.False(t, hasTable(t, db, "three"))
}

func numbersOf(rows []ledgerRow) []int {
	out := make([]int, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.version)
	}
	return out
}

// A ledger that holds a migration past the last one this capsa carries is refused by its number, and nothing of
// this capsa is applied over it.
func TestALedgerOneAheadIsRefusedByItsNumber(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	require.NoError(t, Apply(t.Context(), db, files(map[string]string{
		"0001_one.sql": "CREATE TABLE one (k text)",
		"0002_two.sql": "CREATE TABLE two (k text)",
	})))
	// What a newer capsa left: a row past the last migration this one carries.
	_, err := db.ExecContext(context.Background(), `INSERT INTO schema_migrations (version, name, checksum) VALUES (3, 'three', 'its checksum')`)
	require.NoError(t, err)
	err = Apply(t.Context(), db, files(map[string]string{
		"0001_one.sql": "CREATE TABLE one (k text)",
		"0002_two.sql": "CREATE TABLE two (k text)",
	}))
	var ahead *LedgerAheadError
	require.ErrorAs(t, err, &ahead)
	require.Equal(t, &LedgerAheadError{Applied: 3, Known: 2}, ahead)
	require.ErrorContains(t, err, "upgrade capsa")
	require.Equal(t, []int{1, 2, 3}, numbersOf(ledger(t, db)))
}

// A file that is not applied yet is applied whatever number was applied last: a database that holds 0001 and 0003,
// and a binary that carries 0002 beside them, gets 0002 alone. 0003 does not run a second time.
func TestAFileIsAppliedWhateverNumberWasAppliedLast(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	// A build that carries 0001 and 0003 and not 0002.
	require.NoError(t, Apply(t.Context(), db, files(map[string]string{
		"0001_one.sql":   "CREATE TABLE one (k text)",
		"0003_three.sql": "CREATE TABLE three (k text); INSERT INTO three VALUES ('a')",
	})))
	require.Equal(t, []int{1, 3}, numbersOf(ledger(t, db)))
	require.NoError(t, Apply(t.Context(), db, files(map[string]string{
		"0001_one.sql":   "CREATE TABLE one (k text)",
		"0002_two.sql":   "CREATE TABLE two (k text)",
		"0003_three.sql": "CREATE TABLE three (k text); INSERT INTO three VALUES ('a')",
	})))
	require.True(t, hasTable(t, db, "two"))
	require.Equal(t, 1, rowsOf(t, db, "three"), "the applied migration ran again")
	require.Equal(t, []int{1, 2, 3}, numbersOf(ledger(t, db)))
}

// An applied migration whose file changed is refused by its number and its name: an edited file and a renamed one alike.
func TestAChangedAppliedMigrationIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name   string
		file   string
		refuse *MigrationChangedError
	}{
		{name: "an edited file", file: "0002_two.sql", refuse: &MigrationChangedError{Version: 2, Name: "two", Detail: "another checksum"}},
		{name: "a renamed file", file: "0002_other.sql", refuse: &MigrationChangedError{Version: 2, Name: "two", Detail: "the file is named 0002_other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.BarePG(t).DB(t)
			require.NoError(t, Apply(t.Context(), db, files(map[string]string{
				"0001_one.sql": "CREATE TABLE one (k text)",
				"0002_two.sql": "CREATE TABLE two (k text)",
			})))
			// The changed file beside a new one: the new one must not be applied over a ledger that is not trusted.
			err := Apply(t.Context(), db, files(map[string]string{
				"0001_one.sql":   "CREATE TABLE one (k text)",
				tc.file:          "CREATE TABLE two (k text); ALTER TABLE two ADD COLUMN other text",
				"0003_three.sql": "CREATE TABLE three (k text)",
			}))
			var changed *MigrationChangedError
			require.ErrorAs(t, err, &changed)
			require.Equal(t, tc.refuse, changed)
			require.False(t, hasTable(t, db, "three"))
			require.Equal(t, []int{1, 2}, numbersOf(ledger(t, db)))
		})
	}
}

// Processes that apply the same schema at once wait for one another: each answers no error, and the ledger and the
// schema end as one Apply leaves them.
func TestAppliesAtOnceEndInOneLedger(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	fsys := files(map[string]string{
		"0001_one.sql":   "CREATE TABLE one (k text); INSERT INTO one VALUES ('a')",
		"0002_two.sql":   "CREATE TABLE two (k text); INSERT INTO two VALUES ('a')",
		"0003_three.sql": "CREATE TABLE three (k text); INSERT INTO three VALUES ('a')",
	})
	const atOnce = 4
	errs := make([]error, atOnce)
	var wg sync.WaitGroup
	for i := range atOnce {
		wg.Go(func() {
			errs[i] = Apply(t.Context(), db, fsys)
		})
	}
	wg.Wait()
	require.NoError(t, errors.Join(errs...))
	require.Len(t, ledger(t, db), 3)
	for _, table := range []string{"one", "two", "three"} {
		require.Equal(t, 1, rowsOf(t, db, table), table)
	}
}

// A lock on a session that ended is not left taken: the next Apply takes the lock instead of waiting on it.
func TestUnlockOnASessionThatEndedLeavesNoLockTaken(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	conn, pid, err := lockAdvisory(t.Context(), db, ledgerLock)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `SELECT pg_terminate_backend($1)`, pid)
	require.NoError(t, err)
	unlock(t.Context(), conn, pid, db, ledgerLock)
	require.NoError(t, Apply(t.Context(), db, files(map[string]string{"0001_one.sql": "CREATE TABLE one (k text)"})))
	require.True(t, hasTable(t, db, "one"))
}

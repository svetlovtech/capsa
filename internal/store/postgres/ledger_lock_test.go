package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The ledger's work runs on the connection that holds the lock: a pool of one connection is not left waiting for
// a second. The call is bounded, so a wait is a failure and not a hang.
func TestApplyRunsOnTheConnectionThatHoldsTheLock(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), unlockTimeout)
	defer cancel()
	fsys := files(map[string]string{"0001_one.sql": "CREATE TABLE one (k text); INSERT INTO one VALUES ('a')"})
	require.NoError(t, Apply(ctx, db, fsys))
	require.NoError(t, Apply(ctx, db, fsys), "applying again changes nothing")
	require.Equal(t, 1, rowsOf(t, db, "one"))
	require.Equal(t, []int{1}, numbersOf(ledger(t, db)))
}

// A constraint trigger that waits for the commit raises at the commit: the migration failed, by its code alone —
// the exception's text is a literal of the file — and nothing of it stays.
func TestARefusalAtTheCommitIsTheMigrationsAndCarriesNoMessage(t *testing.T) {
	pg := testdb.BarePG(t)
	db := pg.DB(t)
	const literal = "a-literal-nobody-may-see-91c4"
	fsys := files(map[string]string{
		"0001_one.sql": "CREATE TABLE one (k text)",
		"0002_two.sql": `CREATE TABLE two (k text);
			CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION '` + literal + `'; END $$;
			CREATE CONSTRAINT TRIGGER refused AFTER INSERT ON two DEFERRABLE INITIALLY DEFERRED
				FOR EACH ROW EXECUTE FUNCTION refuse();
			INSERT INTO two VALUES ('a')`,
		"0003_three.sql": "CREATE TABLE three (k text)",
	})
	err := Apply(t.Context(), db, fsys)
	var refused *MigrationFailedError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, &MigrationFailedError{Version: 2, Name: "two", SQLState: "P0001"}, refused)
	for name, form := range map[string]string{
		"error":  err.Error(),
		"widely": fmt.Sprintf("%v %+v", err, err),
	} {
		require.NotContains(t, form, literal, name)
	}
	require.True(t, hasTable(t, db, "one"))
	require.False(t, hasTable(t, db, "two"), "the commit's refusal took the migration back")
	require.False(t, hasTable(t, db, "three"), "nothing after it was applied")
	require.Equal(t, []int{1}, numbersOf(ledger(t, db)))
	// The lock went with the call that failed: a connection of another pool counts none, and the next one takes it.
	assert.Zero(t, advisoryLocks(t, pg.DB(t)))
	ctx, cancel := context.WithTimeout(t.Context(), unlockTimeout)
	defer cancel()
	conn, pid, err := lockAdvisory(ctx, db, ledgerLock)
	require.NoError(t, err)
	unlock(t.Context(), conn, pid, db, ledgerLock)
}

// A release that fails ends the session that holds the lock, and the lock with it: no connection goes back to the
// pool holding it. Under a pool of one connection the process is not ended from another connection — the call would
// wait for the pool to the end of its timeout — but the session through its own.
func TestAReleaseThatFailsTakesTheLockWithTheSession(t *testing.T) {
	pg := testdb.NewPG(t)
	db := pg.DB(t)
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), unlockTimeout)
	defer cancel()
	conn, pid, err := lockAdvisory(ctx, db, ledgerLock)
	require.NoError(t, err)
	other := pg.DB(t)
	require.Equal(t, 1, advisoryLocks(t, other))
	_, err = other.ExecContext(ctx, `REVOKE EXECUTE ON FUNCTION pg_advisory_unlock(bigint) FROM PUBLIC`)
	require.NoError(t, err)
	// A role the function is refused to: the unlock fails where the session lives on.
	_, err = conn.ExecContext(ctx, `SET ROLE pg_read_all_data`)
	require.NoError(t, err)

	unlock(ctx, conn, pid, db, ledgerLock)

	assert.Zero(t, advisoryLocks(t, other))
	conn, pid, err = lockAdvisory(ctx, db, ledgerLock)
	require.NoError(t, err, "the next one takes the lock at once")
	unlock(ctx, conn, pid, db, ledgerLock)
}

// advisoryLocks counts the ledger's lock over this database's sessions, from a connection of its own: the pool that
// holds it answers from the same session, and a session takes its own lock again.
func advisoryLocks(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
		WHERE l.locktype = 'advisory' AND l.objid = $1::oid AND l.granted AND a.datname = current_database()`, ledgerLock).Scan(&n))
	return n
}

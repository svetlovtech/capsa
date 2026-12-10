package postgres

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The ledger's work runs on the connection that holds the lock: a pool of one connection is not left waiting for
// a second. The call is bounded, so a wait is a failure and not a hang.
func TestApplyRunsOnTheConnectionThatHoldsTheLock(t *testing.T) {
	db := testdb.NewPG(t).DB(t)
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
	db := testdb.NewPG(t).DB(t)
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
	// The lock went with the call that failed: the next one takes it at once.
	ctx, cancel := context.WithTimeout(t.Context(), unlockTimeout)
	defer cancel()
	conn, pid, err := lockLedger(ctx, db)
	require.NoError(t, err)
	unlock(t.Context(), conn, pid, db)
}

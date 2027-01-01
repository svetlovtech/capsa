package postgres

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The builds of the search indexes beside one another: two processes that open one database at once. The first is
// held by hand — a transaction on a connection of its own that takes the lock of the builds and then the index's
// statement, as the store does, and stands uncommitted — and the second is the store's own call on a pool of its own.
// No time is measured: a wait ends on a state the server reports, and an open is bounded so that a wait which never
// ends is a failure and not a hang.

// openCut is the context an open runs under while the server holds it, in the test of an open that is cut off: the
// open is cut wherever it has reached — inside the build once the machine has let it take the lock — and whatever
// statement is cut leaves nothing behind.
const openCut = 2 * time.Second

// searchIndexBuild is a search index a start builds or a store turns on: the statement that builds it, as the store
// sends it, and the call that builds it — what a second process runs.
type searchIndexBuild struct {
	name, index string
	// statement is the index's, on the store given.
	statement func(s *Store) string
	// open builds the index on a database of its own.
	open func(ctx context.Context, db *sql.DB) error
}

// searchIndexBuilds are the indexes the open builds: the vector index's at a start, the normalised words' at the
// turn of the setting. A database of the stand's carries the vector index at the width the binary ships; the test
// takes it away first, so the database has none at that width — the case of a first start, a model switched, a form
// changed by an upgrade.
var searchIndexBuilds = []searchIndexBuild{
	{"the vector index", vectorIndex,
		func(*Store) string { return vectorIndexDefinition(store.VectorDim, false) },
		func(ctx context.Context, db *sql.DB) error {
			_, err := NewDim(ctx, db, store.VectorDim)
			return err
		}},
	{"the normalised words' index", normWordsIndex,
		func(s *Store) string { return s.wordIndexDefinition(`CREATE INDEX `+normWordsIndex, `text_norm`) },
		func(ctx context.Context, db *sql.DB) error {
			s, err := New(ctx, db)
			if err != nil {
				return err
			}
			return s.ensureNormIndex(ctx)
		}},
}

// heldBuild is a build of a search index held by hand: its transaction, the backend's number — for the server's
// view of who waits for whom — and the identity of the index it makes, as its own transaction reads it.
type heldBuild struct {
	tx  *sql.Tx
	pid int
	oid uint32
}

// holdBuild takes the lock of the builds on a connection of the database's and makes the index there, uncommitted to
// the end of the test.
func holdBuild(t *testing.T, db *sql.DB, index, statement string) heldBuild {
	t.Helper()
	ctx := t.Context()
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	tx, err := conn.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	var b heldBuild
	b.tx = tx
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&b.pid))
	_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, buildLock)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, statement)
	require.NoError(t, err)
	b.oid = oidOf(t, tx, index)
	require.Positive(t, b.oid, "the build made the index")
	return b
}

// oidOf is the identity of an index as the pool or a transaction reads it: 0 where none stands.
func oidOf(t *testing.T, q querier, index string) uint32 {
	t.Helper()
	var oid uint32
	err := q.QueryRowContext(t.Context(), `SELECT oid FROM pg_class WHERE relname = $1 AND relkind = 'i'`, index).Scan(&oid)
	if errors.Is(err, sql.ErrNoRows) {
		return 0
	}
	require.NoError(t, err)
	return oid
}

// buildLocksHeld counts the sessions of this database that hold the lock of the builds.
func buildLocksHeld(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
		WHERE l.locktype = 'advisory' AND l.classid = ($1::bigint >> 32)::oid AND l.objid = ($1::bigint & 4294967295)::oid
			AND l.granted AND a.datname = current_database()`, buildLock).Scan(&n))
	return n
}

// awaitNoBuildLock waits until no session of this database holds the lock of the builds, and fails while one does.
// A lock may go with its session's end rather than with the rollback — a connection is discarded when a statement
// is cut off it — and the server ends the session in its own time; no time is measured, the wait ends on a state it
// reports.
func awaitNoBuildLock(t *testing.T, db *sql.DB) {
	t.Helper()
	every := time.NewTicker(20 * time.Millisecond)
	defer every.Stop()
	for limit := 500; limit > 0; limit-- {
		if held := buildLocksHeld(t, db); held == 0 {
			return
		}
		<-every.C
	}
	t.Fatalf("a session still holds the lock of the builds: the open cut off left it behind (%d)", buildLocksHeld(t, db))
}

// A process that opens a database beside a build of a search index waits for the build and reads the index built:
// the open answers no error, and the index is the first's — the same identity, dropped and built by nobody. Read
// without a lock, the second's build would meet the first's row in the catalogue.
func TestAnOpenBesideABuildReadsTheIndexBuilt(t *testing.T) {
	for _, tc := range searchIndexBuilds {
		t.Run(tc.name, func(t *testing.T) {
			pg := testdb.NewPG(t)
			db := pg.DB(t)
			s, _ := openOn(t, db)
			other := pg.DB(t)
			ctx := t.Context()
			_, err := db.ExecContext(ctx, `DROP INDEX IF EXISTS `+tc.index)
			require.NoError(t, err)
			build := holdBuild(t, db, tc.index, tc.statement(s))

			// The second process opens while the first's build stands.
			bounded, cancel := context.WithTimeout(ctx, unlockTimeout)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- tc.open(bounded, other) }()
			awaitBlockedBy(t, db, build.pid, done)

			require.NoError(t, build.tx.Commit())
			require.NoError(t, <-done, "the open beside a build")
			assert.Equal(t, build.oid, oidOf(t, db, tc.index), "the index is the one the first built: the second read it and built none")
		})
	}
}

// An open cut off inside a build leaves no lock of the builds behind: the wait is the call's context's, and the lock
// is the transaction's — it goes with the rollback. A write in flight holds the table as a write does, so the open
// takes the lock, begins the build and waits for the table; cut there, it answers the context's error and holds
// nothing; and the next open takes the lock at once and builds the index.
func TestAnOpenCutOffInsideABuildLeavesNoLock(t *testing.T) {
	for _, tc := range searchIndexBuilds {
		t.Run(tc.name, func(t *testing.T) {
			pg := testdb.NewPG(t)
			db := pg.DB(t)
			openOn(t, db)
			ctx := t.Context()
			_, err := db.ExecContext(ctx, `DROP INDEX IF EXISTS `+tc.index)
			require.NoError(t, err)
			writer, err := db.Conn(ctx)
			require.NoError(t, err)
			t.Cleanup(func() { _ = writer.Close() })
			inFlight, err := writer.BeginTx(ctx, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = inFlight.Rollback() })
			_, err = inFlight.ExecContext(ctx, `LOCK TABLE chunks IN ROW EXCLUSIVE MODE`)
			require.NoError(t, err)

			cut, cancel := context.WithTimeout(ctx, openCut)
			defer cancel()
			err = tc.open(cut, pg.DB(t))
			require.ErrorIs(t, err, context.DeadlineExceeded, "the build's wait for the table ends with the call's context")
			awaitNoBuildLock(t, db)

			require.NoError(t, inFlight.Rollback())
			next, cancelNext := context.WithTimeout(ctx, unlockTimeout)
			defer cancelNext()
			require.NoError(t, tc.open(next, pg.DB(t)), "the next open takes the lock at once")
			assert.Positive(t, oidOf(t, db, tc.index), "and builds the index")
		})
	}
}

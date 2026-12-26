package postgres

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The number of an audit row follows the commits: two transactions begun together take their numbers in the order
// they commit, so a reader at the head has seen every row below it. The transactions are the test's own, on two
// connections of a server the test has to itself: a write's transaction is the store's, and is not held open from
// outside it.
func TestAuditNumbersFollowTheCommits(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	row := store.AuditRow{Actor: "cli:index", Action: "index.pass"}
	write := func(tx *sql.Tx, path string) error {
		return auditRow(ctx, tx, row, nil, path, map[string]any{detailChanged: true})
	}

	first, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = first.Rollback() }()
	second, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = second.Rollback() }()

	// The first takes its number and stands uncommitted: it is at nobody's head.
	require.NoError(t, write(first, "one"))
	head, err := s.AuditHead(ctx)
	require.NoError(t, err)
	assert.Zero(t, head, "a row that did not commit is at no head")

	// The second, begun with the first, waits for the first's commit before it takes a number.
	var holder int
	require.NoError(t, first.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&holder))
	done := make(chan error, 1)
	go func() { done <- write(second, "two") }()
	awaitBlockedBy(t, db, holder, done)

	// The first commits: its row is the first, alone at the head while the second stands uncommitted.
	require.NoError(t, first.Commit())
	require.NoError(t, <-done)
	head, err = s.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), head, "the second holds no number while it stands uncommitted")
	require.NoError(t, second.Commit())
	head, err = s.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(2), head, "no number was passed that a row did not take")
	rows, err := s.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "two", rows[0].Path, "newest first")
	assert.Equal(t, "one", rows[1].Path)
}

// awaitBlockedBy waits until a backend waits for a lock holder holds, or the write done carries ends first —
// the failure: it took its number while the first transaction stood. No interval is measured: the wait ends on a
// state the server reports, and only a server that answers nothing runs it out.
func awaitBlockedBy(t *testing.T, db *sql.DB, holder int, done <-chan error) {
	t.Helper()
	ctx := t.Context()
	every := time.NewTicker(20 * time.Millisecond)
	defer every.Stop()
	for limit := 500; limit > 0; limit-- {
		select {
		case err := <-done:
			t.Fatalf("the second write ended (%v) while the first transaction stood: it took a number under no lock", err)
		case <-every.C:
		}
		var blocked int
		err := db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, holder).
			Scan(&blocked)
		require.NoError(t, err)
		if blocked > 0 {
			return
		}
	}
	t.Fatal("no backend ever waited for the first transaction's lock")
}

// storeOnItsDatabase is the store on an empty database of its own, with the database open beside it: for a test
// of the package's own that speaks to what a write holds.
func storeOnItsDatabase(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		if _, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension); err != nil {
			t.Fatalf("the extension %s: %v", extension, err)
		}
	}
	s, err := New(t.Context(), db)
	if err != nil {
		t.Fatalf("the store on PostgreSQL: %v", err)
	}
	return s, db
}

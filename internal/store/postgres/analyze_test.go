package postgres

import (
	"context"
	"database/sql"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// openedURL is opened with the database's connection string beside it: for a test that opens the
// same database again as another role.
func openedURL(t *testing.T) (*Store, *sql.DB, string) {
	t.Helper()
	pg := testdb.NewPG(t)
	db := pg.DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+extension)
		require.NoError(t, err)
	}
	s, err := New(t.Context(), db)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s, db, pg.URL
}

// statOf reads what pg_stat_user_tables holds for a table: when it was analyzed last and how much
// changed since. The answers are read the moment the store's call returned, so autovacuum's timing
// is not what is pinned.
func statOf(t *testing.T, db *sql.DB, table string) (last sql.NullTime, modified int) {
	t.Helper()
	err := db.QueryRowContext(t.Context(),
		`SELECT last_analyze, n_mod_since_analyze FROM pg_stat_user_tables WHERE relname = $1`, table).
		Scan(&last, &modified)
	require.NoError(t, err, table)
	return last, modified
}

// A refresh makes every table the searches' plans read fresh: last_analyze is set and nothing is
// modified since, on tables the test wrote through the store alone.
func TestRefreshSearchStatisticsMakesTheTablesFresh(t *testing.T) {
	s, db, _ := openedURL(t)
	chunksWithVectors(t, s, 3)

	require.NoError(t, s.RefreshSearchStatistics(t.Context()))
	for _, table := range searchTables {
		last, modified := statOf(t, db, table)
		assert.True(t, last.Valid, "last_analyze is set for %s", table)
		assert.Equal(t, 0, modified, "n_mod_since_analyze is 0 for %s", table)
	}
}

// A role that owns no table and is no member of pg_maintain is answered as ErrAnalyzeDenied, with
// the server's class of the refusal and never its message. The test's server is a superuser's, so
// the role is made for the test.
func TestRefreshSearchStatisticsDeniedToARoleWithoutTheRight(t *testing.T) {
	s, db, dsn := openedURL(t)
	chunksWithVectors(t, s, 1)
	ctx := t.Context()
	const role = "capsa_no_maintain"
	_, err := db.ExecContext(ctx, `DROP ROLE IF EXISTS `+role)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE ROLE `+role+` LOGIN`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP ROLE `+role)
	})

	// The role may read everything and write nothing here; the refresh asks for its ANALYZE and
	// nothing else, so the refusal is the privilege's, before any read of the tables matters.
	_, err = db.ExecContext(ctx, `GRANT USAGE ON SCHEMA public TO `+role)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `GRANT SELECT ON ALL TABLES IN SCHEMA public TO `+role)
	require.NoError(t, err)

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.User = url.User(role)
	deniedDB, err := Open(u.String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = deniedDB.Close() })
	// A server adopted by its address may authenticate by a password the role was not given; the
	// spawned and container ones trust. A skip is counted, never a pass.
	if err := deniedDB.PingContext(ctx); err != nil {
		t.Skipf("the server does not admit the role the test made, an adopted server's auth: %v", err)
	}
	denied := &Store{db: deniedDB}

	err = denied.RefreshSearchStatistics(ctx)
	require.ErrorIs(t, err, store.ErrAnalyzeDenied)
	assert.ErrorContains(t, err, "skipped", "the server skipped the statement: no error of its own to map")

	// The statistics did not move: chunks was written through the store and never analyzed by the role.
	last, _ := statOf(t, db, "chunks")
	assert.False(t, last.Valid, "the role's ANALYZE was skipped: no statistics were made")

	// The owner's statistics stand: nothing of the answer is the role's to change.
	require.NoError(t, s.RefreshSearchStatistics(ctx))
	for _, table := range searchTables {
		last, _ := statOf(t, db, table)
		assert.True(t, last.Valid, "last_analyze is set for %s", table)
	}
}

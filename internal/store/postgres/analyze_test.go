package postgres

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5"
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
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	s, err := New(t.Context(), db)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s, db, pg.URL
}

// statOf reads what pg_stat_user_tables holds for a table: when it was analyzed last and how much
// changed since. The answers are read the moment the store's call returned, so autovacuum's timing
// is not what is pinned. The row is the relation's, resolved as the store's statement resolves its
// name — never the first row of that name.
func statOf(t *testing.T, db *sql.DB, table string) (last sql.NullTime, modified int) {
	t.Helper()
	err := db.QueryRowContext(t.Context(),
		`SELECT last_analyze, n_mod_since_analyze FROM pg_stat_user_tables WHERE relid = to_regclass($1)::oid`, table).
		Scan(&last, &modified)
	require.NoError(t, err, table)
	return last, modified
}

// dropRole takes a role the test made away: what it was granted in the test database first — a
// grant names the role, and the server refuses to drop it while one stands — then the role itself.
// A cleanup reports each refusal and goes on to its next statement.
func dropRole(t *testing.T, db *sql.DB, role string) {
	t.Helper()
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `DROP OWNED BY `+role)
	assert.NoError(t, err, "drop what the role was granted in the test database: %s", role)
	_, err = db.ExecContext(ctx, `DROP ROLE `+role)
	assert.NoError(t, err, "drop the role %s", role)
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

// A role that owns no table and is no member of pg_maintain is answered as ErrAnalyzeDenied, which
// names what the role needs — never the server's message. The test's server is a superuser's, so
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
	t.Cleanup(func() { dropRole(t, db, role) })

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
	assert.ErrorContains(t, err, "pg_maintain", "the answer names what the role needs")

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

// With track_counts off a server keeps no cumulative statistics: a successful ANALYZE moves nothing
// in pg_stat_user_tables. The refresh is answered by what the role may do, not by the statistics'
// stamps: the five statements run, and the answer is no error.
//
// track_counts is a superuser's setting. It is set for the test's database alone, so on an adopted
// server (DATABASE_URL) every other database keeps its own; there the role may not be a superuser's,
// and the server's refusal is said while the test skips — counted, never a pass. The store is
// opened after the setting: a session takes it as it starts.
func TestRefreshSearchStatisticsUnderTrackCountsOff(t *testing.T) {
	s, db, dsn := openedURL(t)
	chunksWithVectors(t, s, 2)
	ctx := t.Context()

	var name string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&name))
	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := db.ExecContext(ctx, `ALTER DATABASE `+quoted+` SET track_counts = off`); err != nil {
		if e, ok := errors.AsType[*Error](mapErr(err)); ok && e.SQLState == insufficientPrivilege {
			t.Skipf("the role may not set track_counts on an adopted server: %s", e.SQLState)
		}
		require.NoError(t, err)
	}
	t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), `ALTER DATABASE `+quoted+` RESET track_counts`) })

	off, err := Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = off.Close() })
	var setting string
	require.NoError(t, off.QueryRowContext(ctx, `SELECT current_setting('track_counts')`).Scan(&setting))
	require.Equal(t, "off", setting, "the store's sessions take the setting as they start")

	require.NoError(t, (&Store{db: off}).RefreshSearchStatistics(ctx))
	for _, table := range searchTables {
		last, _ := statOf(t, db, table)
		assert.False(t, last.Valid, "last_analyze is not set for %s: nothing is tracked", table)
	}
}

// A table of the same name in another schema is not the store's. ANALYZE takes the relation its
// name resolves to, and so does the store's read of the role's right on it: the other schema's row
// of the statistics reads as no refusal, and the store's own table is the one made fresh.
func TestRefreshSearchStatisticsWithATableOfTheSameNameInAnotherSchema(t *testing.T) {
	s, db, _ := openedURL(t)
	chunksWithVectors(t, s, 2)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `CREATE SCHEMA shadow`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE TABLE shadow.chunks (a int)`)
	require.NoError(t, err)

	may, err := s.mayAnalyze(ctx, "chunks")
	require.NoError(t, err)
	assert.True(t, may, "the right is read on the store's chunks, where ANALYZE takes them")

	require.NoError(t, s.RefreshSearchStatistics(ctx))
	for _, table := range searchTables {
		last, _ := statOf(t, db, table)
		assert.True(t, last.Valid, "last_analyze is set for %s", table)
	}
	var shadow sql.NullTime
	err = db.QueryRowContext(ctx,
		`SELECT last_analyze FROM pg_stat_user_tables WHERE relid = to_regclass('shadow.chunks')::oid`).Scan(&shadow)
	require.NoError(t, err)
	assert.False(t, shadow.Valid, "the other schema's table of the same name was not analyzed")
}

// The right is read on the relation the name resolves to, as ANALYZE takes it. A role that owns a
// table of the same name in another schema and nothing of the store's is refused: its own table is
// not the store's, and the statement takes the store's chunks and skips them. The test's server is
// a superuser's, so the role is made for the test.
func TestRefreshSearchStatisticsReadsTheRightOnTheStoresTable(t *testing.T) {
	s, db, dsn := openedURL(t)
	chunksWithVectors(t, s, 1)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `CREATE SCHEMA shadow`)
	require.NoError(t, err)
	const role = "capsa_shadow_owner"
	_, err = db.ExecContext(ctx, `DROP ROLE IF EXISTS `+role)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE ROLE `+role+` LOGIN`)
	require.NoError(t, err)
	t.Cleanup(func() { dropRole(t, db, role) })
	_, err = db.ExecContext(ctx, `CREATE TABLE shadow.chunks (a int)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ALTER TABLE shadow.chunks OWNER TO `+role)
	require.NoError(t, err)
	// The schema's usage, so the store's chunks resolve by their name on the search_path.
	_, err = db.ExecContext(ctx, `GRANT USAGE ON SCHEMA public TO `+role)
	require.NoError(t, err)

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.User = url.User(role)
	ownDB, err := Open(u.String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = ownDB.Close() })
	// A server adopted by its address may authenticate by a password the role was not given; the
	// spawned and container ones trust. A skip is counted, never a pass.
	if err := ownDB.PingContext(ctx); err != nil {
		t.Skipf("the server does not admit the role the test made, an adopted server's auth: %v", err)
	}

	err = (&Store{db: ownDB}).RefreshSearchStatistics(ctx)
	require.ErrorIs(t, err, store.ErrAnalyzeDenied)
	assert.ErrorContains(t, err, "skipped chunks", "the store's chunks were the statement's, and the server skipped them")

	// The role's own table of the same name was not analyzed: nothing of the statement was its.
	var shadow sql.NullTime
	err = db.QueryRowContext(ctx,
		`SELECT last_analyze FROM pg_stat_user_tables WHERE relid = to_regclass('shadow.chunks')::oid`).Scan(&shadow)
	require.NoError(t, err)
	assert.False(t, shadow.Valid, "the other schema's table of the same name was not analyzed")
}

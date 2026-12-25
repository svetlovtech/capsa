package postgres

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The session's read and the janitor's page go through their indexes: neither reads the whole table. The
// planner chooses by the table's size, so the table is given one.
func TestTheSessionReadAndTheJanitorGoThroughTheirIndexes(t *testing.T) {
	pg := testdb.NewPG(t)
	ctx := t.Context()
	db := pg.DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	_, err := New(ctx, db)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO users (id, login, password_hash, created_at) VALUES ('u1', 'ada', 'held', now())`)
	require.NoError(t, err)
	// Sessions that end one second apart: a third ran out, the rest are live.
	_, err = db.ExecContext(ctx, `INSERT INTO sessions (id, user_id, hash, created_at, expires_at, data)
		SELECT 's' || g, 'u1', lpad(to_hex(g), 64, '0'), now() - interval '3 hours',
			now() - interval '3 hours' + make_interval(secs => g), jsonb_build_object('user_login', 'ada')
		FROM generate_series(1, 20000) g`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ANALYZE sessions`)
	require.NoError(t, err)

	plan := func(query string, args ...any) string { return planOf(t, db, query, args...) }

	read := plan(getSessionSQL, strings.Repeat("0", 59)+"abc")
	t.Logf("the read's plan:\n%s", read)
	assert.Contains(t, read, "Index Scan using sessions_by_hash on sessions s", read)
	assert.NotContains(t, read, "Seq Scan on sessions", read)
	janitor := plan(expireSQL, 256)
	t.Logf("the janitor's plan:\n%s", janitor)
	assert.Contains(t, janitor, "Index Scan using sessions_that_ran_out on sessions", janitor)
	assert.Contains(t, janitor, "Index Cond: (expires_at <= now())", janitor)
	// The index brings the rows in the order of expires_at, and the sort by id goes forward from the first one:
	// the page stops at its limit. A plain Sort reads every session that ran out before the first is given back.
	assert.Contains(t, janitor, "Incremental Sort", janitor)
	assert.Contains(t, janitor, "Presorted Key: sessions_1.expires_at", janitor)
	assert.Contains(t, janitor, "Tid Scan on sessions", janitor)
	assert.NotContains(t, janitor, "Seq Scan on sessions", janitor)
}

// planOf answers the plan of a query, its lines joined: costs are off, the nodes and their indexes are named.
func planOf(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `EXPLAIN (COSTS OFF) `+query, args...)
	require.NoError(t, err)
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		lines = append(lines, line)
	}
	require.NoError(t, rows.Err())
	return strings.Join(lines, "\n")
}

// The read of a session takes its user's grants under the primary key of user_bundles: the grants of one user
// are a page of one key, never the table. The planner chooses by the table's size and by how many users share
// it: a table that one user holds alone is that user's own page, and a wider row moves the read of it to the
// table's whole scan. So the table is given many — twenty thousand users holding one base each — and the
// session's user a page of its own.
func TestTheSessionReadTakesTheGrantsUnderTheirPrimaryKey(t *testing.T) {
	pg := testdb.NewPG(t)
	ctx := t.Context()
	db := pg.DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	_, err := New(ctx, db)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO users (id, login, password_hash, created_at) VALUES ('u1', 'ada', 'held', now())`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO users (id, login, password_hash, created_at)
		SELECT 'v' || g, 'l' || g, 'held', now() FROM generate_series(1, 20000) g`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		SELECT 'b' || g, 's' || g, '{}'::jsonb, now(), now() FROM generate_series(1, 20000) g`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO user_bundles (user_id, bundle_id)
		SELECT 'v' || g, 'b' || g FROM generate_series(1, 20000) g`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		SELECT 'a' || g, 't' || g, '{}'::jsonb, now(), now() FROM generate_series(1, 20) g`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO user_bundles (user_id, bundle_id)
		SELECT 'u1', 'a' || g FROM generate_series(1, 20) g`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ANALYZE user_bundles`)
	require.NoError(t, err)

	read := planOf(t, db, getSessionSQL, strings.Repeat("0", 59)+"abc")
	t.Logf("the read's plan:\n%s", read)
	assert.Contains(t, read, "Index Scan using user_bundles_pkey on user_bundles ub", read)
	assert.Contains(t, read, "Index Cond: (user_id = u.id)", read)
	assert.NotContains(t, read, "Seq Scan on user_bundles", read)
}

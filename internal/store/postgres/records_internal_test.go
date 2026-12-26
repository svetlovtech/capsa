package postgres

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The statements of the family as the database plans them, and the one text they never name. This is the
// package's own test: the statements are its constants.

// recordsStore is the store on an empty database with the schema and the extensions on it.
func recordsStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		if _, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension); err != nil {
			t.Fatalf("the extension %s: %v", extension, err)
		}
	}
	s, err := New(t.Context(), db)
	require.NoError(t, err)
	return s, db
}

// plan is what the server answers to EXPLAIN of a statement with its parameters.
func plan(t *testing.T, db *sql.DB, statement string, args ...any) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `EXPLAIN `+statement, args...)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		lines = append(lines, line)
	}
	require.NoError(t, rows.Err())
	return strings.Join(lines, "\n")
}

// The walk of the query log names the query's text nowhere: once the table, and of a row's data four keys and
// the bundle.
func TestThePulseNamesNoQuery(t *testing.T) {
	for _, c := range []struct {
		bundles []string
	}{
		{bundles: nil},
		{bundles: []string{"b"}},
	} {
		statement, args := pulseQueriesStatement(time.Now(), c.bundles, 10)
		require.Len(t, args, 2+len(c.bundles))
		require.Equal(t, 1, strings.Count(statement, "query"), "the table's name alone: %s", statement)
		require.NotContains(t, statement, "'query'", "the query's text is never named")
	}
}

// The feed's page, the seek, the query log's page and the prune's read an index: none scans a table whole. The
// log is seeded over 6,000 seconds. The seek is asked twice: a time most rows stand after, and one few do. The
// prune's page is asked of the oldest thousand rows of the query log.
func TestTheRecordsReadAnIndex(t *testing.T) {
	_, db := recordsStore(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `INSERT INTO audit_log (seq, at, action, path, changed, data)
		SELECT n, now() - make_interval(secs => n), 'concept.put', 'p' || (n % 50), true, '{"detail":{"version":1}}'
		FROM generate_series(1, 6000) AS n`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO query_log (at, tool, mode, data)
		SELECT now() - make_interval(secs => n), 'memory_search', 'vector', '{"query":"x","latency_ms":1,"results":1}'
		FROM generate_series(1, 2000) AS n`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ANALYZE audit_log, query_log`)
	require.NoError(t, err)

	feed, feedArgs := feedStatement(3000, nil, 50, nil, false)
	recent, recentArgs := feedStatement(0, nil, 50, []string{"b"}, true)
	newest, newestArgs := feedStatement(0, nil, 50, nil, true)
	path := "p3"
	concept, conceptArgs := feedStatement(0, &path, 50, nil, false)
	queries, queriesArgs := pulseQueriesStatement(time.Now().Add(-time.Minute), nil, 1000)
	changes, changesArgs := pulseChangesStatement(time.Now().Add(-time.Minute), nil, 1000)
	cases := map[string]struct {
		statement string
		args      []any
	}{
		"the feed's page":           {feed, feedArgs},
		"the newest of the feed":    {newest, newestArgs},
		"the newest of a bundle":    {recent, recentArgs},
		"a concept's rows":          {concept, conceptArgs},
		"the seek, most rows after": {seekSQL, []any{time.Now().Add(-50 * time.Minute)}},
		"the seek, few rows after":  {seekSQL, []any{time.Now().Add(-30 * time.Second)}},
		"the query log's page":      {`SELECT ` + queryLogColumns + ` FROM query_log ORDER BY id DESC LIMIT $1`, []any{50}},
		"the pulse's queries":       {queries, queriesArgs},
		"the pulse's changes":       {changes, changesArgs},
		"the prune's page":          {prunePageSQL, []any{int64(1000), time.Now().Add(-time.Minute), 100}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := plan(t, db, c.statement, c.args...)
			t.Logf("\n%s", p)
			require.NotContains(t, p, "Seq Scan", "a table is scanned whole:\n%s", p)
		})
	}
}

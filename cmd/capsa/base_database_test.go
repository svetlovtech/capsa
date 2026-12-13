package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// dropTemplate drops the template the bases' databases are made from, if one stands: a test starts without one.
func dropTemplate(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "capsa_template" WITH (FORCE)`)
	require.NoError(t, err)
}

// dropDatabases drops the named databases when the test ends: by a context of the test's own, bounded, with its
// error checked. The test's context is cancelled before its cleanups run, so a DROP sent under it never reaches
// the server, and the database stays on an adopted one.
func dropDatabases(t *testing.T, db *sql.DB, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, err := db.ExecContext(ctx, `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			assert.NoError(t, err)
		})
	}
}

// With CAPSA_DATABASE_PER_BASE on, the CLI's import makes a base in a database of its own and its export gives the
// bytes the home gives. No server has to start on the home first: with no template standing the import stands it — the
// same work as a start's — and goes on.
func TestWithTheSettingOnTheCLIMakesABaseInItsOwnDatabase(t *testing.T) {
	clearSettings(t)
	home, db, dsn := teststore.StoreOnDB(t)
	dropTemplate(t, db)
	t.Cleanup(func() { dropTemplate(t, db) })
	t.Setenv(envDatabaseURL, dsn)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)

	// The home's export of the fixture, with the setting off: what a base's own export is held to.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	_, err = cliRun(t, "import", flagDir, smoke, flagSlug, "inthehome")
	require.NoError(t, err)
	inTheHome := filepath.Join(t.TempDir(), "home")
	_, err = cliRun(t, "export", flagDir, inTheHome, flagSlug, "inthehome")
	require.NoError(t, err)

	t.Setenv("CAPSA_DATABASE_PER_BASE", "on")

	// No template stands on a home no start has stood it on: the import stands it and imports.
	stands, err := home.HasDatabase(t.Context(), store.TemplateDatabase)
	require.NoError(t, err)
	require.False(t, stands)
	_, err = cliRun(t, "import", flagDir, smoke, flagSlug, "own")
	require.NoError(t, err, "the import stands the template and goes on")
	stands, err = home.HasDatabase(t.Context(), store.TemplateDatabase)
	require.NoError(t, err)
	assert.True(t, stands, "the template stands: the import made it")

	b, err := home.GetBundle(t.Context(), "own")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database, "the registry names the base's database")
	stands, err = home.HasDatabase(t.Context(), b.Database)
	require.NoError(t, err)
	assert.True(t, stands)
	contents, err := home.ListConceptContents(t.Context(), "own")
	require.NoError(t, err)
	assert.Empty(t, contents, "the home holds none of the base's concepts")

	own := filepath.Join(t.TempDir(), "own")
	_, err = cliRun(t, "export", flagDir, own, flagSlug, "own")
	require.NoError(t, err)
	assert.Equal(t, treeFiles(t, inTheHome), treeFiles(t, own), "the export is the home's, file for file and byte for byte")
}

// With the setting on, the CLI's import as a role without CREATEDB is refused before anything is written: the grant
// is named, the template is not asked for, and neither a template nor a base is made. The role logs in with no
// password: the server of the tests trusts every local role.
func TestWithTheSettingOnTheCLIIsRefusedToARoleWithoutCREATEDB(t *testing.T) {
	clearSettings(t)
	home, db, dsn := teststore.StoreOnDB(t)
	dropTemplate(t, db)
	t.Cleanup(func() { dropTemplate(t, db) })
	const limited = "capsa_cli_limited"
	_, err := db.ExecContext(t.Context(), `CREATE ROLE "capsa_cli_limited" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	for _, grant := range []string{
		`GRANT ALL ON ALL TABLES IN SCHEMA public TO "capsa_cli_limited"`,
		`GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO "capsa_cli_limited"`,
		`GRANT USAGE ON SCHEMA public TO "capsa_cli_limited"`,
	} {
		_, err = db.ExecContext(t.Context(), grant)
		require.NoError(t, err)
	}
	// What the role was granted names it: the grants go before the role does.
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP OWNED BY "capsa_cli_limited"`)
		_, _ = db.ExecContext(context.Background(), `DROP ROLE "capsa_cli_limited"`)
	})
	asRole, err := url.Parse(dsn)
	require.NoError(t, err)
	asRole.User = url.User(limited)
	t.Setenv(envDatabaseURL, asRole.String())
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	t.Setenv("CAPSA_DATABASE_PER_BASE", "on")
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)

	_, err = cliRun(t, "import", flagDir, smoke, flagSlug, "refused")
	require.Error(t, err)
	assert.ErrorContains(t, err, "ALTER ROLE "+limited+" CREATEDB")
	assert.NotContains(t, err.Error(), store.TemplateStatements, "the template is not asked for")
	_, err = home.GetBundle(t.Context(), "refused")
	assert.ErrorIs(t, err, store.ErrNotFound, "no row names a base that was not made")
	stands, err := home.HasDatabase(t.Context(), store.TemplateDatabase)
	require.NoError(t, err)
	assert.False(t, stands, "no template was made")
}

// With the setting on, `capsa index` spans as the passes it calls do: its figures are the sums over every base's
// database. Two bases in two databases are imported with no embeddings endpoint and the normalised words off, so
// every chunk waits where it is; the command embeds each in the database it waits in, makes their words and their
// concepts' near edges there, and answers the sums — and nothing waits in either after.
func TestWithTheSettingOnTheIndexFiguresAreTheSums(t *testing.T) {
	clearSettings(t)
	home, db, dsn := teststore.StoreOnDB(t)
	dropTemplate(t, db)
	t.Cleanup(func() { dropTemplate(t, db) })
	t.Setenv(envDatabaseURL, dsn)
	t.Setenv("CAPSA_DATABASE_PER_BASE", "on")
	t.Setenv("CAPSA_FTS_NORM", "0")
	(&capsa.Config{DatabaseURL: dsn, DatabasePerBase: true}).EnsureTemplate(t.Context(), home, slog.New(slog.NewTextHandler(io.Discard, nil)))
	smoke, err := filepath.Abs("../../testdata/smoke") // absolute before the first runArgs: each call changes the working directory
	require.NoError(t, err)
	for _, slug := range []string{"own-a", "own-b"} {
		_, err = cliRun(t, "import", flagDir, smoke, flagSlug, slug, "--index=false")
		require.NoError(t, err)
	}

	// What waits in the database of each base, read there.
	const (
		unembedded   = `SELECT count(*) FROM chunks WHERE embedding IS NULL`
		unnormalised = `SELECT count(*) FROM chunks WHERE text_norm IS NULL`
		waitingNear  = `SELECT count(*) FROM concepts WHERE near_queued IS NOT NULL`
	)
	count := func(database *sql.DB, query string) int {
		t.Helper()
		var n int
		require.NoError(t, database.QueryRowContext(t.Context(), query).Scan(&n))
		return n
	}
	var pending, unworded, near int
	databases := make([]*sql.DB, 0, 2)
	for _, slug := range []string{"own-a", "own-b"} {
		b, err := home.GetBundle(t.Context(), slug)
		require.NoError(t, err)
		require.NotEmpty(t, b.Database, "a base in a database of its own")
		in, err := postgres.InDatabase(dsn, b.Database)
		require.NoError(t, err)
		own, err := postgres.Open(in)
		require.NoError(t, err)
		t.Cleanup(func() { _ = own.Close() })
		databases = append(databases, own)
		require.Positive(t, count(own, unembedded), "the chunks wait in the database of "+slug)
		pending += count(own, unembedded)
		unworded += count(own, unnormalised)
		near += count(own, waitingNear)
	}
	require.Positive(t, unworded)
	require.Positive(t, near)

	endpoint := embeddingsServer(t)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", endpoint.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")
	t.Setenv("CAPSA_FTS_NORM", "1")
	code, out := runArgs(t, keyIndex)
	require.Equal(t, exitOK, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, pending, got["embedded"], "one chunk embedded where it waited, and the sum answered")
	assert.EqualValues(t, unworded, got["normalised_words"], "the words' pass over every database")
	assert.EqualValues(t, near, got["near_edges"], "the near pass over every database")
	assert.Equal(t, true, got["analyzed"], "the statistics in every database")
	for _, own := range databases {
		assert.Zero(t, count(own, unembedded))
		assert.Zero(t, count(own, unnormalised))
		assert.Zero(t, count(own, waitingNear))
	}
}

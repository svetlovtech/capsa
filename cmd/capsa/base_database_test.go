package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/url"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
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
// same work as a start's — and goes on. Each command closes the base's store at its end: no session of it stands on
// the server once the command is over.
func TestWithTheSettingOnTheCLIMakesABaseInItsOwnDatabase(t *testing.T) {
	clearSettings(t)
	home, db, dsn := teststore.StoreOnDB(t)
	dropTemplate(t, db)
	t.Cleanup(func() { dropTemplate(t, db) })
	t.Setenv(envDatabaseURL, dsn)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	// The server ends a closed session in its own time, so the count is asked again until it is none. A pool left open
	// by a command is never none: the tests run every command in one process, and its connections stay taken.
	ctx := t.Context()
	noSessionLeft := func(database string) {
		t.Helper()
		require.Eventually(t, func() bool {
			n, err := sessionsOn(ctx, db, database)
			return err == nil && n == 0
		}, 10*time.Second, 5*time.Millisecond, "a session of the base's database stands after the command's end")
	}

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
	noSessionLeft(b.Database)
	contents, err := home.ListConceptContents(t.Context(), "own")
	require.NoError(t, err)
	assert.Empty(t, contents, "the home holds none of the base's concepts")

	own := filepath.Join(t.TempDir(), "own")
	_, err = cliRun(t, "export", flagDir, own, flagSlug, "own")
	require.NoError(t, err)
	assert.Equal(t, treeFiles(t, inTheHome), treeFiles(t, own), "the export is the home's, file for file and byte for byte")
	noSessionLeft(b.Database)
}

// sessionsOn counts the sessions the server holds on a database: none when no pool of it stands open.
func sessionsOn(ctx context.Context, db *sql.DB, database string) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = $1`, database).Scan(&n)
	return n, err
}

// With CAPSA_DATABASE_PER_BASE on, what `capsa init --database … --bundle` reads depends on the rights of the role the
// home's env file names — the role's attributes set one by one — on a home no template stood on. Without CREATEDB the
// import is refused naming the grant, which the summary names with the three statements, and neither a template nor a base
// is made. With CREATEDB and no superuser's right — the role capsa init makes — the init stands the template itself: its
// database as the role, which owns it, and the two extensions as the superuser, for the role is refused them on an image
// whose extensions are not trusted. The import runs to its end: the bundle is a base in a database of its own. A second run
// finds the template standing and leaves it. Each refusal leaves the rest of the home standing.
func TestWithTheSettingOnInitStandsTheTemplateByTheRightsOfItsRole(t *testing.T) {
	clearSettings(t)
	p := testdb.NewPG(t)
	admin := p.DB(t)
	// The names are the run's own: whatever an earlier test's home left on them is dropped, so the run meets a server that
	// carries nothing of capsa's and no template.
	dropInitNames(t, admin)
	t.Cleanup(func() { dropInitNames(t, admin) })
	useSystemd(t, true)
	home := filepath.Join(t.TempDir(), "home")
	bundle, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")

	// The home as capsa init makes it, with the setting off: the role, the database, the login and the tokens.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	code, out, _ := initRun(t, "init", "--home", home, "--database", p.URL, "--login", "owner")
	require.Equal(t, exitOK, code, out.stderr)
	env, err := godotenv.Read(filepath.Join(home, initEnvName))
	require.NoError(t, err)
	role, err := postgres.Open(env[initKeyDatabaseURL])
	require.NoError(t, err)
	t.Cleanup(func() { _ = role.Close() })
	st, err := postgres.New(t.Context(), role)
	require.NoError(t, err)

	// rerun grants the role what the run gives it, then imports the bundle under a new slug: the exit code, stderr and
	// the document are the answer.
	rerun := func(grant string) (int, string, *initDoc) {
		t.Helper()
		_, err := admin.ExecContext(t.Context(), grant)
		require.NoError(t, err)
		code, out, doc := initRun(t, "init", "--home", home, "--database", p.URL, "--login", "owner", "--bundle", bundle, "--slug", "smoke", "--yes")
		return code, out.stderr, &doc
	}
	templateStands := func() bool {
		t.Helper()
		stands, err := hasDatabase(t, admin, store.TemplateDatabase)
		require.NoError(t, err)
		return stands
	}
	templateOwner := func() string {
		t.Helper()
		var owner string
		require.NoError(t, admin.QueryRowContext(t.Context(),
			`SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = $1`, store.TemplateDatabase).Scan(&owner))
		return owner
	}
	noBase := func(message string) {
		t.Helper()
		_, err := st.GetBundle(t.Context(), "smoke")
		assert.ErrorIs(t, err, store.ErrNotFound, message)
	}

	// Without CREATEDB: the grant is named with the three statements, and nothing is asked of the template.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "on")
	code, stderr, doc := rerun(`ALTER ROLE capsa NOCREATEDB`)
	require.Equal(t, exitFail, code, stderr)
	assert.Equal(t, "import", doc.Stopped)
	assert.Equal(t, initDatabaseKept, doc.Database.Status, "the role and the database stand: nothing is made again")
	assert.Empty(t, doc.Database.Template)
	assert.Contains(t, stderr, "ALTER ROLE capsa CREATEDB")
	assert.Contains(t, stderr, store.TemplateStatements, "the grant is named with the three statements")
	assert.False(t, templateStands(), "no template was made")
	noBase("no base was made")

	// With CREATEDB and no superuser's right: the init stands the template itself, and the import runs to its end.
	code, stderr, doc = rerun(`ALTER ROLE capsa CREATEDB`)
	require.Equal(t, exitOK, code, stderr)
	assert.Equal(t, initDatabaseKept, doc.Database.Status)
	assert.Equal(t, initTemplateMade, doc.Database.Template)
	require.Len(t, doc.Imports, 1)
	assert.True(t, doc.Imports[0].Complete)
	assert.EqualValues(t, 3, doc.Imports[0].Stats.Created)
	assert.True(t, templateStands(), "the init stood the template")
	assert.Equal(t, "capsa", templateOwner(), "the role owns the template, and copies it when a base is made")

	// The bundle is a base in a database of its own: the home holds none of it, and the base's database all of it.
	b, err := st.GetBundle(t.Context(), "smoke")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database, "the registry names the base's database")
	stands, err := st.HasDatabase(t.Context(), b.Database)
	require.NoError(t, err)
	assert.True(t, stands)
	contents, err := st.ListConceptContents(t.Context(), "smoke")
	require.NoError(t, err)
	assert.Empty(t, contents, "the home holds none of the base's concepts")
	in, err := postgres.InDatabase(env[initKeyDatabaseURL], b.Database)
	require.NoError(t, err)
	own, err := postgres.Open(in)
	require.NoError(t, err)
	t.Cleanup(func() { _ = own.Close() })
	base, err := postgres.New(t.Context(), own)
	require.NoError(t, err)
	contents, err = base.ListConceptContents(t.Context(), "smoke")
	require.NoError(t, err)
	assert.Len(t, contents, 3)

	// A second run finds the template standing and leaves it alone: the document says stood.
	code, stderr, doc = rerun(`ALTER ROLE capsa CREATEDB`)
	require.Equal(t, exitOK, code, stderr)
	assert.Equal(t, initTemplateStood, doc.Database.Template)
	assert.Equal(t, "capsa", templateOwner())

	// The run leaves nothing the next test's cleanup stumbles on. A copy of the template keeps the owner of what it
	// copies: this one is the superuser's, and still holds the role's tables — the server refuses DROP ROLE while
	// one of them stands, wherever the copy was made. The fixture drops every database where the role owns
	// something before the role.
	const copyName = "capsa_template_copy_of_the_superuser"
	t.Cleanup(func() { dropDatabases(t, admin, copyName) })
	_, err = admin.ExecContext(t.Context(), `CREATE DATABASE "`+copyName+`" TEMPLATE "`+store.TemplateDatabase+`"`)
	require.NoError(t, err)
	dropInitNames(t, admin)
	stands, err = hasDatabase(t, admin, copyName)
	require.NoError(t, err)
	assert.False(t, stands, "the copy of the template is dropped before the role")
	var roles int
	require.NoError(t, admin.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_roles WHERE rolname = 'capsa'`).Scan(&roles))
	assert.Zero(t, roles, "the role is dropped once nothing of its stands")
}

// hasDatabase says whether a database of the name stands on the server the pool reaches.
func hasDatabase(t *testing.T, db *sql.DB, name string) (bool, error) {
	t.Helper()
	var stands bool
	err := db.QueryRowContext(t.Context(), `SELECT count(*) > 0 FROM pg_database WHERE datname = $1`, name).Scan(&stands)
	return stands, err
}

// ownedDatabases names the databases where a role owns something on the server the pool reaches: the database
// itself, or an object in it. A copy of a template keeps the owner of what it copies, so a base's database made
// from a template the role stood holds the role's tables whoever made the copy — and the server refuses DROP ROLE
// while one object of the role's stands in any database (PostgreSQL 17.12, the pinned image, 2026-12-13).
func ownedDatabases(t *testing.T, db *sql.DB, role string) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `
		SELECT d.datname
		FROM (SELECT oid FROM pg_roles WHERE rolname = $1) AS r
		JOIN pg_database AS d
		  ON d.datdba = r.oid OR d.oid IN (SELECT s.dbid FROM pg_shdepend AS s
		                                  WHERE s.refclassid = 'pg_authid'::regclass AND s.refobjid = r.oid AND s.deptype = 'o')
		ORDER BY d.datname`, role)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var owned []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		owned = append(owned, name)
	}
	require.NoError(t, rows.Err())
	return owned
}

// dropInitNames drops what capsa init leaves on a server as a superuser — the template, every database where the
// role it makes owns something (its own, and a base's made from its template by anyone), and the role — so a run
// meets nothing of capsa's, and a later one drops a role nothing of its stands.
func dropInitNames(t *testing.T, db *sql.DB) {
	t.Helper()
	dropTemplate(t, db)
	for _, name := range slices.Concat(ownedDatabases(t, db, "capsa"), []string{"capsa"}) {
		_, err := db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
		require.NoError(t, err)
	}
	_, err := db.ExecContext(context.Background(), `DROP ROLE IF EXISTS "capsa"`)
	require.NoError(t, err)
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

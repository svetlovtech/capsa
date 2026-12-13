package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The tests' server answers on the loopback without a password; the names below are the tests' own, so a server
// that is not the test binary's is never met on them.
const (
	initTestImageDefault = "ghcr.io/svetlovtech/capsa-pg:17"
	initTestVolumePrefix = "capsa-init-test"
)

// serverOf is the address of the server a test database lives on: the same host, the server's own database.
func serverOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.Path, u.RawPath = "/postgres", ""
	return u.String()
}

// adminOf opens the server's own database as the tests' superuser.
func adminOf(t *testing.T, server string) *sql.DB {
	t.Helper()
	db, err := postgres.Open(server)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// roleExists and databaseExists read the catalogue: a name is there, or it is not.
func roleExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM pg_roles WHERE rolname = $1`, name).Scan(&count))
	return count > 0
}

func databaseExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM pg_database WHERE datname = $1`, name).Scan(&count))
	return count > 0
}

// installedExtensions reads the extensions a database holds.
func installedExtensions(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT extname FROM pg_extension`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	held := map[string]bool{}
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		held[name] = true
	}
	require.NoError(t, rows.Err())
	return held
}

// initTestImage is the server image the restart test runs: the one the tests' own containers run.
func initTestImage() string {
	if v := os.Getenv("PG_IMAGE"); v != "" {
		return v
	}
	return initTestImageDefault
}

// dockerRun runs docker and answers its output. An image that cannot be had skips the test when it is the default
// one, as the tests' own containers do; a named image was asked for, and its failure is the test's failure.
func dockerRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil && os.Getenv("PG_IMAGE") == "" && len(args) > 0 && args[0] == "run" {
		t.Skipf("the image %s did not start: %s", initTestImage(), strings.TrimSpace(string(out)))
	}
	require.NoError(t, err, "docker %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	return strings.TrimSpace(string(out))
}

// containerPort reads the loopback port a container's 5432 answers on.
func containerPort(t *testing.T, name string) string {
	t.Helper()
	out := dockerRun(t, "port", name, "5432/tcp")
	_, port, found := strings.Cut(out, ":")
	require.True(t, found, "the port of %s: %q", name, out)
	return port
}

// initTestWaitReady waits for a fresh server to answer a ping. A container's first start runs initdb, and the wait is
// generous for a slow machine; no interval is measured.
func initTestWaitReady(t *testing.T, dsn string) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		db, err := postgres.Open(dsn)
		require.NoError(t, err)
		pingErr := db.PingContext(t.Context())
		_ = db.Close()
		if pingErr == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server did not answer a ping in 90s: %v", pingErr)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// One run on a server that was started with the line: the role, the database and the two extensions are made and
// marked, the address the caller keeps is the role's, and the role alone passes what a start asks, the schema
// included.
func TestInitDatabasePreparesAnEmptyServer(t *testing.T) {
	p := testdb.NewPG(t)
	opt := initDatabaseOptions{Role: "capsa_init_r1", Database: "capsa_init_d1"}
	var out strings.Builder
	res, err := prepareExistingDatabase(t.Context(), p.URL, "", opt, &out)
	require.NoError(t, err, "%s", out.String())
	require.Equal(t, initDatabaseMade, res.View.Status)
	require.False(t, res.Restart)
	require.NotEmpty(t, res.View.Password)
	require.Contains(t, out.String(), "making the role "+opt.Role)
	require.NotContains(t, out.String(), "postgres://", "the given address is echoed nowhere")

	// The address for the env file is the role's, with the password in its userinfo alone.
	u, err := url.Parse(res.URL)
	require.NoError(t, err)
	require.Equal(t, opt.Role, u.User.Username())
	password, set := u.User.Password()
	require.True(t, set, "the address carries the role's password")
	require.NotEmpty(t, password)
	require.Equal(t, "/"+opt.Database, u.Path)

	admin := adminOf(t, p.URL)
	require.True(t, roleExists(t, admin, opt.Role))
	require.True(t, databaseExists(t, admin, opt.Database))
	roleAttributes(t, admin, opt.Role)
	var mark string
	require.NoError(t, admin.QueryRowContext(t.Context(),
		`SELECT COALESCE(shobj_description((SELECT oid FROM pg_roles WHERE rolname = $1), 'pg_authid'), '')`,
		opt.Role).Scan(&mark))
	require.Equal(t, initDatabaseMark, mark)
	require.NoError(t, admin.QueryRowContext(t.Context(),
		`SELECT COALESCE(shobj_description((SELECT oid FROM pg_database WHERE datname = $1), 'pg_database'), '')`,
		opt.Database).Scan(&mark))
	require.Equal(t, initDatabaseMark, mark)
	var owner string
	require.NoError(t, admin.QueryRowContext(t.Context(),
		`SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = $1`, opt.Database).Scan(&owner))
	require.Equal(t, opt.Role, owner)

	// As the role: the two extensions, what a start asks, and the schema the ledger brings.
	db, err := postgres.Open(res.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, postgres.Require(t.Context(), db))
	held := installedExtensions(t, db)
	require.True(t, held[postgres.VectorExt])
	require.True(t, held[postgres.TextSearchExt])
	var rows int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM schema_migrations`).Scan(&rows))
	require.Positive(t, rows)
	st, err := postgres.New(t.Context(), db)
	require.NoError(t, err, "a second start makes nothing and is answered again")
	require.NoError(t, st.Close())
}

// roleAttributes reads the role's rights from pg_roles: it may log in and make a database — a base lives in one of
// its own by default — and is neither a superuser nor a maker of roles nor one that replicates.
func roleAttributes(t *testing.T, admin *sql.DB, role string) {
	t.Helper()
	var superuser, createdb, createrole, replication, login bool
	require.NoError(t, admin.QueryRowContext(t.Context(),
		`SELECT rolsuper, rolcreatedb, rolcreaterole, rolreplication, rolcanlogin FROM pg_roles WHERE rolname = $1`,
		role).Scan(&superuser, &createdb, &createrole, &replication, &login))
	require.False(t, superuser)
	require.True(t, createdb)
	require.False(t, createrole)
	require.False(t, replication)
	require.True(t, login)
}

// A marked role that stands without the right to make a database — made by a capsa init before it gave it, or one an
// administrator withheld the right from — is altered by nothing: capsa never widens a right. The summary names the
// grant in one line, and the document carries it.
func TestInitDatabaseNamesTheGrantOfARoleThatStandsWithoutIt(t *testing.T) {
	p := testdb.NewPG(t)
	admin := adminOf(t, p.URL)
	opt := initDatabaseOptions{Role: "capsa_init_r3", Database: "capsa_init_d3"}
	_, err := admin.ExecContext(t.Context(), `CREATE ROLE `+opt.Role+` LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION`)
	require.NoError(t, err)
	_, err = admin.ExecContext(t.Context(), `COMMENT ON ROLE `+opt.Role+` IS '`+initDatabaseMark+`'`)
	require.NoError(t, err)

	var out strings.Builder
	res, err := prepareExistingDatabase(t.Context(), p.URL, "", opt, &out)
	require.NoError(t, err, "%s", out.String())
	require.Equal(t, initDatabaseMade, res.View.Status)
	var createdb bool
	require.NoError(t, admin.QueryRowContext(t.Context(),
		`SELECT rolcreatedb FROM pg_roles WHERE rolname = $1`, opt.Role).Scan(&createdb))
	require.False(t, createdb, "a role that stands is never altered")
	require.Equal(t, "ALTER ROLE "+opt.Role+" CREATEDB", res.View.Grant)
	require.Equal(t, 1, strings.Count(out.String(), res.View.Grant), "the summary names the grant in one line")
	require.Contains(t, out.String(), "an administrator runs: "+res.View.Grant)
	require.NotContains(t, out.String(), "postgres://", "the given address is echoed nowhere")

	// A second run reads the role as it stands: the same line, and still no ALTER ROLE of capsa's.
	out.Reset()
	res2, err := prepareExistingDatabase(t.Context(), p.URL, res.URL, opt, &out)
	require.NoError(t, err, "%s", out.String())
	require.Equal(t, initDatabaseKept, res2.View.Status)
	require.Equal(t, res.View.Grant, res2.View.Grant)
	require.Equal(t, 1, strings.Count(out.String(), res.View.Grant))
	require.NoError(t, admin.QueryRowContext(t.Context(),
		`SELECT rolcreatedb FROM pg_roles WHERE rolname = $1`, opt.Role).Scan(&createdb))
	require.False(t, createdb)
}

// A second run over what the first made keeps the password of the address the home holds and makes nothing again.
func TestInitDatabaseSecondRunKeepsTheInstallation(t *testing.T) {
	p := testdb.NewPG(t)
	opt := initDatabaseOptions{Role: "capsa_init_r2", Database: "capsa_init_d2"}
	var first strings.Builder
	res, err := prepareExistingDatabase(t.Context(), p.URL, "", opt, &first)
	require.NoError(t, err, "%s", first.String())

	var second strings.Builder
	res2, err := prepareExistingDatabase(t.Context(), p.URL, res.URL, opt, &second)
	require.NoError(t, err, "%s", second.String())
	require.Equal(t, initDatabaseKept, res2.View.Status)
	require.Empty(t, res2.View.Password, "the password is shown once, at its making")
	require.Equal(t, res.URL, res2.URL, "the address of the env file stands")

	for _, said := range []string{"making the role", "making the database", "creating the extension",
		"writing shared_preload_libraries", "setting the password"} {
		require.NotContains(t, second.String(), said, said)
	}
	require.Contains(t, second.String(), "its password is kept")
	require.NotContains(t, second.String(), "postgres://", "the given address is echoed nowhere")

	db, err := postgres.Open(res2.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, postgres.Require(t.Context(), db))
	held := installedExtensions(t, db)
	require.True(t, held[postgres.VectorExt])
	require.True(t, held[postgres.TextSearchExt])
}

// A role or a database of the name that capsa init did not make, and one of its own whose owner is another: the
// run stops and names it, before anything is written.
func TestInitDatabaseRefusesNamesItDidNotMake(t *testing.T) {
	p := testdb.NewPG(t)
	admin := adminOf(t, p.URL)
	otherRole, otherDB := "capsa_init_o_r", "capsa_init_o_d"
	_, err := admin.ExecContext(t.Context(), `CREATE ROLE `+otherRole+` LOGIN`)
	require.NoError(t, err)
	_, err = admin.ExecContext(t.Context(), `CREATE DATABASE `+otherDB+` OWNER `+otherRole)
	require.NoError(t, err)

	t.Run("the role is another's", func(t *testing.T) {
		opt := initDatabaseOptions{Role: otherRole, Database: "capsa_init_o_f"}
		var out strings.Builder
		_, err := prepareExistingDatabase(t.Context(), p.URL, "", opt, &out)
		require.ErrorContains(t, err, "did not make it: it is not adopted")
		require.False(t, databaseExists(t, admin, opt.Database), "nothing was written")
	})

	t.Run("the database is another's", func(t *testing.T) {
		opt := initDatabaseOptions{Role: "capsa_init_o_g", Database: otherDB}
		var out strings.Builder
		_, err := prepareExistingDatabase(t.Context(), p.URL, "", opt, &out)
		require.ErrorContains(t, err, "did not make it: it is not adopted")
		require.False(t, roleExists(t, admin, opt.Role), "nothing was written")
		foreignDSN, err := initAddressAs(p.URL, "", "", opt.Database)
		require.NoError(t, err)
		foreign, err := postgres.Open(foreignDSN)
		require.NoError(t, err)
		defer func() { _ = foreign.Close() }()
		held := installedExtensions(t, foreign)
		require.False(t, held[postgres.VectorExt], "nothing was created in it")
		require.False(t, held[postgres.TextSearchExt], "nothing was created in it")
	})

	t.Run("the database is ours and its owner is another", func(t *testing.T) {
		marked := "capsa_init_o_m"
		_, err := admin.ExecContext(t.Context(), `CREATE DATABASE `+marked)
		require.NoError(t, err)
		_, err = admin.ExecContext(t.Context(),
			`COMMENT ON DATABASE `+marked+` IS '`+initDatabaseMark+`'`)
		require.NoError(t, err)
		opt := initDatabaseOptions{Role: "capsa_init_o_h", Database: marked}
		var out strings.Builder
		_, err = prepareExistingDatabase(t.Context(), p.URL, "", opt, &out)
		require.ErrorContains(t, err, "adopts neither")
		require.False(t, roleExists(t, admin, opt.Role), "nothing was written")
	})
}

// A server that lost pg_textsearch's line, as testdb keeps one: a role that is not a superuser's gets nothing
// written and the three things named; the superuser's run writes the line, makes what it can, and ends naming the
// restart.
func TestInitDatabaseOnAServerWithoutThePreload(t *testing.T) {
	plain := testdb.PlainPG(t)
	admin := adminOf(t, serverOf(plain.URL))

	// A role that is not a superuser's, on a database without the extensions.
	reader, bare := "capsa_init_p_read", "capsa_init_p_bare"
	_, err := admin.ExecContext(t.Context(), `CREATE ROLE `+reader+` LOGIN NOSUPERUSER`)
	require.NoError(t, err)
	_, err = admin.ExecContext(t.Context(), `CREATE DATABASE `+bare)
	require.NoError(t, err)
	readerDSN, err := initAddressAs(plain.URL, reader, "", bare)
	require.NoError(t, err)
	skipped := initDatabaseOptions{Role: "capsa_init_p_r", Database: "capsa_init_p_d"}
	var out strings.Builder
	_, err = prepareExistingDatabase(t.Context(), readerDSN, "", skipped, &out)
	require.Error(t, err)
	var lost *initNotSuperuserError
	require.True(t, errors.As(err, &lost), "%v", err)
	require.Len(t, lost.Missing, 3)
	require.ErrorContains(t, err, "not a superuser's")
	require.ErrorContains(t, err, "CREATE EXTENSION "+postgres.VectorExt+";")
	require.ErrorContains(t, err, "CREATE EXTENSION "+postgres.TextSearchExt+";")
	require.ErrorContains(t, err, "shared_preload_libraries = 'pg_textsearch'")
	require.False(t, roleExists(t, admin, skipped.Role), "nothing was written")
	require.False(t, databaseExists(t, admin, skipped.Database), "nothing was written")
	require.NotContains(t, out.String(), "postgres://", "the given address is echoed nowhere")

	// The superuser's run: the line is written for the server's next start, and the run ends naming the restart.
	opt := initDatabaseOptions{Role: "capsa_init_p_s", Database: "capsa_init_p_t"}
	var first strings.Builder
	res, err := prepareExistingDatabase(t.Context(), plain.URL, "", opt, &first)
	require.ErrorIs(t, err, errInitRestart)
	require.True(t, res.Restart)
	require.Equal(t, initDatabaseRestart, res.View.Status)
	require.NotEmpty(t, res.View.Password)
	require.Contains(t, first.String(), "writing shared_preload_libraries")
	require.NotContains(t, first.String(), "postgres://", "the given address is echoed nowhere")

	// The server marks a pending restart at its next configuration reload, not at the write, so the file ALTER
	// SYSTEM wrote is the pin of the line.
	var line string
	require.NoError(t, admin.QueryRowContext(t.Context(),
		`SELECT pg_read_file('postgresql.auto.conf')`).Scan(&line))
	require.Contains(t, line, "shared_preload_libraries = 'pg_textsearch'", "the line is written for the server's next start")

	// What it can: the role, the database, the extension that needs no library. The other waits for the library,
	// and the schema is not brought.
	roleDB, err := postgres.Open(res.URL)
	require.NoError(t, err)
	defer func() { _ = roleDB.Close() }()
	held := installedExtensions(t, roleDB)
	require.True(t, held[postgres.VectorExt])
	require.False(t, held[postgres.TextSearchExt])
	var tables int
	require.NoError(t, roleDB.QueryRowContext(t.Context(),
		`SELECT count(*) FROM information_schema.tables WHERE table_name = 'schema_migrations'`).Scan(&tables))
	require.Zero(t, tables, "the ledger waits")
}

// The story of a server that was started without pg_textsearch's line, on a volume and two containers of the
// test's own, removed when the test ends: the first run writes the line and makes what it can and ends naming the
// restart; the server is started again, now loading the library; the second run finishes, and the role alone
// passes what a start asks. Without Docker there is no server that loses the line, and the test is skipped, as
// testdb skips its own.
func TestInitDatabasePreparesAcrossARestart(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("the restart story needs Docker: no docker on the PATH")
	}
	volume := fmt.Sprintf("%s-%d", initTestVolumePrefix, os.Getpid())
	firstName, secondName := volume+"-plain", volume+"-loaded"
	t.Cleanup(func() {
		_ = exec.Command("docker", "stop", secondName).Run()
		_ = exec.Command("docker", "stop", firstName).Run()
		_ = exec.Command("docker", "volume", "rm", volume).Run()
	})
	start := func(name string, preload bool) string {
		if !preload {
			return initContainer(t, name, volume)
		}
		// As the compose file starts the image: the three libraries, auto_explain loaded and off, and its
		// guard beside them.
		return initContainer(t, name, volume, "-c", "shared_preload_libraries=pg_textsearch,pg_stat_statements,auto_explain", "-c", "pg_stat_statements.track_utility=off",
			"-c", "auto_explain.log_parameter_max_length=0", "-c", "auto_explain.log_min_duration=-1")
	}
	opt := initDatabaseOptions{Role: "capsa_init_x_r", Database: "capsa_init_x_d"}

	// The first run: the line is written, the role and the database stand, and the run names the restart.
	var first strings.Builder
	res, err := prepareExistingDatabase(t.Context(), start(firstName, false), "", opt, &first)
	require.ErrorIs(t, err, errInitRestart)
	require.Equal(t, initDatabaseRestart, res.View.Status)
	require.NotContains(t, first.String(), "postgres://", "the given address is echoed nowhere")

	// The server is started again, and loads the library now.
	require.NoError(t, exec.Command("docker", "stop", firstName).Run())
	var second strings.Builder
	res2, err := prepareExistingDatabase(t.Context(), start(secondName, true), "", opt, &second)
	require.NoError(t, err, "%s", second.String())
	require.Equal(t, initDatabaseKept, res2.View.Status)
	require.Contains(t, second.String(), "creating the extension "+postgres.TextSearchExt)
	require.NotContains(t, second.String(), "postgres://", "the given address is echoed nowhere")

	// The role alone passes what a start asks, and the schema is there.
	db, err := postgres.Open(res2.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, postgres.Require(t.Context(), db))
	var rows int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM schema_migrations`).Scan(&rows))
	require.Positive(t, rows)
}

// initContainer runs one container of the image on a volume, the server's command line the caller's after the
// image's own, and waits until the server answers. A restart story starts the server again by another call.
func initContainer(t *testing.T, name, volume string, serverArgs ...string) string {
	t.Helper()
	args := append([]string{"run", "-d", "--rm", "--name", name, "-p", "127.0.0.1::5432",
		"-e", "POSTGRES_HOST_AUTH_METHOD=trust", "-v", volume + ":/var/lib/postgresql/data",
		initTestImage(), "postgres", "-c", "fsync=off"}, serverArgs...)
	dockerRun(t, args...)
	dsn := "postgres://postgres@127.0.0.1:" + containerPort(t, name) + "/postgres?sslmode=disable"
	initTestWaitReady(t, dsn)
	return dsn
}

// The story of a server that preloads another library — pg_stat_statements, the common one — and not pg_textsearch,
// from its configuration file: capsa init writes the line as a list, every library a name of its own, and the
// server starts again with the two. The line in one string literal was one name to the server, and its next start
// failed on it. On a volume and three containers of the test's own, removed when the test ends; without Docker the
// test is skipped, as the restart story is.
func TestInitDatabaseKeepsTheLibrariesOfTheLine(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("the story needs Docker: no docker on the PATH")
	}
	volume := fmt.Sprintf("%s-line-%d", initTestVolumePrefix, os.Getpid())
	firstName, secondName, thirdName := volume+"-plain", volume+"-other", volume+"-both"
	t.Cleanup(func() {
		for _, name := range []string{thirdName, secondName, firstName} {
			_ = exec.Command("docker", "stop", name).Run()
		}
		_ = exec.Command("docker", "volume", "rm", volume).Run()
	})
	stop := func(name string) { require.NoError(t, exec.Command("docker", "stop", name).Run()) }
	shown := func(dsn string) string {
		var line string
		require.NoError(t, adminOf(t, dsn).QueryRowContext(t.Context(), "SHOW "+initPreloadParameter).Scan(&line))
		return line
	}
	opt := initDatabaseOptions{Role: "capsa_init_l_r", Database: "capsa_init_l_d"}

	// Another library's line, where the server reads it at its start: its configuration file.
	_, err := adminOf(t, initContainer(t, firstName, volume)).ExecContext(t.Context(),
		"ALTER SYSTEM SET "+initPreloadParameter+" = 'pg_stat_statements'")
	require.NoError(t, err)
	stop(firstName)

	// The server preloads the other library: the run writes the line as a list, and names the restart.
	second := initContainer(t, secondName, volume)
	require.Equal(t, "pg_stat_statements", shown(second))
	var first strings.Builder
	res, err := prepareExistingDatabase(t.Context(), second, "", opt, &first)
	require.ErrorIs(t, err, errInitRestart)
	require.Equal(t, initDatabaseRestart, res.View.Status)
	require.Equal(t, "pg_stat_statements, pg_textsearch", res.View.PreloadValue)
	require.Contains(t, first.String(), "writing "+initPreloadParameter+" for the server's next start: pg_stat_statements, pg_textsearch")
	var line string
	require.NoError(t, adminOf(t, second).QueryRowContext(t.Context(),
		`SELECT pg_read_file('postgresql.auto.conf')`).Scan(&line))
	require.Contains(t, line, initPreloadParameter+" = 'pg_stat_statements, pg_textsearch'", "the line is a list: each library a name of its own")
	stop(secondName)

	// The server is started again: it comes up, and names each library as an item of its own.
	third := initContainer(t, thirdName, volume)
	require.Equal(t, []string{"pg_stat_statements", postgres.TextSearchExt}, initSplitPreload(shown(third)))

	// The second run finishes, and the role alone passes what a start asks.
	var secondRun strings.Builder
	res2, err := prepareExistingDatabase(t.Context(), third, res.URL, opt, &secondRun)
	require.NoError(t, err, "%s", secondRun.String())
	require.Equal(t, initDatabaseKept, res2.View.Status)
	db, err := postgres.Open(res2.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, postgres.Require(t.Context(), db))
}

// A server whose password_encryption is md5 keeps the SCRAM verifier as it is: the verifier is never md5, and the
// run logs in as the role it made. (A verifier already in the SCRAM form is stored as it is under either setting, and
// a role holding one authenticates by SCRAM under an md5 line of pg_hba.conf: measured on the database's image,
// 2026-12-11.)
func TestInitDatabaseOnAServerSetToMd5(t *testing.T) {
	p := testdb.NewPG(t)
	admin := adminOf(t, p.URL)
	t.Cleanup(func() {
		_, _ = admin.Exec(`ALTER SYSTEM SET password_encryption = 'scram-sha-256'`)
		_, _ = admin.Exec(`SELECT pg_reload_conf()`)
	})
	_, err := admin.ExecContext(t.Context(), `ALTER SYSTEM SET password_encryption = 'md5'`)
	require.NoError(t, err)
	_, err = admin.ExecContext(t.Context(), `SELECT pg_reload_conf()`)
	require.NoError(t, err)

	opt := initDatabaseOptions{Role: "capsa_init_md5r", Database: "capsa_init_md5d"}
	var out strings.Builder
	res, err := prepareExistingDatabase(t.Context(), p.URL, "", opt, &out)
	require.NoError(t, err, "%s", out.String())
	require.Equal(t, initDatabaseMade, res.View.Status)

	var verifier string
	require.NoError(t, admin.QueryRowContext(t.Context(),
		`SELECT rolpassword FROM pg_authid WHERE rolname = $1`, opt.Role).Scan(&verifier))
	require.True(t, strings.HasPrefix(verifier, "SCRAM-SHA-256$"), "SCRAM's verifier under md5 too (%d bytes)", len(verifier))

	// The setting stood while the role was made: a session opened now reads it.
	var setting string
	require.NoError(t, admin.QueryRowContext(t.Context(), `SHOW password_encryption`).Scan(&setting))
	require.Equal(t, "md5", setting)

	db, err := postgres.Open(res.URL)
	require.NoError(t, err)
	_ = db.Close()
}

package testdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// hasProbe: the database holds the tests' own table. Nothing of it is of any schema.
func hasProbe(ctx context.Context, tb testing.TB, db *sql.DB) bool {
	tb.Helper()
	var has bool
	require.NoError(tb, db.QueryRowContext(ctx, `SELECT to_regclass('testdb_probe') IS NOT NULL`).Scan(&has))
	return has
}

// pgDatabases is how many databases of that name the server holds: one, or none after a drop.
func pgDatabases(ctx context.Context, tb testing.TB, srv *pgServer, name string) int {
	tb.Helper()
	var n int
	require.NoError(tb, srv.admin.QueryRowContext(ctx, `SELECT count(*) FROM pg_database WHERE datname = $1`, name).Scan(&n))
	return n
}

// The database is the test's alone: what one test made, the next one does not see. Two tests in a row, each through NewPG.
func TestEachTestGetsAnEmptyDatabase(t *testing.T) {
	t.Run("the first makes a table", func(t *testing.T) {
		db := NewPG(t).DB(t)
		require.False(t, hasProbe(t.Context(), t, db), "an empty database to begin with")
		_, err := db.ExecContext(t.Context(), `CREATE TABLE testdb_probe (k text)`)
		require.NoError(t, err)
		require.True(t, hasProbe(t.Context(), t, db))
	})
	t.Run("the second sees none of it", func(t *testing.T) {
		db := NewPG(t).DB(t)
		require.False(t, hasProbe(t.Context(), t, db), "the first test's table went with its database")
	})
}

// Two handles of one test are two databases: a subtest and its parent never share one.
func TestTwoHandlesAreTwoDatabases(t *testing.T) {
	first, second := NewPG(t), NewPG(t)
	require.NotEqual(t, first.Name, second.Name)
	_, err := first.DB(t).ExecContext(t.Context(), `CREATE TABLE testdb_probe (k text)`)
	require.NoError(t, err)
	require.False(t, hasProbe(t.Context(), t, second.DB(t)))
}

// A name is the binary's, never a handle's: two handles to one server — the binary's own and one a test adopts
// beside it — do not ask for one name, as each would counting from its own first. A database of a name handed to
// the background may still stand while the second handle asks.
func TestTwoHandlesToOneServerNeverNameAlike(t *testing.T) {
	first := (&pgServer{}).name(t)
	second := (&pgServer{}).name(t)
	require.Equal(t, fmt.Sprintf("capsa_test_%d_1", os.Getpid()), first, "the binary's first database is the number one")
	require.NotEqual(t, first, second, "a second handle's first is not the first handle's first")
}

// The database is dropped with the test: nothing of it is left on the server.
func TestPGDatabaseIsDroppedWithTheTest(t *testing.T) {
	srv, err := sharedPG()
	if err != nil {
		answer(t, err)
		return
	}
	var name string
	t.Run("the test", func(t *testing.T) {
		name = NewPG(t).Name
		require.Equal(t, 1, pgDatabases(t.Context(), t, srv, name))
	})
	// The drop is the stand's, in the background: the test waits for the drops handed to it before it counts.
	dropping.Wait()
	require.Zero(t, pgDatabases(context.Background(), t, srv, name))
}

// Every test's database is a copy of one template: what the template stands, two databases carry alike — the type
// the extension made in it has one number in both — where a database made from nothing has another.
func TestPGDatabaseIsACopyOfTheTemplate(t *testing.T) {
	srv, err := sharedPG()
	if err != nil {
		answer(t, err)
		return
	}
	vectorType := func(p *PG) int64 {
		var oid int64
		require.NoError(t, p.DB(t).QueryRowContext(t.Context(), `SELECT 'vector'::regtype::oid::bigint`).Scan(&oid))
		return oid
	}
	first, second := NewPG(t), NewPG(t)
	require.Equal(t, vectorType(first), vectorType(second), "the two are copies of one database")
	bare := BarePG(t)
	_, err = bare.DB(t).ExecContext(t.Context(), `CREATE EXTENSION vector`)
	require.NoError(t, err)
	require.NotEqual(t, vectorType(first), vectorType(bare), "a database made from nothing makes its own")
	require.Equal(t, 1, pgDatabases(t.Context(), t, srv, templateDatabase), "one template stands")
}

// BarePG's database is made from nothing, as every test's was before the template: no extension of the schema's
// stands in it, and a plain CREATE EXTENSION makes one.
func TestBarePGIsMadeFromNothing(t *testing.T) {
	db := BarePG(t).DB(t)
	var installed int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM pg_extension WHERE extname IN ('vector', 'pg_textsearch')`).Scan(&installed))
	require.Zero(t, installed)
	_, err := db.ExecContext(t.Context(), `CREATE EXTENSION vector`)
	require.NoError(t, err)
}

// The image has both extensions, and the preload line is there: a test creates them in a database of its own.
func TestPGHasBothExtensions(t *testing.T) {
	db := BarePG(t).DB(t)
	_, err := db.ExecContext(t.Context(), `CREATE EXTENSION vector`)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE EXTENSION pg_textsearch`)
	require.NoError(t, err)
	var vector, textsearch, server string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT extversion FROM pg_extension WHERE extname = 'vector'`).Scan(&vector))
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT extversion FROM pg_extension WHERE extname = 'pg_textsearch'`).Scan(&textsearch))
	require.NoError(t, db.QueryRowContext(t.Context(), `SHOW server_version`).Scan(&server))
	t.Logf("vector %s, pg_textsearch %s, PostgreSQL %s", vector, textsearch, server)
	require.NotEmpty(t, vector)
	require.NotEmpty(t, textsearch)
}

// Without a server, the message names the three ways to give the tests one: no DATABASE_URL, no PG_BIN, no Docker
// on the PATH.
func TestPGNoServerNamesTheThreeWays(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("PG_BIN", "")
	t.Setenv("PG_IMAGE", "example.org/none:v99")
	t.Setenv("PATH", "")
	_, err := startPG(context.Background())
	require.ErrorIs(t, err, errNoPGServer)
	for _, way := range []string{"DATABASE_URL", "PG_BIN", "Docker"} {
		require.Contains(t, err.Error(), way)
	}
}

// PG_BIN that names no file is no server: the test skips, as without the variable.
func TestPGBinaryThatIsNoFileSkips(t *testing.T) {
	_, err := spawnPG(context.Background(), "/nonexistent/postgres")
	require.ErrorIs(t, err, errNoPGServer)
}

// A container of the image PG_IMAGE names that does not start ends the test binary, never skips it: in CI that image
// is the job's own, and a skip would leave every test of a package green on nothing. The default image is the last
// resort of a machine that named no way: there the refusal is the skip's.
func TestPGANamedImageThatDoesNotStartIsFatal(t *testing.T) {
	t.Setenv("PG_IMAGE", "example.org/none:v99")
	err := containerRefusal(errors.New("docker run: exit status 125"))
	require.NotErrorIs(t, err, errNoPGServer)
	require.ErrorContains(t, err, "exit status 125")
	t.Setenv("PG_IMAGE", "")
	err = containerRefusal(errors.New("docker run: exit status 125"))
	require.ErrorIs(t, err, errNoPGServer)
	require.ErrorContains(t, err, "exit status 125")
}

// The server of PG_BIN keeps its socket in the cluster's working directory, so that it starts as a user on a
// distribution whose own directory only root may write; the line of the three libraries (auto_explain loaded
// and off), the guard beside it and loopback alone come with it, and last what a throwaway server gives up:
// nothing synced to disk, and the log bounded where the server's default lets it grow to 1 GB.
func TestPGServerArgsKeepTheSocketInTheClusterDirectory(t *testing.T) {
	args := pgServerArgs("/cluster/data", 54329, "/cluster", true)
	require.Equal(t, []string{"-D", "/cluster/data", "-p", "54329",
		"-c", "listen_addresses=127.0.0.1", "-c", "unix_socket_directories=/cluster",
		"-c", "shared_preload_libraries=pg_textsearch,pg_stat_statements,auto_explain",
		"-c", "pg_stat_statements.track_utility=off", "-c", "auto_explain.log_parameter_max_length=0",
		"-c", "auto_explain.log_min_duration=-1", "-c", "fsync=off", "-c", "max_wal_size=32MB"}, args)
	for _, a := range args {
		require.NotContains(t, a, "/var/run")
	}
	// Without the line: the server that lost it starts on the same cluster, and the guard goes with the line.
	plain := pgServerArgs("/cluster/data", 54329, "/cluster", false)
	require.Equal(t, []string{"-D", "/cluster/data", "-p", "54329",
		"-c", "listen_addresses=127.0.0.1", "-c", "unix_socket_directories=/cluster",
		"-c", "fsync=off", "-c", "max_wal_size=32MB"}, plain)
}

// A container of the image starts with the same line and the same guard as the child and the compose file: the
// three libraries, auto_explain loaded and off, and last what the child gives up. The plain server's second
// life, on the volume the first made, starts without either line and with the same last two.
func TestPGContainerArgsCarryTheLibrariesAndTheGuard(t *testing.T) {
	t.Setenv("PG_IMAGE", "capsa-pg:test")
	args := containerArgs("capsa-pg-test-1", "", true)
	require.Equal(t, []string{"run", "-d", "--rm", "--name", "capsa-pg-test-1",
		"-p", "127.0.0.1::5432", "-e", "POSTGRES_HOST_AUTH_METHOD=trust",
		"capsa-pg:test", "postgres",
		"-c", "shared_preload_libraries=pg_textsearch,pg_stat_statements,auto_explain",
		"-c", "pg_stat_statements.track_utility=off", "-c", "auto_explain.log_parameter_max_length=0",
		"-c", "auto_explain.log_min_duration=-1", "-c", "fsync=off", "-c", "max_wal_size=32MB"}, args)
	plain := containerArgs("capsa-pg-plain-1-second", "capsa-pg-plain-1", false)
	require.Equal(t, []string{"run", "-d", "--rm", "--name", "capsa-pg-plain-1-second",
		"-p", "127.0.0.1::5432", "-e", "POSTGRES_HOST_AUTH_METHOD=trust",
		"-v", "capsa-pg-plain-1:/var/lib/postgresql/data",
		"capsa-pg:test", "postgres", "-c", "fsync=off", "-c", "max_wal_size=32MB"}, plain)
}

// A server the package started runs with what its command line gives: both of the binary's servers are asked, and
// the answer is the line's. A given server's (DATABASE_URL) setting is its administrator's: the test says nothing
// of it there.
func TestPGAServerOfThePackagesBoundsItsLog(t *testing.T) {
	own, err := sharedPG()
	if err != nil {
		answer(t, err)
		return
	}
	if own.shared {
		return
	}
	plain, err := plainServer()
	if err != nil {
		answer(t, err)
		return
	}
	for _, srv := range []*pgServer{own, plain} {
		var room, synced string
		require.NoError(t, srv.admin.QueryRowContext(t.Context(), `SHOW max_wal_size`).Scan(&room))
		require.Equal(t, "32MB", room)
		require.NoError(t, srv.admin.QueryRowContext(t.Context(), `SHOW fsync`).Scan(&synced))
		require.Equal(t, "off", synced)
	}
}

// A server given (DATABASE_URL) is asked for none of the line: a container of the image started as an administrator
// may run one, with the library the tests need and neither of the two settings, is adopted by its address alone.
// Without Docker and the image the test is skipped, as the tests' server there comes another way.
func TestPGAGivenServerIsAskedForNoneOfTheLine(t *testing.T) {
	docker := dockerPath(t)
	out := dockerOut(t, docker, "run", "-d", "--rm", "--name", fmt.Sprintf("capsa-pg-given-%d", os.Getpid()),
		"-p", "127.0.0.1::5432", "-e", "POSTGRES_HOST_AUTH_METHOD=trust", pgImage(), "postgres",
		"-c", "shared_preload_libraries=pg_textsearch")
	container := strings.TrimSpace(out)
	t.Cleanup(func() { (&pgServer{container: container}).stop(context.Background()) })
	_, port, found := strings.Cut(strings.TrimSpace(dockerOut(t, docker, "port", container, "5432/tcp")), ":")
	require.True(t, found, "the container's port is an address")
	srv, err := adoptPG(t.Context(), "postgres://postgres@127.0.0.1:"+port+"/postgres?sslmode=disable")
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.admin.Close() })
	var room, synced string
	require.NoError(t, srv.admin.QueryRowContext(t.Context(), `SHOW max_wal_size`).Scan(&room))
	require.NotEqual(t, "32MB", room, "the given server keeps the room its administrator gave its log")
	require.NoError(t, srv.admin.QueryRowContext(t.Context(), `SHOW fsync`).Scan(&synced))
	require.Equal(t, "on", synced)
}

// A handle to no server, and one to an adopted server, have no log to read: an adopted one's is its
// administrator's.
func TestPGServerLogIsReadFromAStartedServerAlone(t *testing.T) {
	log, found := (&PG{}).ServerLog(t)
	require.False(t, found)
	require.Empty(t, log)
	log, found = (&PG{server: &pgServer{shared: true}}).ServerLog(t)
	require.False(t, found, "an adopted server's log (DATABASE_URL) is not the package's to read")
	require.Empty(t, log)
}

// The log of a server the package started is the server's own: it said there that it is ready to accept
// connections, whether it runs as a container or as a child process.
func TestPGServerLogIsTheServersOwn(t *testing.T) {
	p := NewPG(t)
	log, found := p.ServerLog(t)
	if p.server.shared {
		require.False(t, found)
		return
	}
	require.True(t, found)
	require.Contains(t, log, "ready to accept connections")
}

// The plain server lost pg_textsearch's line after the installation: its databases hold both extensions, and a
// call of the extension's function is refused by the server's own code.
func TestPlainPGKeepsTheExtensionsAndLostTheLine(t *testing.T) {
	p := PlainPG(t)
	db := p.DB(t)
	var installed int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM pg_extension WHERE extname IN ('vector', 'pg_textsearch')`).Scan(&installed))
	require.Equal(t, 2, installed)
	_, err := db.ExecContext(t.Context(), `SELECT to_bm25query('hello')`)
	require.ErrorContains(t, err, "55000")
}

// A server that does not answer is a failure, not a skip: DATABASE_URL was set, and the tests that follow would
// all pass on nothing.
func TestPGAnUnansweringServerIsFatal(t *testing.T) {
	// The wait for a server is cut here: the test is about the answer, not the wait.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := adoptPG(ctx, "postgres://postgres@127.0.0.1:1/postgres?sslmode=disable")
	require.Error(t, err)
	require.NotErrorIs(t, err, errNoPGServer)
	require.ErrorContains(t, err, "does not answer")
}

// A connection string in the keyword form is refused by name, without quoting the address: it may carry a password.
func TestPGRefusesAConnectionStringNotInURLForm(t *testing.T) {
	_, err := adoptPG(context.Background(), "host=/var/run/postgresql dbname=postgres")
	require.ErrorIs(t, err, errPGNotURL)
	require.NotContains(t, err.Error(), "/var/run")
}

// The binary's own server, adopted: it answers what the tests need, and a database is made on it the same way —
// a copy of the template that stands there. Its drop is the background's: the pool of the server is open until
// the drops are over.
func TestPGAdoptsAServerThatAnswersWhatTheTestsNeed(t *testing.T) {
	own, err := sharedPG()
	if err != nil {
		answer(t, err)
		return
	}
	srv, err := adoptPG(context.Background(), own.dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.admin.Close() })
	var name string
	t.Run("a database is made on it the same way", func(t *testing.T) {
		p := srv.fresh(t)
		name = p.Name
		var installed int
		require.NoError(t, p.DB(t).QueryRowContext(t.Context(),
			`SELECT count(*) FROM pg_extension WHERE extname IN ('vector', 'pg_textsearch')`).Scan(&installed))
		require.Equal(t, 2, installed, "a copy of the template carries both extensions")
	})
	dropping.Wait()
	require.Zero(t, pgDatabases(context.Background(), t, srv, name), "dropped, in the background")
}

// A role that is not a superuser's is refused on a real server: CREATE EXTENSION would fail in every test.
func TestPGRefusesAServerWhereTheRoleIsNotASuperuser(t *testing.T) {
	own, err := sharedPG()
	if err != nil {
		answer(t, err)
		return
	}
	// The role's name carries the binary's pid: on an adopted server, another binary may make its own.
	role := fmt.Sprintf("capsatest_plain_%d", os.Getpid())
	_, err = own.admin.ExecContext(context.Background(), `CREATE ROLE `+role+` LOGIN`)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = own.admin.ExecContext(context.Background(), `DROP ROLE `+role) })
	u, err := url.Parse(own.dsn)
	require.NoError(t, err)
	u.User = url.User(role)
	_, err = adoptPG(context.Background(), u.String())
	require.ErrorIs(t, err, errPGNotSuperuser)
}

// Each refusal names what the server lacks, and a server that lacks nothing is adopted.
func TestPGRefusalNamesWhatTheServerLacks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		needs  pgNeeds
		refuse error
	}{
		{"not a superuser", pgNeeds{extensions: 2, preload: "pg_textsearch"}, errPGNotSuperuser},
		{"an extension missing", pgNeeds{superuser: true, extensions: 1, preload: "pg_textsearch"}, errPGNoExtensions},
		{"not preloaded", pgNeeds{superuser: true, extensions: 2}, errPGNotPreloaded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.ErrorIs(t, tc.needs.check(), tc.refuse)
		})
	}
	require.NoError(t, pgNeeds{superuser: true, extensions: 2, preload: "pg_textsearch"}.check())
}

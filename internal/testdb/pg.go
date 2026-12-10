package testdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/testlock"

	// The driver database/sql opens: registered by its import.
	_ "github.com/jackc/pgx/v5/stdlib"
)

// pgDriver is database/sql's name of pgx's driver.
const pgDriver = "pgx"

// defaultPGImage is the image the container runs, unless PG_IMAGE names another: the one Dockerfile.db builds.
const defaultPGImage = "ghcr.io/svetlovtech/capsa-db:17"

// pgPreload makes pg_textsearch load. It is a server-start parameter: a started server gets it on its command line.
const pgPreload = "shared_preload_libraries=pg_textsearch"

// errNoPGServer: no way to get at a PostgreSQL server was found. The test that met it is skipped; anything else is fatal.
var errNoPGServer = errors.New("no PostgreSQL server for the tests")

// What an adopted server (DATABASE_URL) lacks for the tests, one refusal each.
var (
	errPGNotSuperuser = errors.New("the role is not a superuser, and CREATE EXTENSION is a superuser's")
	errPGNoExtensions = errors.New("the extensions vector and pg_textsearch are not both installed on it")
	errPGNotPreloaded = errors.New("pg_textsearch is not in shared_preload_libraries, so it cannot be created")
	errPGNotURL       = errors.New("DATABASE_URL is not a connection string in the URL form (postgres://host:port/database)")
	errPGNoInitdb     = errors.New("PG_BIN: initdb is not beside the server binary")
)

// PG is a test's database on the test binary's PostgreSQL server: empty when the test starts, dropped when it ends.
type PG struct {
	// URL is the database's connection string, in the URL form.
	URL string
	// Name is the database's name on its server.
	Name string
}

// DB is a pool to the database, closed when the test ends.
func (p *PG) DB(tb testing.TB) *sql.DB {
	tb.Helper()
	db, err := sql.Open(pgDriver, p.URL)
	if err != nil {
		tb.Fatalf("testdb: open the database %s: %v", p.Name, err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	return db
}

// pgServer is one running PostgreSQL server of a test binary.
type pgServer struct {
	// admin connects to the server's own database: through it a test's database is made and dropped.
	admin *sql.DB
	// dsn is the server's address, as the connection string of the database admin connects to.
	dsn string
	// child is the process, nil for an adopted server or a container.
	child *child
	// container is the id of the container that runs it, "" otherwise.
	container string
	// shared: the server was adopted (DATABASE_URL), so other test binaries may be on it.
	shared bool
	// next is the number of the last database made.
	next int
	mu   sync.Mutex
}

var (
	pgOnce    sync.Once
	pgShared  *pgServer
	errPGOnce error
)

// NewPG gives the test an empty database of its own on the test binary's PostgreSQL server and returns a handle to
// it; the database is dropped when the test ends. Without a server the test is skipped.
func NewPG(tb testing.TB) *PG {
	tb.Helper()
	srv, err := sharedPG()
	if err != nil {
		answer(tb, err)
		return nil
	}
	return srv.fresh(tb)
}

// sharedPG is the binary's PostgreSQL server, started at the first call; a failure is remembered, so every test answers the same way.
func sharedPG() (*pgServer, error) {
	pgOnce.Do(func() { pgShared, errPGOnce = startPG(context.Background()) })
	return pgShared, errPGOnce
}

func stopPG() {
	if pgShared != nil {
		pgShared.stop(context.Background())
	}
}

// fresh makes a database of the test's own on the server. Its name carries the binary's pid, so a test binary
// adopting a server never meets another's database.
func (s *pgServer) fresh(tb testing.TB) *PG {
	tb.Helper()
	if s.shared {
		testlock.Hold(tb, s.dsn)
	}
	s.mu.Lock()
	s.next++
	name := fmt.Sprintf("capsa_test_%d_%d", os.Getpid(), s.next)
	s.mu.Unlock()
	if _, err := s.admin.ExecContext(tb.Context(), `CREATE DATABASE "`+name+`"`); err != nil {
		tb.Fatalf("testdb: make the database %s: %v", name, err)
	}
	// Cleanups run last registered first: the pool DB opened is closed before the database is dropped.
	tb.Cleanup(func() { s.drop(tb, name) })
	u, err := url.Parse(s.dsn)
	if err != nil {
		tb.Fatalf("testdb: the server's address: %v", err)
	}
	u.Path, u.RawPath = "/"+name, ""
	return &PG{URL: u.String(), Name: name}
}

// drop removes a test's database; the connections still open on it are ended, since the test that opened them ended.
func (s *pgServer) drop(tb testing.TB, name string) {
	tb.Helper()
	// The test's context is cancelled before its cleanups run: this one is the drop's own.
	ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
	defer cancel()
	if _, err := s.admin.ExecContext(ctx, `DROP DATABASE "`+name+`" WITH (FORCE)`); err != nil {
		tb.Errorf("testdb: drop the database %s: %v", name, err)
	}
}

// startPG finds the PostgreSQL server by the package's order of preference.
func startPG(ctx context.Context) (*pgServer, error) {
	if raw := os.Getenv("DATABASE_URL"); raw != "" {
		return adoptPG(ctx, raw)
	}
	if bin := pgBinary(); bin != "" {
		return spawnPG(ctx, bin)
	}
	return runPGContainer(ctx)
}

// pgBinary is the server binary PG_BIN names: "" when it names none.
func pgBinary() string {
	return os.Getenv("PG_BIN")
}

// adoptPG takes the server at rawURL as the binary's: it must answer with what a test's database needs, since
// every test creates both extensions in its own database. The address is never quoted back: it may carry a password.
func adoptPG(ctx context.Context, rawURL string) (*pgServer, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		return nil, errPGNotURL
	}
	admin, err := sql.Open(pgDriver, rawURL)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL: %w", err)
	}
	srv := &pgServer{admin: admin, dsn: rawURL, shared: true}
	if err := waitPGReady(ctx, srv, nil); err != nil {
		srv.stop(ctx)
		return nil, fmt.Errorf("the server at DATABASE_URL does not answer: %w", err)
	}
	need, err := srv.ask(ctx)
	if err != nil {
		srv.stop(ctx)
		return nil, fmt.Errorf("the server at DATABASE_URL: %w", err)
	}
	if err := need.check(); err != nil {
		srv.stop(ctx)
		return nil, fmt.Errorf("the server at DATABASE_URL: %w", err)
	}
	return srv, nil
}

// pgNeeds is what an adopted server answered about itself.
type pgNeeds struct {
	superuser  bool
	extensions int
	preload    string
}

// check refuses a server a test's database cannot be made on.
func (n pgNeeds) check() error {
	if !n.superuser {
		return errPGNotSuperuser
	}
	if n.extensions != 2 {
		return errPGNoExtensions
	}
	if !strings.Contains(n.preload, "pg_textsearch") {
		return errPGNotPreloaded
	}
	return nil
}

// ask reads from the server what the tests need of it: the role is a superuser's, both extensions are installed, pg_textsearch is preloaded.
func (s *pgServer) ask(ctx context.Context) (pgNeeds, error) {
	var n pgNeeds
	err := s.admin.QueryRowContext(ctx, `SELECT rolsuper FROM pg_roles WHERE rolname = current_user`).Scan(&n.superuser)
	if err != nil {
		return n, fmt.Errorf("reading what the server is: %w", err)
	}
	// Only a superuser may read the preload line: for any other role the answer ends here.
	if !n.superuser {
		return n, nil
	}
	err = s.admin.QueryRowContext(ctx, `SELECT
	(SELECT count(*) FROM pg_available_extensions WHERE name IN ('vector', 'pg_textsearch')),
	COALESCE(current_setting('shared_preload_libraries', true), '')`).Scan(&n.extensions, &n.preload)
	if err != nil {
		return n, fmt.Errorf("reading what the server is: %w", err)
	}
	return n, nil
}

// spawnPG starts the server binary PG_BIN names as a child process. A start that finds its port taken is made
// again on another, as the HelixDB server's is.
func spawnPG(ctx context.Context, bin string) (*pgServer, error) {
	if info, err := os.Stat(bin); err != nil || info.IsDir() {
		return nil, fmt.Errorf("%w (the server binary %s is not a file)", errNoPGServer, bin)
	}
	const tries = 3
	var err error
	for range tries {
		p, perr := probePorts(ctx)
		if perr != nil {
			return nil, fmt.Errorf("%w: %w", errPorts, perr)
		}
		srv, serr := spawnPGOnce(ctx, bin, p.http)
		if serr == nil {
			return srv, nil
		}
		if !portTaken(serr) {
			return nil, serr
		}
		err = serr
	}
	return nil, fmt.Errorf("%w — %d ports, each taken between the probe and the bind", err, tries)
}

// spawnPGOnce makes a cluster in a working directory of its own and starts the server on it: no password on the
// loopback, pg_textsearch preloaded, nothing synced to disk. The cluster lives as long as the test binary.
func spawnPGOnce(ctx context.Context, bin string, port int) (*pgServer, error) {
	initdb := filepath.Join(filepath.Dir(bin), "initdb")
	if _, err := os.Stat(initdb); err != nil {
		return nil, fmt.Errorf("%w (%s): %w", errPGNoInitdb, initdb, err)
	}
	dir, err := workDir()
	if err != nil {
		return nil, err
	}
	data := filepath.Join(dir, "data")
	//nolint:gosec // G204, G702: initdb stands beside PG_BIN's binary, the operator's own setting
	out, err := exec.CommandContext(ctx, initdb, "-D", data, "-A", "trust", "-U", "postgres", "-N").CombinedOutput()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("initdb %s: %w: %s", initdb, err, lastLine(out))
	}
	t := newTail(40)
	// The server lives as long as the test binary, never as a context: the context only names the moment of the start.
	args := pgServerArgs(data, port, dir)
	//nolint:gosec // G204, G702: the binary is PG_BIN's, the operator's own setting
	cmd := exec.CommandContext(context.WithoutCancel(ctx), bin, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = t, t
	killWithParent(cmd)
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	ch := &child{cmd: cmd, dir: dir, tail: t, done: make(chan struct{})}
	go func() {
		ch.err = cmd.Wait()
		close(ch.done)
	}()
	srv := &pgServer{child: ch, dsn: "postgres://postgres@127.0.0.1:" + strconv.Itoa(port) + "/postgres?sslmode=disable"}
	if err := srv.open(); err != nil {
		ch.kill()
		return nil, err
	}
	if err := waitPGReady(ctx, srv, ch); err != nil {
		ch.kill()
		return nil, fmt.Errorf("%w — the last lines of the server's output:\n%s", err, t)
	}
	return srv, nil
}

// pgServerArgs is the command line of a server of one's own after its binary: loopback alone, nothing synced to disk,
// pg_textsearch loaded, and the socket inside the cluster's working directory. A distribution's server keeps its lock
// file beside its socket, in a directory only root may write (/var/run/postgresql on Debian and Ubuntu), and ends
// there before the first connection when the directory is its own default.
func pgServerArgs(data string, port int, dir string) []string {
	return []string{"-D", data, "-p", strconv.Itoa(port),
		"-c", "listen_addresses=127.0.0.1", "-c", "unix_socket_directories=" + dir, "-c", pgPreload, "-c", "fsync=off"}
}

// open makes the pool through which a test's database is made and dropped.
func (s *pgServer) open() error {
	admin, err := sql.Open(pgDriver, s.dsn)
	if err != nil {
		return fmt.Errorf("the server's address %s: %w", s.dsn, err)
	}
	s.admin = admin
	return nil
}

// runPGContainer starts one container for the binary and reads its port back; without Docker it names the three
// ways to give the tests a server: the errNoPGServer a test reads as a skip.
func runPGContainer(ctx context.Context) (*pgServer, error) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		return nil, fmt.Errorf("%w: set DATABASE_URL to a server with pgvector and pg_textsearch, PG_BIN to a postgres binary, or install Docker to run %s",
			errNoPGServer, pgImage())
	}
	name := fmt.Sprintf("capsa-pg-test-%d", os.Getpid())
	out, err := dockerCmd(ctx, docker, "run", "-d", "--rm", "--name", name,
		"-p", "127.0.0.1::5432",
		"-e", "POSTGRES_HOST_AUTH_METHOD=trust",
		pgImage(), "postgres", "-c", pgPreload, "-c", "fsync=off")
	if err != nil {
		return nil, errors.Join(errNoPGServer, fmt.Errorf("docker run %s: %w: %s", pgImage(), err, lastLine(out)))
	}
	srv := &pgServer{container: strings.TrimSpace(string(out))}
	out, err = dockerCmd(ctx, docker, "port", srv.container, "5432/tcp")
	if err != nil {
		srv.stop(ctx)
		return nil, fmt.Errorf("the port of the server's container: %w: %s", err, lastLine(out))
	}
	// The answer is "127.0.0.1:49153".
	_, port, found := strings.Cut(strings.TrimSpace(string(out)), ":")
	if !found || port == "" {
		srv.stop(ctx)
		return nil, fmt.Errorf("the port of the server's container: %q is no address", string(out))
	}
	srv.dsn = "postgres://postgres@127.0.0.1:" + port + "/postgres?sslmode=disable"
	if err := srv.open(); err != nil {
		srv.stop(ctx)
		return nil, err
	}
	if err := waitPGReady(ctx, srv, nil); err != nil {
		srv.stop(ctx)
		return nil, err
	}
	return srv, nil
}

// pgImage is the PostgreSQL server image: PG_IMAGE, or the default.
func pgImage() string {
	if v := os.Getenv("PG_IMAGE"); v != "" {
		return v
	}
	return defaultPGImage
}

// waitPGReady polls the server with a ping until it answers, or the process ends (a container is not watched), or the deadline passes.
func waitPGReady(ctx context.Context, srv *pgServer, ch *child) error {
	deadline := time.NewTimer(readyTimeout)
	defer deadline.Stop()
	pause := time.NewTimer(0)
	defer pause.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for the server: %w", ctx.Err())
		case <-ended(ch):
			return fmt.Errorf("the server ended before it was ready: %w", ch.err)
		case <-deadline.C:
			return fmt.Errorf("the server did not answer a ping in %s", readyTimeout)
		case <-pause.C:
		}
		ping, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := srv.admin.PingContext(ping)
		cancel()
		if err == nil {
			return nil
		}
		pause.Reset(25 * time.Millisecond)
	}
}

// stop ends the server, the child or the container; an adopted server (DATABASE_URL) is left running.
func (s *pgServer) stop(ctx context.Context) {
	if s.child != nil {
		s.child.kill()
	}
	if s.container != "" {
		if docker, err := exec.LookPath("docker"); err == nil {
			_, _ = dockerCmd(ctx, docker, "stop", s.container)
		}
	}
	if s.admin != nil {
		_ = s.admin.Close()
	}
}

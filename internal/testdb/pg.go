package testdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/svetlovtech/capsa/internal/testlock"

	// The driver database/sql opens: registered by its import.
	_ "github.com/jackc/pgx/v5/stdlib"
)

// pgDriver is database/sql's name of pgx's driver.
const pgDriver = "pgx"

// defaultPGImage is the image the container runs, unless PG_IMAGE names another: the one Dockerfile.db builds.
const defaultPGImage = "ghcr.io/svetlovtech/capsa-pg:17"

// pgPreload makes three libraries load, as the compose file's server does: pg_textsearch, which the store needs,
// and pg_stat_statements and auto_explain, which show where the time goes. They are server-start parameters: a
// started server gets them on its command line. The binary reads neither of the two.
const pgPreload = "shared_preload_libraries=pg_textsearch,pg_stat_statements,auto_explain"

// pgGuard goes wherever pgPreload goes. The first line is pg_stat_statements': a utility statement's text is kept
// there as it was written, and capsa init names a role's password in one. The other two are auto_explain's, as the
// compose file has them: loaded and off (log_min_duration = -1, PostgreSQL's own default, written out so a reader
// sees it is a choice), and its guard, log_parameter_max_length = 0, which stays for the day an administrator turns
// the module on. Without the guard the module's default (-1) writes every parameter of a statement into the
// server's log, and a parameter of capsa's statements is content; with the module on, a logged plan carries the
// values of a custom plan all the same.
var pgGuard = []string{"-c", "pg_stat_statements.track_utility=off", "-c", "auto_explain.log_parameter_max_length=0", "-c", "auto_explain.log_min_duration=-1"}

// pgEphemeral closes the command line of a server the package starts, with what a server whose cluster goes with
// the test binary gives up: fsync=off, as nothing of it has to outlive the binary, and a bound on the room its
// log takes. On the server's own default (max_wal_size = 1 GB) the log grows to that size between two automatic
// checkpoints, and no checkpoint comes by time under a suite: in 215 s the root package's tests made 646 MB of
// log and had 125 checkpoints, none timed. The cluster of the root package's tests stood at 103 MB after the
// suite, the log 99 % of its growth, and the store's at 72 MB; with the bound they stand at 55 MB, the log
// 32 MB of it (2026-12-13, six runs on each side). Under a suite the cluster passes more than what stands after
// it: the root's 127–276 MB on the defaults and 90–203 MB with the bound, where 67–88 % of the peak is the
// databases the suite makes, and no line of the server bounds them. Each suite's best run with the bound stands
// within the spread of its runs on the defaults or under it. Against the defaults' one best run the cli is
// 7.8 % slower and the service 8.7 %; run back to back, twice each, the cli ran faster with the bound and the
// service ran 5.6 % slower once and even once. The bound is soft: PostgreSQL passes it under a heavy load.
// A server given (DATABASE_URL) keeps its own.
var pgEphemeral = []string{"-c", "fsync=off", "-c", "max_wal_size=32MB"}

// serverLogName is the file, beside a child's cluster, that its whole output goes to.
const serverLogName = "server.log"

// templateDatabase is the template: the database every test's database is a copy of, as a base of its own is a copy
// of the product's. Its name is the stand's own, beside the product's, so the two never meet on one server; and it
// carries the binary's pid, as every test database's does, so on a server shared by test binaries each stands its
// own and takes away its own alone — never one under another binary's test. A binary that ends before its stop
// leaves its template on an adopted server, as it leaves the databases of its tests.
var templateDatabase = fmt.Sprintf("capsa_test_template_%d", os.Getpid())

// errNoPGServer: no way to get at a PostgreSQL server was found. The test that met it is skipped; anything else is fatal.
var errNoPGServer = errors.New("no PostgreSQL server for the tests")

// errPGStopped: the binary's servers were stopped, at the tests' end or on an interrupt; none is started after.
var errPGStopped = errors.New("the tests' servers are stopped: none is started after the stop")

// What an adopted server (DATABASE_URL) lacks for the tests, one refusal each.
var (
	errPGNotSuperuser = errors.New("the role is not a superuser, and CREATE EXTENSION is a superuser's")
	errPGNoExtensions = errors.New("the extensions vector and pg_textsearch are not both installed on it")
	errPGNotPreloaded = errors.New("pg_textsearch is not in shared_preload_libraries, so it cannot be created")
	errPGNotURL       = errors.New("DATABASE_URL is not a connection string in the URL form (postgres://host:port/database)")
	errPGNoInitdb     = errors.New("PG_BIN: initdb is not beside the server binary")
)

// bringTemplate is what brings the template to the head of the migrations: the store's open, which this package
// cannot make itself — the store's own tests stand on this package, so it imports no store. OnTemplate names it,
// once, before any test runs; with none the template stands at its two extensions, and a test's own open of the
// store brings its copy to the head, as every database was before the template. Read and written under pgMu.
var bringTemplate func(ctx context.Context, dsn string) error

// OnTemplate names what brings the template to the head of the migrations: it opens the store on the template's
// connection string once, for the binary, and closes it again — for the server refuses a copy from a template
// another session holds. It is called before any test runs, and once: internal/teststore does it for the binaries
// that import it.
func OnTemplate(bring func(ctx context.Context, dsn string) error) {
	pgMu.Lock()
	defer pgMu.Unlock()
	bringTemplate = bring
}

// PG is a test's database on the test binary's PostgreSQL server: empty when the test starts, dropped in the
// background when it ends.
type PG struct {
	// URL is the database's connection string, in the URL form.
	URL string
	// Name is the database's name on its server.
	Name string
	// server is the one that holds the database: whose log ServerLog reads.
	server *pgServer
}

// ServerLog is what the server wrote to its log since it started: what a test reads to see what a library wrote
// there. A container's is read through docker logs, a child's from the file beside its cluster. An adopted server's
// (DATABASE_URL) is not read: found is false then, and the test says what it does without it.
func (p *PG) ServerLog(tb testing.TB) (log string, found bool) {
	tb.Helper()
	s := p.server
	if s == nil || s.shared {
		return "", false
	}
	if s.container == "" {
		if s.child == nil || s.child.logPath == "" {
			return "", false
		}
		out, err := os.ReadFile(s.child.logPath)
		if err != nil {
			tb.Fatalf("testdb: the server's log: %v", err)
		}
		return string(out), true
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		tb.Fatalf("testdb: the server's log is its container's, and Docker is not on the PATH: %v", err)
	}
	out, err := dockerLog(tb.Context(), docker, s.container)
	if err != nil {
		tb.Fatalf("testdb: the server's log: %v: %s", err, lastLine(out))
	}
	return string(out), true
}

// dockerLog is a container's whole output, the error output with the rest: a server's log is the former, and
// docker logs keeps the two apart.
func dockerLog(ctx context.Context, docker, container string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	//nolint:gosec // G204, G702: docker is the one on the PATH; the rest is this function's own
	out, err := exec.CommandContext(ctx, docker, "logs", container).CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("docker logs: %w", err)
	}
	return out, nil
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
	// template is the database the test's databases are made from, "" while none stands: on the main server
	// templateDatabase, brought to the head of the migrations; on the plain server the first life's, with both
	// extensions alone — its second life cannot open the store. Read and written under mu.
	template string
	// volume is the Docker volume that holds the cluster, "" when there is none.
	volume string
	mu     sync.Mutex
}

// named counts the databases the binary has named, on each of its servers alike. A name is the binary's pid and
// this number's, never a server handle's: two handles to one server — the binary's own, and one a test adopts
// beside it — do not ask for one name while the first database of it may still stand, its drop on the background's way.
var named atomic.Uint64

var (
	// pgMu guards the publication of the binary's two servers against their stop: a start holds it from its first
	// line to its publication, so a stop on an interrupt waits for a server being started and then stops it. pgStopped
	// is set by the stop under it and read by a start: no server is started after the stop took the two it found, so
	// none is left behind while they are being stopped.
	pgMu         sync.Mutex
	pgStopped    bool
	pgOnce       sync.Once
	pgShared     *pgServer
	errPGOnce    error
	plainOnce    sync.Once
	plainShared  *pgServer
	errPlainOnce error
)

// NewPG gives the test an empty database of its own on the test binary's PostgreSQL server and returns a handle to
// it: a copy of the stand's template, with both extensions in it and the ledger applied where OnTemplate named
// the store's open. The database is dropped when the test ends, in the background. Without a server the test is
// skipped.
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
	pgOnce.Do(func() {
		pgMu.Lock()
		defer pgMu.Unlock()
		if pgStopped {
			errPGOnce = errPGStopped
			return
		}
		pgShared, errPGOnce = startPG(context.Background())
	})
	pgMu.Lock()
	defer pgMu.Unlock()
	return pgShared, errPGOnce
}

// stopPG stops the binary's two servers and ends their starts. Main calls it when the tests end and on an
// interrupt, from another goroutine than the one that started a server: a start that holds the lock ends first
// and its server is stopped, and one that comes after is refused. With wait, the drops handed to the background
// are waited for first: the tests' end does, an interrupt does not.
func stopPG(wait bool) {
	pgMu.Lock()
	pgStopped = true
	srv, plain := pgShared, plainShared
	pgMu.Unlock()
	if wait {
		dropping.Wait()
	}
	if srv != nil {
		srv.stop(context.Background())
	}
	if plain != nil {
		plain.stop(context.Background())
	}
}

// PlainPG gives the test an empty database of its own on a server that lost pg_textsearch's line: one of the
// binary's own, started with the line and given both extensions, then started again without it — what a restart
// does to an installation when the configuration lost the line. PG_BIN's binary or the image stands for it, never
// the adopted server; without one the test is skipped.
func PlainPG(tb testing.TB) *PG {
	tb.Helper()
	srv, err := plainServer()
	if err != nil {
		answer(tb, err)
		return nil
	}
	return srv.fresh(tb)
}

// plainServer is the binary's plain server, started at the first call; a failure is remembered, as sharedPG's is.
func plainServer() (*pgServer, error) {
	plainOnce.Do(func() {
		pgMu.Lock()
		defer pgMu.Unlock()
		if pgStopped {
			errPlainOnce = errPGStopped
			return
		}
		plainShared, errPlainOnce = startPlainPG(context.Background())
	})
	pgMu.Lock()
	defer pgMu.Unlock()
	return plainShared, errPlainOnce
}

// startPlainPG makes the server that lost the line from PG_BIN's binary, or from the image by Docker.
func startPlainPG(ctx context.Context) (*pgServer, error) {
	if bin := pgBinary(); bin != "" {
		return spawnPlainPG(ctx, bin)
	}
	return plainPGContainer(ctx)
}

// makeTemplate makes, on a server that loads pg_textsearch, the database its test databases are made from: an
// empty one with both extensions installed, as an administrator leaves one. What was made of it is taken back
// when it fell short, since a copy of it would carry no extension.
func (s *pgServer) makeTemplate(ctx context.Context) error {
	if _, err := s.admin.ExecContext(ctx, `CREATE DATABASE "`+templateDatabase+`"`); err != nil {
		return fmt.Errorf("testdb: make the template database: %w", err)
	}
	u, err := url.Parse(s.dsn)
	if err != nil {
		return fmt.Errorf("testdb: the server's address: %w", err)
	}
	u.Path, u.RawPath = "/"+templateDatabase, ""
	db, err := sql.Open(pgDriver, u.String())
	if err != nil {
		return fmt.Errorf("testdb: open the template database: %w", err)
	}
	defer func() { _ = db.Close() }()
	for _, ext := range []string{"vector", "pg_textsearch"} {
		if _, err := db.ExecContext(ctx, `CREATE EXTENSION `+ext); err != nil {
			_ = s.dropTemplate(context.WithoutCancel(ctx))
			return fmt.Errorf("testdb: %s in the template database: %w", ext, err)
		}
	}
	s.mu.Lock()
	s.template = templateDatabase
	s.mu.Unlock()
	return nil
}

// ensureTemplate stands the template before a database is copied from it. A server of the binary's own has it
// made once, at its first database, and brought to the head of the migrations by what OnTemplate named. An
// adopted server is shared by test binaries, a test at a time under the testlock: there the template is the
// binary's own by its name, and no other binary stands it or takes it away. It is asked for at every database all
// the same, and one that stands under the name is used as it is — one left by a binary that ended before its stop.
func (s *pgServer) ensureTemplate(ctx context.Context) error {
	s.mu.Lock()
	own := s.template != "" && !s.shared
	s.mu.Unlock()
	if own {
		return nil
	}
	var stands bool
	if err := s.admin.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, templateDatabase).Scan(&stands); err != nil {
		return fmt.Errorf("testdb: the template database: %w", err)
	}
	if !stands {
		if err := s.standTemplate(ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.template = templateDatabase
	s.mu.Unlock()
	return nil
}

// standTemplate makes the template from nothing and brings it to the head of the migrations: what a base of its
// own is made from in the product, done here once for the binary.
func (s *pgServer) standTemplate(ctx context.Context) error {
	if err := s.makeTemplate(ctx); err != nil {
		return err
	}
	pgMu.Lock()
	bring := bringTemplate
	pgMu.Unlock()
	if bring == nil {
		return nil
	}
	u, err := url.Parse(s.dsn)
	if err != nil {
		return fmt.Errorf("testdb: the server's address: %w", err)
	}
	u.Path, u.RawPath = "/"+templateDatabase, ""
	if err := bring(ctx, u.String()); err != nil {
		s.mu.Lock()
		s.template = ""
		s.mu.Unlock()
		_ = s.dropTemplate(context.WithoutCancel(ctx))
		return fmt.Errorf("testdb: the template database at the head of the migrations: %w", err)
	}
	return nil
}

// dropTemplate removes the template, when it stands: nothing is said of one that does not. A server that does not
// take it has its one line — on an adopted server the database stays.
func (s *pgServer) dropTemplate(ctx context.Context) error {
	_, err := s.admin.ExecContext(ctx, `DROP DATABASE IF EXISTS "`+templateDatabase+`" WITH (FORCE)`)
	if err != nil {
		fmt.Fprintf(os.Stderr, "testdb: the template database %s stays: %s\n", templateDatabase, refusal(err))
		return fmt.Errorf("testdb: drop the template database: %w", err)
	}
	return nil
}

// refusal names why the server refused a statement: its SQLSTATE, and never a message — a driver's may quote the
// server's address, and one carries a password.
func refusal(err error) string {
	if pgErr, refused := errors.AsType[*pgconn.PgError](err); refused {
		return "SQLSTATE " + pgErr.Code
	}
	return "the server did not take it"
}

// spawnPlainPG starts PG_BIN's server twice on one cluster: with pg_textsearch's line, to make the template, and
// without it. The first life is killed rather than stopped: a stop takes its cluster away, and the second life
// starts on it.
func spawnPlainPG(ctx context.Context, bin string) (*pgServer, error) {
	p, err := probePorts(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPorts, err)
	}
	srv, err := spawnPGOnce(ctx, bin, p.http)
	if err != nil {
		return nil, err
	}
	if err := srv.makeTemplate(ctx); err != nil {
		srv.stop(ctx)
		return nil, err
	}
	first := srv.child
	if first.cmd.Process != nil {
		_ = first.cmd.Process.Kill()
	}
	<-first.done
	second, err := startPGChild(ctx, bin, pgServerArgs(filepath.Join(first.dir, "data"), p.http, first.dir, false), first.dir)
	if err != nil {
		return nil, err
	}
	srv.child = second
	_ = srv.admin.Close()
	if err := srv.open(); err != nil {
		srv.stop(ctx)
		return nil, err
	}
	if err := waitPGReady(ctx, srv, second); err != nil {
		srv.stop(ctx)
		return nil, fmt.Errorf("%w — the last lines of the server's output:\n%s", err, first.tail)
	}
	return srv, nil
}

// fresh makes a database of the test's own on the server: a copy of the template, so it stands empty with both
// extensions in it. Its name carries the binary's pid and a number of the binary's life, so a test binary
// adopting a server never meets another's database, and a name is never given to a second one.
func (s *pgServer) fresh(tb testing.TB) *PG {
	tb.Helper()
	name := s.name(tb)
	if err := s.ensureTemplate(tb.Context()); err != nil {
		tb.Fatalf("testdb: %v", err)
	}
	if err := s.copyDatabase(tb.Context(), name); err != nil {
		tb.Fatalf("testdb: make the database %s: %v", name, err)
	}
	return s.handle(tb, name)
}

// bare makes a database of the test's own from nothing, as every test's was before the template: BarePG's.
func (s *pgServer) bare(tb testing.TB) *PG {
	tb.Helper()
	name := s.name(tb)
	if _, err := s.admin.ExecContext(tb.Context(), `CREATE DATABASE "`+name+`"`); err != nil {
		tb.Fatalf("testdb: make the database %s: %v", name, err)
	}
	return s.handle(tb, name)
}

// name is the next database's, and takes the server for the test when the server is adopted.
func (s *pgServer) name(tb testing.TB) string {
	tb.Helper()
	// A server adopted is shared by test binaries: the testlock makes it this test's alone to the test's end.
	// It is taken here, and held through the template's standing, which the end of another binary undoes.
	if s.shared {
		testlock.Hold(tb, s.dsn)
	}
	return fmt.Sprintf("capsa_test_%d_%d", os.Getpid(), named.Add(1))
}

// handle is the test's database by its name: the drop is the cleanup's, and it is handed to the background.
func (s *pgServer) handle(tb testing.TB, name string) *PG {
	tb.Helper()
	// Cleanups run last registered first: the pool DB opened is closed before the database is dropped.
	tb.Cleanup(func() { s.dropInBackground(name) })
	u, err := url.Parse(s.dsn)
	if err != nil {
		tb.Fatalf("testdb: the server's address: %v", err)
	}
	u.Path, u.RawPath = "/"+name, ""
	return &PG{URL: u.String(), Name: name, server: s}
}

// copyDatabase makes the test's database a copy of the template, as a base of its own is made from the product's.
// On a server shared by test binaries a template may be gone between the ask for it and this statement — one left
// there, taken away by hand: the copy is made once more after the template stands again.
func (s *pgServer) copyDatabase(ctx context.Context, name string) error {
	err := s.createDatabase(ctx, name)
	if err == nil || !s.shared || !refusedAs(err, "3D000") {
		return err
	}
	if err := s.ensureTemplate(ctx); err != nil {
		return err
	}
	return s.createDatabase(ctx, name)
}

// createDatabase is the product's statement for a base of its own: a copy of the template's files, the schema the
// template stands at.
func (s *pgServer) createDatabase(ctx context.Context, name string) error {
	s.mu.Lock()
	from := s.template
	s.mu.Unlock()
	_, err := s.admin.ExecContext(ctx, `CREATE DATABASE "`+name+`" TEMPLATE "`+from+`"`)
	return err //nolint:wrapcheck // the caller names the database
}

// refusedAs says whether the server refused the statement with this SQLSTATE: 3D000, for one, names a database
// or a template that does not exist.
func refusedAs(err error, state string) bool {
	pgErr, refused := errors.AsType[*pgconn.PgError](err)
	return refused && pgErr.Code == state
}

// dropGate is how many drops run in the background at once: a fifth waits at its test's end for one to end, so
// few databases stand live on the server beside the tests'.
var dropGate = make(chan struct{}, 4)

// dropping counts the drops handed to the background: the binary's end waits for them.
var dropping sync.WaitGroup

// dropInBackground drops a finished test's database off the test's path: the statement is sent by a goroutine of
// the stand's, and the test's cleanups go on. Its pool is its own — a test may have closed the server's — and a
// drop the server does not take is one line, for on an adopted server the database stays.
func (s *pgServer) dropInBackground(name string) {
	dropping.Add(1)
	dropGate <- struct{}{}
	go func() {
		defer dropping.Done()
		defer func() { <-dropGate }()
		db, err := sql.Open(pgDriver, s.dsn)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
			_, err = db.ExecContext(ctx, `DROP DATABASE "`+name+`" WITH (FORCE)`)
			cancel()
			_ = db.Close()
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "testdb: the database %s stays: %s\n", name, refusal(err))
		}
	}()
}

// BarePG gives the test a database made from nothing: no extension in it and no schema, as NewPG's was before the
// template — for a test that is about what a store's open or an extension's creation leaves in one. It is dropped
// when the test ends, in the background as every test's is. Without a server the test is skipped.
func BarePG(tb testing.TB) *PG {
	tb.Helper()
	srv, err := sharedPG()
	if err != nil {
		answer(tb, err)
		return nil
	}
	return srv.bare(tb)
}

// startPG finds the PostgreSQL server by the package's order of preference.
func startPG(ctx context.Context) (*pgServer, error) {
	if raw := os.Getenv("DATABASE_URL"); raw != "" {
		return adoptPG(ctx, raw)
	}
	if bin := pgBinary(); bin != "" {
		return spawnPG(ctx, bin)
	}
	return runPGContainer(ctx, "", true)
}

// pgBinary is the server binary PG_BIN names: "" when it names none.
func pgBinary() string {
	return os.Getenv("PG_BIN")
}

// adoptPG takes the server at rawURL as the binary's: it must answer with what the template needs, since both
// extensions are created in it. The address is never quoted back: it may carry a password.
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
// again on another.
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
	args := pgServerArgs(data, port, dir, true)
	ch, err := startPGChild(ctx, bin, args, dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	srv := &pgServer{child: ch, dsn: "postgres://postgres@127.0.0.1:" + strconv.Itoa(port) + "/postgres?sslmode=disable"}
	if err := srv.open(); err != nil {
		ch.kill()
		return nil, err
	}
	if err := waitPGReady(ctx, srv, ch); err != nil {
		ch.kill()
		return nil, fmt.Errorf("%w — the last lines of the server's output:\n%s", err, ch.tail)
	}
	return srv, nil
}

// startPGChild starts the server's binary in dir with a command line of the caller's. The server lives as long as
// the test binary, never as a context: the context only names the moment of the start.
func startPGChild(ctx context.Context, bin string, args []string, dir string) (*child, error) {
	t := newTail(40)
	// The tail is for a failure's message; the whole output goes to a file beside the cluster too, which
	// PG.ServerLog reads. The two lives of one cluster (the plain server's) append to the same file.
	logPath := filepath.Join(dir, serverLogName)
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("the server's log beside the cluster: %w", err)
	}
	out := io.MultiWriter(t, logFile)
	//nolint:gosec // G204, G702: the binary is PG_BIN's, the operator's own setting
	cmd := exec.CommandContext(context.WithoutCancel(ctx), bin, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	killWithParent(cmd)
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	ch := &child{cmd: cmd, dir: dir, tail: t, logPath: logPath, done: make(chan struct{})}
	go func() {
		ch.err = cmd.Wait()
		close(ch.done)
		// The server ended and its output was copied: the file is nobody's to write any more.
		_ = logFile.Close()
	}()
	return ch, nil
}

// pgServerArgs is the command line of a server of one's own after its binary: loopback alone, the socket inside
// the cluster's working directory, the three libraries with their guard when preload says so, and last what a
// server whose cluster goes with the test binary gives up (pgEphemeral).
// A distribution's server keeps its lock file beside its socket, in a directory only root may write
// (/var/run/postgresql on Debian and Ubuntu), and ends there before the first connection when the directory is its
// own default.
func pgServerArgs(data string, port int, dir string, preload bool) []string {
	args := []string{"-D", data, "-p", strconv.Itoa(port),
		"-c", "listen_addresses=127.0.0.1", "-c", "unix_socket_directories=" + dir}
	args = append(args, preloadArgs(preload)...)
	return append(args, pgEphemeral...)
}

// preloadArgs is what a server of the package's is started with when it loads the libraries: the line and the guard
// beside it. Nothing when preload says no: the plain server lost the line.
func preloadArgs(preload bool) []string {
	if !preload {
		return nil
	}
	return append([]string{"-c", pgPreload}, pgGuard...)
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

// runPGContainer starts one container of the image for the binary and reads its port back. The cluster is the
// container's own, or the volume's when one is named; pg_textsearch is loaded when preload says so. Without Docker
// it names the three ways to give the tests a server: the errNoPGServer a test reads as a skip.
func runPGContainer(ctx context.Context, volume string, preload bool) (*pgServer, error) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		return nil, fmt.Errorf("%w: set DATABASE_URL to a server with pgvector and pg_textsearch, PG_BIN to a postgres binary, or install Docker to run %s",
			errNoPGServer, pgImage())
	}
	name := fmt.Sprintf("capsa-pg-test-%d", os.Getpid())
	if volume != "" {
		// Two lives of one volume never run at once, and each goes with a name of its own.
		if preload {
			name = volume + "-first"
		} else {
			name = volume + "-second"
		}
	}
	args := containerArgs(name, volume, preload)
	//nolint:gosec // G204, G702: docker is the one on the PATH; the rest is this function's own
	out, err := exec.CommandContext(ctx, docker, args...).CombinedOutput()
	if err != nil {
		return nil, containerRefusal(fmt.Errorf("docker run %s: %w: %s", pgImage(), err, lastLine(out)))
	}
	srv := &pgServer{container: strings.TrimSpace(string(out)), volume: volume}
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

// containerArgs is the command line of a container of the image, after docker: the server's when preload says so,
// with the three libraries and their guard; a volume's cluster where one is named; and last what a server whose
// cluster goes with the test binary gives up (pgEphemeral), the plain server's second life too.
func containerArgs(name, volume string, preload bool) []string {
	args := []string{"run", "-d", "--rm", "--name", name,
		"-p", "127.0.0.1::5432",
		"-e", "POSTGRES_HOST_AUTH_METHOD=trust"}
	if volume != "" {
		args = append(args, "-v", volume+":/var/lib/postgresql/data")
	}
	args = append(args, pgImage(), "postgres")
	args = append(args, preloadArgs(preload)...)
	return append(args, pgEphemeral...)
}

// plainPGContainer starts the image twice on one volume: with pg_textsearch's line, to make the template, and
// without it. Without Docker the test is skipped: an adopted server cannot stand for one that lost the line.
func plainPGContainer(ctx context.Context) (*pgServer, error) {
	if _, err := exec.LookPath("docker"); err != nil {
		return nil, fmt.Errorf("%w: a server that lost pg_textsearch's line comes from PG_BIN's binary or from the image %s by Docker", errNoPGServer, pgImage())
	}
	volume := fmt.Sprintf("capsa-pg-plain-%d", os.Getpid())
	first, err := runPGContainer(ctx, volume, true)
	if err != nil {
		return nil, err
	}
	if err := first.makeTemplate(ctx); err != nil {
		first.stop(ctx)
		return nil, err
	}
	// The first life ends: its container goes and its volume stands, since the second starts on it.
	first.volume = ""
	first.stop(ctx)
	plain, err := runPGContainer(ctx, volume, false)
	if err != nil {
		removePGVolume(ctx, volume)
		return nil, err
	}
	plain.template = first.template
	return plain, nil
}

// containerRefusal is the error of a container that did not start. PG_IMAGE naming an image is a way named: in CI it
// is the image the job built, and a skip there would leave every test of a package green on nothing — so the error
// stands alone and ends the binary. The default image is the last resort of a machine that named no way: there the
// refusal is errNoPGServer, and the test is skipped.
func containerRefusal(err error) error {
	if os.Getenv("PG_IMAGE") != "" {
		return err
	}
	return errors.Join(errNoPGServer, err)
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

// stop ends the server, the child or the container; an adopted server (DATABASE_URL) is left running, without the
// binary's template on it — its own by its name, so no other binary's goes, and none under another binary's test.
// A container and its anonymous volumes go in one command: nothing is left to docker run's --rm, which acts only
// when the container exits by itself.
func (s *pgServer) stop(ctx context.Context) {
	s.mu.Lock()
	adopted := s.shared
	s.mu.Unlock()
	if adopted {
		_ = s.dropTemplate(ctx)
	}
	if s.child != nil {
		s.child.kill()
	}
	if s.container != "" {
		if docker, err := exec.LookPath("docker"); err == nil {
			_, _ = dockerCmd(ctx, docker, "rm", "--force", "--volumes", s.container)
		}
	}
	if s.admin != nil {
		_ = s.admin.Close()
	}
	removePGVolume(ctx, s.volume)
}

// removePGVolume takes the volume away, "" being none: the plain server's cluster outlives its containers.
func removePGVolume(ctx context.Context, volume string) {
	if volume == "" {
		return
	}
	if docker, err := exec.LookPath("docker"); err == nil {
		_, _ = dockerCmd(ctx, docker, "volume", "rm", volume)
	}
}

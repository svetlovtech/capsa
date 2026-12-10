// Package testdb gives the tests a HelixDB: an empty graph on a server of the test's own, with every index of the
// schema built — `store.New(testdb.New(t))`.
//
// One server serves a whole test binary, started at the first New and stopped by Main; every test binary that uses
// the package has `func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }`. Before every test the graph is emptied,
// so the tests that use it run one at a time: never t.Parallel() with it.
//
// Where the server comes from, in order:
//
//   - HELIX_URL names one, adopted: nothing is started, its graph is emptied at every test under a lock
//     (internal/testlock), and it must keep its data in memory: a server on a volume is refused, not emptied.
//   - A server binary runs as a child process: HELIX_BIN names one, or it is copied out of the image once
//     (HELIX_IMAGE) into os.UserCacheDir()/capsa/. On Linux the child dies with the test binary.
//   - On a system the Linux binary cannot run on, one container per binary.
//   - None of these is possible: the test is skipped, and the message names the three ways. A skip is not a pass.
//
// A started server keeps the graph in memory, flushes its write-ahead log every millisecond and sends no telemetry.
// It takes both its ports, the HTTP one and the gRPC one, from the loopback: a pair probed and released
// before the server binds it, so a start that finds a port taken is made again on another pair. Unset,
// the gRPC one is a fixed port, and a second server on the host exits with "Address already in use".
//
// PostgreSQL is started beside it, for the store that is being moved onto it: `testdb.NewPG(tb)` gives a test an
// empty database of its own, dropped when the test ends. One server serves a whole test binary, started at the
// first NewPG and stopped by Main; never t.Parallel() with it. Where that server comes from, in order:
//
//   - DATABASE_URL names one, adopted, in the URL form (postgres://host:port/database): the role must be a
//     superuser, the server must have pgvector and pg_textsearch installed, and pg_textsearch must be preloaded
//     (shared_preload_libraries). Every test makes a database on it and drops it, under internal/testlock.
//   - A server of one's own runs as a child process: PG_BIN names its postgres binary, with initdb beside it.
//   - One container per test binary, of PG_IMAGE or the default ghcr.io/svetlovtech/capsa-db:17. It needs Docker.
//   - None of these is possible: the test is skipped, and the message names the three ways. A skip is not a pass.
//
// A started server takes its port from the loopback, asks no password and loads pg_textsearch: the tests create
// both extensions in every database.
package testdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testlock"
)

// Default image the server binary is copied out of, and the container runs.
const defaultImage = "ghcr.io/helixdb/helixdb:v0.0.21"

// DefaultDim is the width of the two vector indexes New builds: store.VectorDim, which a test in internal/store pins (this package cannot import it).
const DefaultDim = 1024

// defaultFlush is how often a started server flushes its write-ahead log: every millisecond, so an awaited write costs a couple of them.
const defaultFlush = time.Millisecond

// readyTimeout is how long a started server has to answer /readyz.
const readyTimeout = 30 * time.Second

// errNoServer: no way to get at a server was found. The test that met it is skipped; every other failure of the harness is fatal.
var errNoServer = errors.New("no HelixDB server for the tests")

// errPorts: a pair of ports could not be found on the loopback. No start of a server was tried, so it is not a failed
// one: the container way is not taken for it, and it never skips a test.
var errPorts = errors.New("the server's ports")

// server is one running server of a test binary.
type server struct {
	// url is where the server answers.
	url string
	// bin is the server binary it runs, "" for an adopted server.
	bin string
	// child is the process, nil for an adopted server or a container.
	child *child
	// container is the id of the container that runs it, "" otherwise.
	container string
	// shared: the server was adopted (HELIX_URL), so other test binaries may be on it.
	shared bool
	// dim is the width of the vector indexes as this binary left them: 0 for none, -1 before the binary touched them.
	dim int
	mu  sync.Mutex
}

// child is a server binary running as a process of the test binary.
type child struct {
	cmd  *exec.Cmd
	dir  string
	tail *tail
	// done is closed when the process ended, after err got Wait's answer.
	done chan struct{}
	err  error
}

// ports are the two a server listens on.
type ports struct{ http, grpc int }

// settings is how a started server differs from the default.
type settings struct {
	// flushEvery is the write-ahead log's flush interval: what an awaited write costs.
	flushEvery time.Duration
}

// Setting changes how Another's server is started.
type Setting func(*settings)

// FlushEvery makes Another's server flush its write-ahead log every d, so an awaited write takes about d; the binary's own server flushes every millisecond.
func FlushEvery(d time.Duration) Setting {
	return func(s *settings) { s.flushEvery = d }
}

var (
	once    sync.Once
	shared  *server
	errOnce error
	// stopOnce guards the stop: Main and an interrupt may both ask for it.
	stopOnce sync.Once
)

// New gives the test an empty graph on the test binary's HelixDB server and returns a client of it, with every index
// built (the vector ones at DefaultDim); the graph is emptied before the test starts and the client closed when it
// ends. Without a server the test is skipped.
func New(tb testing.TB) *helixdb.Client {
	tb.Helper()
	return NewDim(tb, DefaultDim)
}

// NewDim is New with the two vector indexes at another width; the width stays until the next New, which puts them back at DefaultDim.
func NewDim(tb testing.TB, dim uint) *helixdb.Client {
	tb.Helper()
	srv, err := sharedServer()
	if err != nil {
		answer(tb, err)
		return nil
	}
	return fresh(tb, srv, dim)
}

// Another gives the test a second server of the test's own, with an empty graph, every index built and the settings
// given. It needs the server binary: with HELIX_URL alone, or where only the container can run, the test is skipped.
func Another(tb testing.TB, opts ...Setting) *helixdb.Client {
	tb.Helper()
	if _, err := sharedServer(); err != nil {
		answer(tb, err)
		return nil
	}
	bin := shared.bin
	if bin == "" {
		if runtime.GOOS != "linux" {
			tb.Skip("testdb: a second server needs the server binary, which runs on Linux only; the binary's server is a container here")
			return nil
		}
		var err error
		if bin, err = cached(context.Background()); err != nil {
			tb.Skipf("testdb: a second server needs the server binary: %v", err)
			return nil
		}
	}
	cfg := settings{flushEvery: defaultFlush}
	for _, set := range opts {
		set(&cfg)
	}
	srv, err := spawnFree(context.Background(), bin, cfg)
	if err != nil {
		tb.Fatalf("testdb: a second server: %v", err)
	}
	tb.Cleanup(func() { srv.stop(context.Background()) })
	return fresh(tb, srv, DefaultDim)
}

// answer is what a test does with the harness's failure: no server skips the test with the ways to give it one; anything else is fatal.
func answer(tb testing.TB, err error) {
	tb.Helper()
	if errors.Is(err, errNoServer) || errors.Is(err, errNoPGServer) {
		tb.Skipf("testdb: %v", err)
	}
	tb.Fatalf("testdb: %v", err)
}

func fresh(tb testing.TB, srv *server, dim uint) *helixdb.Client {
	tb.Helper()
	c, err := helixdb.New(srv.url)
	if err != nil {
		tb.Fatalf("testdb: %v", err)
	}
	tb.Cleanup(func() { _ = c.Close() })
	if srv.shared {
		testlock.Hold(tb, srv.url)
	}
	ctx := tb.Context()
	empty(ctx, tb, c)
	srv.indexes(ctx, tb, c, dim)
	return c
}

// Main wraps a test binary's TestMain: the server the tests started is stopped when they end, and on an interrupt.
// It answers m.Run's code, which TestMain hands to os.Exit: vet refuses a TestMain that returns one.
//
//	func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }
func Main(m *testing.M) int {
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	go func() {
		<-interrupt
		stopShared()
		// 128 + SIGINT, what the shell reports for a ^C.
		os.Exit(130) //nolint:revive // deep-exit: an interrupt ends the test binary here, after its server was stopped
	}()
	code := m.Run()
	signal.Stop(interrupt)
	stopShared()
	return code
}

// sharedServer is the binary's server, started at the first call; a failure is remembered, so every test of the binary answers the same way.
func sharedServer() (*server, error) {
	once.Do(func() { shared, errOnce = start(context.Background()) })
	return shared, errOnce
}

func stopShared() {
	stopOnce.Do(func() {
		if shared != nil {
			shared.stop(context.Background())
		}
		stopPG()
	})
}

// start finds the server by the package's order of preference; the ports are spawn's to take, one pair per server, so a second one starts on the same host.
func start(ctx context.Context) (*server, error) {
	if raw := os.Getenv("HELIX_URL"); raw != "" {
		return adopt(ctx, raw)
	}
	if runtime.GOOS == "linux" {
		return startLinux(ctx)
	}
	return startContainer(ctx)
}

// startLinux runs the server as a child process of the test binary; where no binary can be had, or the one there is will not run, the container decides.
func startLinux(ctx context.Context) (*server, error) {
	bin, err := linuxBinary(ctx)
	if err != nil {
		return nil, err
	}
	if bin == "" {
		return startContainer(ctx)
	}
	return spawnOrContainer(ctx, bin)
}

// linuxBinary is the binary the child runs: the one HELIX_BIN names, or the one copied out of the image. "" and no error: none can be had.
func linuxBinary(ctx context.Context) (string, error) {
	if bin := os.Getenv("HELIX_BIN"); bin != "" {
		return bin, nil
	}
	bin, err := cached(ctx)
	if err != nil && !errors.Is(err, errNoServer) {
		return "", fmt.Errorf("copy the server out of the image: %w", err)
	}
	return bin, nil
}

// spawnOrContainer spawns the binary as a child process; when it will not run here, the container way is taken if it exists, and the spawn's failure is the answer when it does not.
func spawnOrContainer(ctx context.Context, bin string) (*server, error) {
	srv, err := spawnFree(ctx, bin, settings{flushEvery: defaultFlush})
	if err == nil {
		return srv, nil
	}
	if errors.Is(err, errPorts) {
		return nil, err
	}
	if _, dockerErr := exec.LookPath("docker"); dockerErr != nil {
		return nil, errors.Join(errNoServer, fmt.Errorf("the server binary %s did not start: %w", bin, err))
	}
	return runContainer(ctx)
}

// startContainer runs the server in one container of the image; without Docker it names the three ways to give a test a server: the errNoServer a test reads as a skip.
func startContainer(ctx context.Context) (*server, error) {
	if _, err := exec.LookPath("docker"); err != nil {
		return nil, fmt.Errorf("%w: set HELIX_URL to a server that keeps its data in memory, HELIX_BIN to a helix-server binary, or install Docker to copy it out of %s",
			errNoServer, image())
	}
	return runContainer(ctx)
}

// adopt takes the server at rawURL as the binary's: it must answer and keep its data in memory, since every test empties its graph.
func adopt(ctx context.Context, rawURL string) (*server, error) {
	c, err := helixdb.New(rawURL)
	if err != nil {
		return nil, fmt.Errorf("HELIX_URL: %w", err)
	}
	defer func() { _ = c.Close() }()
	h, err := c.Reach(ctx)
	if err != nil {
		return nil, fmt.Errorf("the server at HELIX_URL does not answer: %w", err)
	}
	if !h.Ready {
		return nil, fmt.Errorf("the server at HELIX_URL is not ready: %+v", h)
	}
	checks, err := c.Diagnostics(ctx)
	if err != nil {
		return nil, fmt.Errorf("the server at HELIX_URL: %w", err)
	}
	if !inMemory(checks) {
		return nil, errors.New("the server at HELIX_URL keeps its data on a volume: these tests empty its graph at every test, so it must be one that stores in memory (no HELIX_DATA_DIR)")
	}
	return &server{url: c.URL(), dim: -1, shared: true}, nil
}

// inMemory reports whether the server's diagnostics says it stores in memory; a report that does not say so does not count, since an unknown server is not emptied.
func inMemory(checks []helixdb.Check) bool {
	for _, check := range checks {
		if check.ID == "storage.durability" {
			return strings.Contains(strings.ToLower(check.Summary), "in memory")
		}
	}
	return false
}

// image is the server image: HELIX_IMAGE, or the default.
func image() string {
	if v := os.Getenv("HELIX_IMAGE"); v != "" {
		return v
	}
	return defaultImage
}

// cached is the server binary copied out of the image once: the file if it is there, else the copy. It needs Docker and answers errNoServer without it.
func cached(ctx context.Context) (string, error) {
	path := cachePath()
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return path, nil
	}
	return copyBinary(ctx, path)
}

// copyBinary copies the server binary out of the image into path through a temporary name, so two test binaries
// copying at once never read each other's half of a file. It needs Docker and answers errNoServer without it.
func copyBinary(ctx context.Context, path string) (string, error) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		return "", errNoServer
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", fmt.Errorf("the cache directory: %w", err)
	}
	tmp := path + fmt.Sprintf(".%d.tmp", os.Getpid())
	name := fmt.Sprintf("capsa-helix-extract-%d", os.Getpid())
	defer func() { _ = os.Remove(tmp) }()
	run := func(args ...string) error {
		out, err := dockerCmd(ctx, docker, args...)
		if err != nil {
			return fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, lastLine(out))
		}
		return nil
	}
	_ = run("rm", name) // a leftover of a killed run
	if err := run("create", "--name", name, image()); err != nil {
		return "", err
	}
	defer func() { _ = run("rm", name) }()
	if err := run("cp", name+":/bin/helix-server", tmp); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o755); err != nil { //nolint:gosec // G302: a binary must be executable to run, and only its owner writes it
		return "", fmt.Errorf("make the server binary executable: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", fmt.Errorf("put the server binary in the cache: %w", err)
	}
	return path, nil
}

// cachePath is where the binary of the image's tag is kept.
func cachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "capsa", "helix-server-"+imageTag(image()))
}

// imageTag is the tag of an image's name, the part after the colon of its last path segment, "latest" when there is none; a slash never enters it, since it is a file's name.
func imageTag(img string) string {
	name := img
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if _, after, found := strings.Cut(name, ":"); found {
		return after
	}
	return "latest"
}

// dockerCmd runs docker with a timeout; its output is the answer either way.
func dockerCmd(ctx context.Context, docker string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	//nolint:gosec // G204, G702: the arguments are this package's own; the image is the operator's setting, as PATH is
	out, err := exec.CommandContext(ctx, docker, args...).Output()
	if err != nil {
		return out, fmt.Errorf("docker %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// lastLine is the last line of a command's output, for a message.
func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return lines[len(lines)-1]
}

// spawn starts the server binary as a child process, in memory, on the two ports given.
func spawn(ctx context.Context, bin string, p ports, cfg settings) (*server, error) {
	// The path is HELIX_BIN's or the cache's — the operator's own setting.
	info, err := os.Stat(bin)
	if err != nil || info.IsDir() {
		return nil, fmt.Errorf("%w (the server binary %s is not a file)", errNoServer, bin)
	}
	dir, err := workDir()
	if err != nil {
		return nil, err
	}
	t := newTail(40)
	// The server lives as long as the test binary, never as a context: the context only names the moment of the start.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), bin)
	cmd.Env = cfg.environment(p)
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
	srv := &server{url: "http://127.0.0.1:" + strconv.Itoa(p.http), bin: bin, child: ch}
	if err := waitReady(ctx, srv.url, ch); err != nil {
		ch.kill()
		return nil, fmt.Errorf("%w — the last lines of the server's output:\n%s", err, t)
	}
	return srv, nil
}

// probePorts gives a start its pair; a test replaces it to hand the first pair taken.
var probePorts = freePorts

// spawnFree starts the server on a pair of free ports. The pair is probed and released before the
// server binds it: under `go test ./...` the packages' binaries start their servers side by side, and
// one can be handed a port another took in that moment. Such a start is made again on another pair,
// three pairs at most; a server that fails for any other reason fails at once, and a pair that cannot
// be found is not a start at all: it comes back as errPorts.
func spawnFree(ctx context.Context, bin string, cfg settings) (*server, error) {
	const tries = 3
	var err error
	for range tries {
		p, perr := probePorts(ctx)
		if perr != nil {
			return nil, fmt.Errorf("%w: %w", errPorts, perr)
		}
		srv, serr := spawn(ctx, bin, p, cfg)
		if serr == nil {
			return srv, nil
		}
		if !portTaken(serr) {
			return nil, serr
		}
		err = serr
	}
	return nil, fmt.Errorf("%w — %d pairs of ports, each taken between the probe and the bind", err, tries)
}

// portTaken says whether a server ended at its start because one of its ports was another's.
func portTaken(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Address already in use")
}

// workDir is a fresh working directory for a child, under TMPDIR and named after the test binary, so that a binary
// that died without stopping its servers leaves directories the next start sweeps away.
func workDir() (string, error) {
	sweepWorkDirs()
	dir, err := os.MkdirTemp("", fmt.Sprintf(workDirPrefix+"%d-*", os.Getpid()))
	if err != nil {
		return "", fmt.Errorf("a working directory for the server: %w", err)
	}
	return dir, nil
}

const workDirPrefix = "capsa-helix-"

// sweepWorkDirs removes the working directories of test binaries that are gone: one that ends normally removes its own (Main), one that is killed leaves them.
func sweepWorkDirs() {
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, workDirPrefix) {
			continue
		}
		rest := strings.TrimPrefix(name, workDirPrefix)
		pidText, _, found := strings.Cut(rest, "-")
		if !found {
			continue // an older harness's random name: nobody's to judge
		}
		pid, err := strconv.Atoi(pidText)
		if err != nil || processAlive(pid) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(os.TempDir(), name))
	}
}

// runContainer starts one container for the binary and reads its port back.
func runContainer(ctx context.Context) (*server, error) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		return nil, fmt.Errorf("%w: Docker is not installed", errNoServer)
	}
	name := fmt.Sprintf("capsa-helix-test-%d", os.Getpid())
	out, err := dockerCmd(ctx, docker, "run", "-d", "--rm", "--name", name,
		"-p", "127.0.0.1::8080",
		"-e", "HELIX_WAL_FLUSH_INTERVAL_MS=1", "-e", "HELIX_TELEMETRY_LEVEL=off", "-e", "DO_NOT_TRACK=1",
		image())
	if err != nil {
		return nil, errors.Join(errNoServer, fmt.Errorf("docker run %s: %w: %s", image(), err, lastLine(out)))
	}
	srv := &server{container: strings.TrimSpace(string(out))}
	out, err = dockerCmd(ctx, docker, "port", srv.container, "8080/tcp")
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
	srv.url = "http://127.0.0.1:" + port
	if err := waitReady(ctx, srv.url, nil); err != nil {
		srv.stop(ctx)
		return nil, err
	}
	return srv, nil
}

// environment is the child's: the test binary's own without any HELIX_ setting, then the server's, with two loopback addresses and no data directory (the graph is kept in memory).
func (s settings) environment(p ports) []string {
	out := make([]string, 0, len(os.Environ())+5)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "HELIX_") || strings.HasPrefix(kv, "DO_NOT_TRACK=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out,
		"HELIX_HTTP_ADDR=127.0.0.1:"+strconv.Itoa(p.http),
		"HELIX_GRPC_ADDR=127.0.0.1:"+strconv.Itoa(p.grpc),
		"HELIX_WAL_FLUSH_INTERVAL_MS="+strconv.FormatInt(max(s.flushEvery, time.Millisecond).Milliseconds(), 10),
		"HELIX_TELEMETRY_LEVEL=off",
		"DO_NOT_TRACK=1",
	)
}

// freePorts is a pair of ports nobody listens on: bound to be found, then released. Both are held until
// the pair is found, so the two are never one port.
func freePorts(ctx context.Context) (ports, error) {
	var p ports
	var listen net.ListenConfig
	var held []net.Listener
	defer func() {
		for _, l := range held {
			_ = l.Close()
		}
	}()
	for _, slot := range []*int{&p.http, &p.grpc} {
		l, err := listen.Listen(ctx, "tcp", "127.0.0.1:0")
		if err != nil {
			return p, fmt.Errorf("a port on the loopback: %w", err)
		}
		held = append(held, l)
		*slot = l.Addr().(*net.TCPAddr).Port
	}
	return p, nil
}

// waitReady polls /readyz until the server answers 200, or the process ends (a container is not watched), or the deadline passes.
func waitReady(ctx context.Context, url string, ch *child) error {
	deadline := time.NewTimer(readyTimeout)
	defer deadline.Stop()
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	pause := time.NewTimer(0)
	defer pause.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for the server: %w", ctx.Err())
		case <-ended(ch):
			return fmt.Errorf("the server ended before it was ready: %w", ch.err)
		case <-deadline.C:
			return fmt.Errorf("the server did not answer /readyz in %s", readyTimeout)
		case <-pause.C:
		}
		res, err := get(ctx, client, url+"/readyz")
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		pause.Reset(25 * time.Millisecond)
	}
}

// ended is the channel that closes when the child ended; one that never does when there is no child to watch.
func ended(ch *child) <-chan struct{} {
	if ch == nil {
		return nil
	}
	return ch.done
}

// get is one GET with the request's context.
func get(ctx context.Context, client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("the readiness request: %w", err)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the server is not answering yet: %w", err)
	}
	return res, nil
}

// empty removes every node of the graph and counts what is left: zero, or the test does not start on it.
func empty(ctx context.Context, tb testing.TB, c *helixdb.Client) {
	tb.Helper()
	if _, err := c.Cypher(ctx, "testdb_empty", "MATCH (n) DETACH DELETE n", nil); err != nil {
		tb.Fatalf("testdb: empty the graph: %v", err)
	}
	res, err := c.Cypher(ctx, "testdb_count", "MATCH (n) RETURN count(n) AS n", nil)
	if err != nil {
		tb.Fatalf("testdb: count the graph: %v", err)
	}
	if len(res.Rows) != 1 || len(res.Rows[0]) != 1 {
		tb.Fatalf("testdb: count the graph: an answer of %d rows", len(res.Rows))
	}
	n, ok := res.Rows[0][0].(json.Number)
	if !ok {
		tb.Fatalf("testdb: count the graph: %T came back, not a number", res.Rows[0][0])
	}
	if left, err := n.Int64(); err != nil || left != 0 {
		tb.Fatalf("testdb: the graph holds %s nodes after it was emptied", n.String())
	}
}

// indexes brings the server's indexes to dim: the vector ones of another width are dropped first; what is left is remembered for the next test.
func (s *server) indexes(ctx context.Context, tb testing.TB, c *helixdb.Client, dim uint) {
	tb.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropWidth(ctx, tb, c, dim)
	_, err := c.Ensure(ctx, dim)
	var conflict *helixdb.DefinitionConflictError
	if errors.As(err, &conflict) && s.dim < 0 {
		// An adopted server may carry vector indexes of another width, another test binary's: dropped, and built at dim's.
		s.dropDefault(ctx, tb, c)
		_, err = c.Ensure(ctx, dim)
	}
	if err != nil {
		s.ensureFailed(tb, conflict, err)
	}
	s.dim = int(dim)
}

// dropWidth removes the vector indexes of the width the binary last left them at, when the test asks for another.
func (s *server) dropWidth(ctx context.Context, tb testing.TB, c *helixdb.Client, dim uint) {
	tb.Helper()
	if s.dim <= 0 || s.dim == int(dim) {
		return
	}
	for _, ix := range helixdb.VectorIndexes(uint(s.dim)) {
		if err := c.Drop(ctx, ix); err != nil {
			tb.Fatalf("testdb: drop the index %s of width %d: %v", ix.Name, s.dim, err)
		}
	}
}

// dropDefault removes the vector indexes of the default width, the only width any harness leaves behind.
func (s *server) dropDefault(ctx context.Context, tb testing.TB, c *helixdb.Client) {
	tb.Helper()
	for _, ix := range helixdb.VectorIndexes(DefaultDim) {
		if err := c.Drop(ctx, ix); err != nil {
			tb.Fatalf("testdb: drop the index %s of the default width: %v", ix.Name, err)
		}
	}
}

// ensureFailed is how a failed Ensure ends the test: a conflict names the index at a width nobody set here and the way out; anything else is reported as it is.
func (s *server) ensureFailed(tb testing.TB, conflict *helixdb.DefinitionConflictError, err error) {
	tb.Helper()
	if errors.As(err, &conflict) {
		tb.Fatalf("testdb: the server at HELIX_URL holds the index %s at a width nobody set here: %v — point HELIX_URL at a server with no vector index, or drop it",
			conflict.Index, err)
	}
	tb.Fatalf("testdb: the indexes: %v", err)
}

// stop ends the server, the child or the container; an adopted server (HELIX_URL) is left running, its graph as the last test left it.
func (s *server) stop(ctx context.Context) {
	if s.child != nil {
		s.child.kill()
	}
	if s.container != "" {
		if docker, err := exec.LookPath("docker"); err == nil {
			_, _ = dockerCmd(ctx, docker, "stop", s.container)
		}
	}
}

// kill ends the child and removes its working directory.
func (ch *child) kill() {
	if ch.cmd.Process != nil {
		_ = ch.cmd.Process.Kill()
	}
	select {
	case <-ch.done: // the Wait answered: no zombie is left behind
	case <-time.After(5 * time.Second):
	}
	_ = os.RemoveAll(ch.dir)
}

// tail keeps the last lines a process wrote, for a failure's message: a server that does not become ready says why in its output.
type tail struct {
	mu      sync.Mutex
	lines   []string
	partial []byte
	max     int
}

func newTail(keep int) *tail {
	return &tail{max: keep}
}

// Write keeps every whole line, at most max of them, and the start of a line that has not ended.
func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.partial = append(t.partial, p...)
	for {
		i := bytes.IndexByte(t.partial, '\n')
		if i < 0 {
			break
		}
		t.add(string(t.partial[:i]))
		t.partial = t.partial[i+1:]
	}
	// A line that never ends (a progress meter) is not worth memory.
	if len(t.partial) > 4096 {
		t.partial = append(t.partial[:0], t.partial[:4096]...)
	}
	return len(p), nil
}

func (t *tail) add(line string) {
	t.lines = append(t.lines, line)
	if len(t.lines) > t.max {
		t.lines = t.lines[len(t.lines)-t.max:]
	}
}

// String is the last lines, a line without its end last.
func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := strings.Join(t.lines, "\n")
	if len(t.partial) > 0 {
		if out != "" {
			out += "\n"
		}
		out += string(t.partial)
	}
	return out
}

package testdb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// readyTimeout is how long a started server has to answer its readiness route.
const readyTimeout = 30 * time.Second

// errPorts: a pair of ports could not be found on the loopback. No start was tried, so it is not a failed one,
// and it never skips a test.
var errPorts = errors.New("the server's ports")

// errNoServer: no way to get at a server was found. The test that met it is skipped; every other failure of the
// harness is fatal.
var errNoServer = errors.New("no server for the tests")

// child is a server binary running as a process of the test binary.
type child struct {
	cmd  *exec.Cmd
	dir  string
	tail *tail
	// done is closed when the process ended, after err got Wait's answer.
	done chan struct{}
	err  error
}

// answer is what a test does with the harness's failure: no server skips the test with the ways to give it one; anything else is fatal.
func answer(tb testing.TB, err error) {
	tb.Helper()
	if errors.Is(err, errNoServer) || errors.Is(err, errNoPGServer) {
		tb.Skipf("testdb: %v", err)
	}
	tb.Fatalf("testdb: %v", err)
}

// ports are the two a server may listen on; a PostgreSQL start takes the first.
type ports struct{ http, grpc int }

// probePorts gives a start its pair; a test replaces it to hand the first pair taken.
var probePorts = freePorts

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

const workDirPrefix = "capsa-testdb-"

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

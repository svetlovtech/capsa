//go:build linux || darwin

package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Two names ask the test binary to stand for a command of `capsa serve`. A starter is asked by the test
// that runs it; it asks the server it starts — the child inherits the starter's environment. Nothing
// else carries either.
const (
	serveStarterEnv = "CAPSA_TEST_SERVE_STARTER"
	serveServerEnv  = "CAPSA_TEST_SERVE_SERVER"
)

// testBinary is this test binary's path, read before a test names `capsa` first among the arguments.
var testBinary = os.Args[0]

// standInArgs is the test binary asked to run one test alone.
func standInArgs(test string) []string {
	return []string{"-test.run=^" + test + "$"}
}

// serveStandIn is the server's command line in a test of the start: the test binary, asked to serve.
func serveStandIn() (string, []string) {
	return testBinary, standInArgs("TestServeStandIn")
}

// TestServeStandIn is `capsa serve` in a test of `capsa serve start`: the test binary itself, which —
// asked by its environment — serves until it is ended, as the command does. Unasked, it is nothing.
func TestServeStandIn(t *testing.T) {
	if os.Getenv(serveServerEnv) == "" {
		return
	}
	os.Args = []string{"capsa", "serve"}
	if code := run(); code != exitOK {
		t.Errorf("serve ended with exit code %d", code)
	}
}

// TestServeStarter is `capsa serve start` in a test of the start: the test binary itself, asked by its
// environment, which starts the server's stand-in and prints the command's line. Unasked, it is nothing.
func TestServeStarter(t *testing.T) {
	if os.Getenv(serveStarterEnv) == "" {
		return
	}
	serveSpawn = serveStandIn
	if err := os.Setenv(serveServerEnv, "1"); err != nil {
		t.Fatal(err)
	}
	os.Args = []string{"capsa", "serve", "start"}
	if code := run(); code != exitOK {
		t.Errorf("serve start ended with exit code %d", code)
	}
}

// startThroughAStarter runs `capsa serve start` in a process of the test's that ends with it: the
// command's exit code and output are the starter's own.
func startThroughAStarter(t *testing.T, envFile string) (int, string) {
	t.Helper()
	exe, args := testBinary, standInArgs("TestServeStarter")
	child := exec.Command(exe, args...) // #nosec G204 -- the test binary, asked to run one test
	child.Env = append(os.Environ(), serveStarterEnv+"=1", "ENV_FILE="+envFile)
	child.Dir = t.TempDir()
	out, err := child.CombinedOutput()
	if err == nil {
		return exitOK, string(out)
	}
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, "the starter: %v\n%s", err, out)
	return exit.ExitCode(), string(out)
}

// A server `capsa serve start` starts is out of its starter's session: the starter ends and the server
// answers on, and writes to the home's log; a second start says it runs and starts nothing; `stop` ends
// it in order and takes the pid file away; a stale file is taken away and the process it names is
// signalled never; a port another process holds is named, and no pid file stays. Only a pid the test
// wrote down is ever signalled.
func TestServeStartIsOutOfItsStarterAndStopEndsIt(t *testing.T) {
	clearSettings(t)
	dsn := scratch(t)
	home := t.TempDir()
	envFile := filepath.Join(home, initEnvName)
	addr := net.JoinHostPort(loopbackHost, freePort(t))
	require.NoError(t, os.WriteFile(envFile, []byte(
		envDatabaseURL+"="+dsn+"\n"+envHTTPAddr+"="+addr+"\nCAPSA_UPDATE_CHECK=off\n"), 0o600))
	t.Setenv("ENV_FILE", envFile)
	pidPath, logPath := filepath.Join(home, servePIDName), filepath.Join(home, serveLogName)
	// A failed assertion must not leave a server of the test's behind.
	t.Cleanup(func() {
		c := &cli{}
		if c.load("stop") == nil {
			_ = stopServer(c)
		}
	})

	// From a process that ends: the server answers, in a session of its own.
	code, out := startThroughAStarter(t, envFile)
	require.Equal(t, exitOK, code, out)
	lines := serveLines(out)
	require.Len(t, lines, 1, out)
	pid := servedPID(t, lines[0])
	assert.Equal(t, "server: started — pid "+strconv.Itoa(pid)+" on "+addr+" (log: "+logPath+")", lines[0])
	require.NoError(t, readinessCheck(addr), "the server answers after its starter ended")
	sid, err := sessionOf(pid)
	require.NoError(t, err)
	own, err := sessionOf(0)
	require.NoError(t, err)
	assert.NotEqual(t, own, sid, "a session of its own")
	start, err := procStart(pid)
	require.NoError(t, err)
	rec := serveRecord{pid: pid, start: start}
	assert.Equal(t, rec, pidRecord(t, pidPath))
	log, err := os.ReadFile(logPath)
	require.NoError(t, err)
	assert.Contains(t, string(log), "capsa: listening", "the server writes to the home's log")

	// Already running: the same line by another word, and nothing is started twice.
	code, out2 := runArgs(t, "serve", "start")
	require.Equal(t, exitOK, code, out2.stderr)
	assert.Equal(t, "server: already running — pid "+strconv.Itoa(pid)+" on "+addr+" (log: "+logPath+")",
		strings.TrimSpace(out2.stdout), out2.stderr)
	assert.Equal(t, rec, pidRecord(t, pidPath))

	// Stop: the server ends in order, and the pid file goes.
	code, out2 = runArgs(t, "serve", "stop")
	require.Equal(t, exitOK, code, out2.stderr)
	assert.Equal(t, "server: stopped — pid "+strconv.Itoa(pid), strings.TrimSpace(out2.stdout))
	assert.NoFileExists(t, pidPath)
	require.Eventually(t, func() bool { return processEnded(pid) }, 10*time.Second, 50*time.Millisecond,
		"no process of the test's is left")
	assert.Error(t, readinessCheck(addr), "the server answers no more")

	// Not running: said so, and a stale file is taken away — one that names a live process, this one by
	// its pid and a start that is not its own, though it is held as a server holds it. It is signalled never.
	start, err = procStart(os.Getpid())
	require.NoError(t, err)
	held, err := os.OpenFile(pidPath, os.O_RDWR|os.O_CREATE, 0o600)
	require.NoError(t, err)
	_, err = fmt.Fprintf(held, "pid=%d\nstart=%d\n", os.Getpid(), start+1)
	require.NoError(t, err)
	require.NoError(t, syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	signalled := make(chan os.Signal, 1)
	signal.Notify(signalled, syscall.SIGTERM)
	code, out2 = runArgs(t, "serve", "stop")
	require.Equal(t, exitOK, code, out2.stderr)
	assert.Equal(t, "server: not running", strings.TrimSpace(out2.stdout))
	assert.NoFileExists(t, pidPath)
	select {
	case s := <-signalled:
		t.Fatalf("a process that is not the home's server was signalled: %v", s)
	case <-time.After(200 * time.Millisecond):
	}
	signal.Stop(signalled)
	require.NoError(t, held.Close())
	code, out2 = runArgs(t, "serve", "stop")
	require.Equal(t, exitOK, code, out2.stderr)
	assert.Equal(t, "server: not running", strings.TrimSpace(out2.stdout), "and once more, with no file")

	// A port another process holds: named with the key that names another, exit 1, no pid file.
	other, err := net.Listen("tcp", addr)
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })
	code, out = startThroughAStarter(t, envFile)
	assert.Equal(t, exitFail, code, out)
	_, port, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	assert.Contains(t, out, "serve start: port "+port+" is taken on "+loopbackHost+" by another process — name a free one with "+
		initKeyHTTPPort+" in the env file "+envFile)
	assert.NoFileExists(t, pidPath)
}

// sessionOf is the session a process is in; 0 is this one's.
func sessionOf(pid int) (int, error) {
	sid, _, errno := syscall.Syscall(syscall.SYS_GETSID, uintptr(pid), 0, 0)
	if errno != 0 {
		return 0, errno //nolint:wrapcheck // the system's own answer
	}
	return int(sid), nil
}

// serveLines gives the starter's lines that are a command's answer.
func serveLines(out string) []string {
	var lines []string
	for l := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(l, "server: ") {
			lines = append(lines, l)
		}
	}
	return lines
}

// servedPID reads the pid of the start's line.
func servedPID(t *testing.T, line string) int {
	t.Helper()
	_, rest, found := strings.Cut(line, " — pid ")
	require.True(t, found, line)
	digits, _, found := strings.Cut(rest, " on ")
	require.True(t, found, line)
	pid, err := strconv.Atoi(digits)
	require.NoError(t, err, line)
	require.NotZero(t, pid, line)
	return pid
}

// pidRecord is what the pid file names.
func pidRecord(t *testing.T, path string) serveRecord {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	rec, err := parseServeRecord(raw)
	require.NoError(t, err)
	return rec
}

//go:build unix

package testlock

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The lock of a server is held across processes: a helper process takes it and holds it until told, and the test's
// own lock waits for exactly that. It is what keeps the test binaries of a `go test ./...` run from emptying one
// database under each other. No server is needed: the lock stands on the server's name.
func TestTheLockOfAServerIsHeldAcrossProcesses(t *testing.T) {
	const url = "http://lock-test.invalid:1"
	if os.Getenv("CAPSA_TESTLOCK_HELPER") == "1" {
		os.Exit(helper(os.Getenv("CAPSA_TESTLOCK_URL"))) //nolint:revive // deep-exit: the helper process ends here, as a main does
		return
	}
	path, err := path(url)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(path) }) // a lock file is never removed while another may wait on it: here nobody does

	// The helper takes the lock and says so; it lets go when told.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTheLockOfAServerIsHeldAcrossProcesses$")
	cmd.Env = append(os.Environ(), "CAPSA_TESTLOCK_HELPER=1", "CAPSA_TESTLOCK_URL="+url)
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	// The testing framework writes its own lines first; LOCKED is the helper's.
	out := bufio.NewReader(stdout)
	for {
		line, err := out.ReadString('\n')
		require.NoError(t, err, "the helper ended before it said LOCKED: %q", line)
		if strings.HasSuffix(line, "LOCKED\n") {
			break
		}
	}

	// Not to be had without waiting while the helper holds it.
	probe, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = probe.Close() })
	err = syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	require.ErrorIs(t, err, syscall.EWOULDBLOCK, "the lock is the helper's: %v", err)

	// The test's lock waits, in its own goroutine since it blocks, and takes the lock once the helper lets go.
	locked := make(chan struct{})
	go func() {
		defer close(locked)
		Hold(t, url)
	}()
	select {
	case <-locked:
		t.Fatal("the lock was taken while the helper held it")
	case <-time.After(200 * time.Millisecond):
	}
	_, err = io.WriteString(stdin, "let go\n")
	require.NoError(t, err)
	require.NoError(t, cmd.Wait())
	select {
	case <-locked:
	case <-time.After(30 * time.Second):
		t.Fatal("the lock was never released to the waiter")
	}

	// Within one test binary the lock is the test's once: asked for again while the test holds it, it is the same lock,
	// never a second wait, which would be a wait on itself.
	Hold(t, url)
}

// A subtest of the test that holds the lock shares it: its New empties the same database under the same lock.
func TestASubtestSharesTheLock(t *testing.T) {
	const url = "http://subtest.invalid:1"
	Hold(t, url)
	t.Run("child", func(t *testing.T) { Hold(t, url) })
	path := lockFileOf(t, url)
	require.FileExists(t, path)
	t.Cleanup(func() { _ = os.Remove(path) })
}

// The lock file is named after the server — by the digest of its address, never the address itself — in the
// cache directory.
func TestPath(t *testing.T) {
	for url, name := range map[string]string{
		"http://127.0.0.1:6975":     "server-e702c29fafa931779a0c76c018d4a12f.lock",
		"https://db.example:443/x?": "server-377834f4990cc488c6e781230a85c24b.lock",
	} {
		path, err := path(url)
		require.NoError(t, err)
		require.Equal(t, name, filepath.Base(path))
		require.Equal(t, "capsa", filepath.Base(filepath.Dir(path)))
	}
}

// The adopted server's address may carry a password, and a file's name is read by a listing: the lock file's
// name is the address's digest and carries no part of it. The lock needs only a stable, distinct name for one
// server — one address, one name; two addresses, two names.
func TestTheLockFilesNameCarriesNoAddress(t *testing.T) {
	const adopted = "postgres://role:secret@db.example:5432/postgres"
	lock, err := path(adopted)
	require.NoError(t, err)
	require.NotContains(t, lock, "secret")
	require.NotContains(t, lock, "db.example")

	again, err := path(adopted)
	require.NoError(t, err)
	require.Equal(t, lock, again, "one address, one name")

	other, err := path("postgres://role:secret@db.example:5434/postgres")
	require.NoError(t, err)
	require.NotEqual(t, lock, other, "two addresses, two names")
}

func lockFileOf(t *testing.T, url string) string {
	t.Helper()
	path, err := path(url)
	require.NoError(t, err)
	return path
}

// helper is the helper process, a main in all but name: it takes the lock on the server's file, says LOCKED, and
// holds it until a line comes on its standard input. The answer is its exit code.
func helper(url string) int {
	path, err := path(url)
	if err != nil {
		return 2
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return 2
	}
	if err := lockFile(f); err != nil {
		return 2
	}
	_, _ = os.Stdout.WriteString("LOCKED\n")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	_ = unlockFile(f)
	return 0
}

package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// runArgsStdin is runArgs with the standard input replaced by in.
func runArgsStdin(t *testing.T, in string, args ...string) (int, captured) {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	prev := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { _ = r.Close() })
	_, err = w.WriteString(in)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	code, out := runArgs(t, args...)
	os.Stdin = prev
	return code, out
}

// serviceOn is the service on the harness's server, for what the CLI has no
// command for: signing in.
func serviceOn(t *testing.T, url string) *service.Service {
	t.Helper()
	client, err := helixdb.New(url)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return service.New(store.New(client), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
}

// TestUserCommands is the console's logins from the command line (P3e): the
// first user and its one line on how to sign in, a password on no flag and
// in no output, the login in lowercase, a name taken however it is typed,
// passwd, disable with its sessions gone, and enable.
func TestUserCommands(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	t.Setenv("CAPSA_HELIX_URL", url)
	t.Setenv("CAPSA_HTTP_ADDR", "127.0.0.1:8116")
	const password = "correct horse battery"
	const other = "a second password"

	// A wrong invocation is a usage error, before any password is asked.
	code, out := runArgs(t, "user", "add")
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "user add needs --login")
	for _, args := range [][]string{{"user", "passwd"}, {"user", "disable", "a", "b"}, {"user", "enable"}, {"user", "list", "extra"}} {
		code, _ = runArgs(t, args...)
		assert.Equal(t, exitUsage, code, "%v", args)
	}

	// No user: the list is empty and one line says how the first is made.
	code, out = runArgsStdin(t, "", "user", "list")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, "[]", strings.TrimSpace(out.stdout))
	assert.Contains(t, out.stderr, "`capsa user add --login NAME`")
	assert.Contains(t, out.stderr, "http://127.0.0.1:8116/admin/")

	// A standard input that is not a terminal: the password is refused with
	// the way out, and nothing is written.
	code, out = runArgs(t, "user", "add", "--login", "alice")
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "--password-stdin")

	// The first user: read from the standard input with --password-stdin,
	// stored in lowercase,
	// with one line on how to sign in — and the password in no output.
	code, out = runArgsStdin(t, password+"\n", "user", "add", "--login", "Alice", "--password-stdin")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.Contains(t, got["note"], "the first user")
	assert.Contains(t, got["note"], "http://127.0.0.1:8116/admin/")
	assert.NotContains(t, out.stdout+out.stderr, password, "a password reaches no output")

	// The bounds are the service's, and a name is taken however it is typed.
	for _, c := range []struct {
		args []string
		in   string
		want string
	}{
		{[]string{"user", "add", "--login", "bob", "--password-stdin"}, "short\n", "8 to 1024 bytes"},
		{[]string{"user", "add", "--login", "bad login!", "--password-stdin"}, password + "\n", "a login is 1 to 64 bytes"},
		{[]string{"user", "add", "--login", "ALICE", "--password-stdin"}, password + "\r\n", "taken"},
	} {
		code, out = runArgsStdin(t, c.in, c.args...)
		assert.Equal(t, exitFail, code, "%v", c.args)
		assert.Empty(t, out.stdout)
		assert.Contains(t, out.stderr, c.want, "%v", c.args)
	}

	// A second user: no note — the line is the first's alone.
	code, out = runArgsStdin(t, other, "user", "add", "--login", "bob", "--password-stdin")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "bob", got["login"])
	assert.NotContains(t, got, "note")
	code, out = runArgs(t, "user", "list")
	require.Equal(t, exitOK, code, out.stderr)
	users := usersOf(t, out)
	require.Len(t, users, 2)
	assert.Equal(t, "alice", users[0]["login"])
	assert.Equal(t, "bob", users[1]["login"])
	assert.NotContains(t, users[0], "disabled_at", "a user that was never disabled carries no date")
	assert.NotContains(t, out.stdout, password)
	assert.NotContains(t, out.stdout, other)
	assert.Empty(t, out.stderr, "with a user, the list says nothing more")

	// passwd: an unknown login is an error; a new password signs in where the
	// service checks it — the command line has no login of its own.
	svc := serviceOn(t, url)
	code, out = runArgsStdin(t, other, "user", "passwd", "--password-stdin", "nobody")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "not found")
	code, out = runArgsStdin(t, "short\n", "user", "passwd", "--password-stdin", "alice")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "8 to 1024 bytes")
	code, out = runArgsStdin(t, other+"\n", "user", "passwd", "--password-stdin", "Alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.NotContains(t, out.stdout+out.stderr, other)
	_, _, err := svc.Login(t.Context(), "alice", other, "127.0.0.1")
	require.NoError(t, err, "the new password signs in")

	// disable: the user's sessions go in the same call, it cannot sign in
	// from the call on, and the list carries the date.
	_, _, err = svc.Login(t.Context(), "alice", other, "127.0.0.1")
	require.NoError(t, err)
	code, out = runArgs(t, "user", "disable", "Alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.Equal(t, true, got["disabled"])
	assert.EqualValues(t, 2, got["sessions_deleted"])
	code, out = runArgs(t, "user", "list")
	require.Equal(t, exitOK, code, out.stderr)
	users = usersOf(t, out)
	assert.NotEmpty(t, users[0]["disabled_at"])
	_, _, err = svc.Login(t.Context(), "alice", other, "127.0.0.1")
	require.ErrorIs(t, err, service.ErrBadLogin, "a disabled user is refused like a wrong password")

	// enable: the door back — the same password signs in again; its answer
	// says `enabled`, and carries no `disabled`.
	code, out = runArgs(t, "user", "enable", "alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.Equal(t, true, got["enabled"])
	assert.NotContains(t, got, "disabled")
	_, _, err = svc.Login(t.Context(), "alice", other, "127.0.0.1")
	require.NoError(t, err)
	code, out = runArgs(t, "user", "list")
	require.Equal(t, exitOK, code, out.stderr)
	assert.NotContains(t, usersOf(t, out)[0], "disabled_at")

	// An unknown login is refused by each command that names one.
	for _, args := range [][]string{{"user", "disable", "nobody"}, {"user", "enable", "nobody"}} {
		code, out = runArgs(t, args...)
		assert.Equal(t, exitFail, code, "%v", args)
		assert.Contains(t, out.stderr, "not found", "%v", args)
	}
}

// usersOf decodes the array `capsa user list` prints.
func usersOf(t *testing.T, out captured) []map[string]any {
	t.Helper()
	var users []map[string]any
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &users), "stdout: %s\nstderr: %s", out.stdout, out.stderr)
	return users
}

// TestConsoleAddress is where the command line says the console is: from
// CAPSA_HTTP_ADDR, a wildcard read as loopback — the console answers a
// loopback peer alone.
func TestConsoleAddress(t *testing.T) {
	for _, c := range []struct{ addr, want string }{
		{"127.0.0.1:8116", "http://127.0.0.1:8116/admin/"},
		{"0.0.0.0:8116", "http://127.0.0.1:8116/admin/"},
		{":8116", "http://127.0.0.1:8116/admin/"},
		{"[::1]:8116", "http://[::1]:8116/admin/"},
		{"localhost:8116", "http://localhost:8116/admin/"},
	} {
		assert.Equal(t, c.want, consoleAddress(c.addr), c.addr)
	}
}

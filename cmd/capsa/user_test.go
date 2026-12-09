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

// serviceOn is the service on the harness's server, for what the CLI has no command for.
func serviceOn(t *testing.T, url string) *service.Service {
	t.Helper()
	client, err := helixdb.New(url)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return service.New(store.New(client), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
}

// The console's logins from the command line: a password on no flag and in no output.
func TestUserCommands(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	t.Setenv(envHelixURL, url)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	const password = "correct horse battery"
	const other = "a second password"

	// A wrong invocation is a usage error, before any password is asked.
	code, out := runArgs(t, cmdUser, cmdUserAdd)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "user add needs --login")
	for _, args := range [][]string{{cmdUser, "passwd"}, {cmdUser, "disable", "a", "b"}, {cmdUser, "enable"}, {cmdUser, "list", argExtra}} {
		code, _ = runArgs(t, args...)
		assert.Equal(t, exitUsage, code, "%v", args)
	}

	// No user: the list is empty and one line says how the first is made.
	code, out = runArgsStdin(t, "", cmdUser, "list")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, "[]", strings.TrimSpace(out.stdout))
	assert.Contains(t, out.stderr, "`capsa user add --login NAME`")
	assert.Contains(t, out.stderr, urlAdminConsole)

	// A standard input that is not a terminal: refused with the way out, nothing written.
	code, out = runArgs(t, cmdUser, cmdUserAdd, flagLogin, "alice")
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, flagPasswordStdin)

	// The first user: stored in lowercase, one line on how to sign in, the password in no output.
	code, out = runArgsStdin(t, password+"\n", cmdUser, cmdUserAdd, flagLogin, "Alice", flagPasswordStdin)
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.Contains(t, got["note"], "the first user")
	assert.Contains(t, got["note"], urlAdminConsole)
	assert.NotContains(t, out.stdout+out.stderr, password, "a password reaches no output")

	// The bounds are the service's, and a name is taken however it is typed.
	for _, c := range []struct {
		args []string
		in   string
		want string
	}{
		{[]string{cmdUser, cmdUserAdd, flagLogin, "bob", flagPasswordStdin}, "short\n", "8 to 1024 bytes"},
		{[]string{cmdUser, cmdUserAdd, flagLogin, "bad login!", flagPasswordStdin}, password + "\n", "a login is 1 to 64 bytes"},
		{[]string{cmdUser, cmdUserAdd, flagLogin, "ALICE", flagPasswordStdin}, password + "\r\n", "taken"},
	} {
		code, out = runArgsStdin(t, c.in, c.args...)
		assert.Equal(t, exitFail, code, "%v", c.args)
		assert.Empty(t, out.stdout)
		assert.Contains(t, out.stderr, c.want, "%v", c.args)
	}

	// A second user: no note — the line is the first's alone.
	code, out = runArgsStdin(t, other, cmdUser, cmdUserAdd, flagLogin, "bob", flagPasswordStdin)
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "bob", got["login"])
	assert.NotContains(t, got, "note")
	code, out = runArgs(t, cmdUser, "list")
	require.Equal(t, exitOK, code, out.stderr)
	users := usersOf(t, out)
	require.Len(t, users, 2)
	assert.Equal(t, "alice", users[0]["login"])
	assert.Equal(t, "bob", users[1]["login"])
	assert.NotContains(t, users[0], "disabled_at", "a user that was never disabled carries no date")
	assert.NotContains(t, out.stdout, password)
	assert.NotContains(t, out.stdout, other)
	assert.Empty(t, out.stderr, "with a user, the list says nothing more")

	// passwd: an unknown login is an error; a new password signs in.
	svc := serviceOn(t, url)
	code, out = runArgsStdin(t, other, cmdUser, "passwd", flagPasswordStdin, "nobody")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "not found")
	code, out = runArgsStdin(t, "short\n", cmdUser, "passwd", flagPasswordStdin, "alice")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "8 to 1024 bytes")
	code, out = runArgsStdin(t, other+"\n", cmdUser, "passwd", flagPasswordStdin, "Alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.NotContains(t, out.stdout+out.stderr, other)
	_, _, err := svc.Login(t.Context(), "alice", other, "127.0.0.1")
	require.NoError(t, err, "the new password signs in")

	// disable: the sessions go in the same call, and the list carries the date.
	_, _, err = svc.Login(t.Context(), "alice", other, "127.0.0.1")
	require.NoError(t, err)
	code, out = runArgs(t, cmdUser, "disable", "Alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.Equal(t, true, got["disabled"])
	assert.EqualValues(t, 2, got["sessions_deleted"])
	code, out = runArgs(t, cmdUser, "list")
	require.Equal(t, exitOK, code, out.stderr)
	users = usersOf(t, out)
	assert.NotEmpty(t, users[0]["disabled_at"])
	_, _, err = svc.Login(t.Context(), "alice", other, "127.0.0.1")
	require.ErrorIs(t, err, service.ErrBadLogin, "a disabled user is refused like a wrong password")

	// enable: the same password signs in again; the answer says `enabled`.
	code, out = runArgs(t, cmdUser, "enable", "alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.Equal(t, true, got["enabled"])
	assert.NotContains(t, got, "disabled")
	_, _, err = svc.Login(t.Context(), "alice", other, "127.0.0.1")
	require.NoError(t, err)
	code, out = runArgs(t, cmdUser, "list")
	require.Equal(t, exitOK, code, out.stderr)
	assert.NotContains(t, usersOf(t, out)[0], "disabled_at")

	// An unknown login is refused by each command that names one.
	for _, args := range [][]string{{cmdUser, "disable", "nobody"}, {cmdUser, "enable", "nobody"}} {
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

// The console's address: from CAPSA_HTTP_ADDR, a wildcard read as loopback.
func TestConsoleAddress(t *testing.T) {
	for _, c := range []struct{ addr, want string }{
		{addrLoopback8116, urlAdminConsole},
		{addrWildcard8116, urlAdminConsole},
		{":8116", urlAdminConsole},
		{addrIPv6Loopback8116, "http://[::1]:8116/admin/"},
		{"localhost:8116", "http://localhost:8116/admin/"},
	} {
		assert.Equal(t, c.want, consoleAddress(c.addr), c.addr)
	}
}

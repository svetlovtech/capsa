package main

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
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

// serviceOn is the service on the database the CLI was pointed at, for what the CLI has no command for.
func serviceOn(t *testing.T, url string) *service.Service {
	t.Helper()
	return service.New(teststore.StoreOnDSN(t, url), nil, slog.New(slog.DiscardHandler), service.Config{})
}

// The console's logins from the command line: a password on no flag and in no output.
func TestUserCommands(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	t.Setenv(envDatabaseURL, url)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	const password = "correct horse battery"
	const other = "a second password"

	// A wrong invocation is a usage error, before any password is asked.
	code, out := runArgs(t, cmdUser, cmdUserAdd)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "user add needs --login")
	for _, args := range [][]string{
		{cmdUser, "passwd"}, {cmdUser, "passwd", "a", "b"}, {cmdUser, "passwd", "--no-such-flag", "a"},
		{cmdUser, "disable", "a", "b"}, {cmdUser, "enable"}, {cmdUser, "list", argExtra},
	} {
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

	// passwd: an unknown login, an empty input and a password outside the bounds are failures, and a new
	// password signs in.
	svc := serviceOn(t, url)
	code, out = runArgsStdin(t, other, cmdUser, "passwd", flagPasswordStdin, "nobody")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "not found")
	for _, in := range []string{"short\n", ""} {
		code, out = runArgsStdin(t, in, cmdUser, "passwd", flagPasswordStdin, "alice")
		assert.Equal(t, exitFail, code, "the input is %q", in)
		assert.Contains(t, out.stderr, "8 to 1024 bytes")
	}
	code, out = runArgsStdin(t, other+"\n", cmdUser, "passwd", flagPasswordStdin, "Alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.EqualValues(t, 0, got["sessions_ended"], "no session was open")
	assert.NotContains(t, out.stdout+out.stderr, other)
	_, _, err := svc.Console().Login(t.Context(), "alice", other, "127.0.0.1")
	require.NoError(t, err, "the new password signs in")

	// A password changed ends the user's sessions, and the answer counts them; --keep-sessions keeps
	// them. A failed change ends none.
	signIn := func() string {
		token, _, err := svc.Console().Login(t.Context(), "alice", other, "127.0.0.1")
		require.NoError(t, err)
		return token
	}
	ended := func(token string) bool {
		_, err := svc.Console().SessionToken(t.Context(), token)
		return errors.Is(err, service.ErrNotFound)
	}
	one := signIn()
	code, out = runArgsStdin(t, "", cmdUser, "passwd", flagPasswordStdin, "alice")
	require.Equal(t, exitFail, code, out.stderr)
	assert.False(t, ended(one), "a failed change ends no session")
	two := signIn()
	code, out = runArgsStdin(t, other+"\n", cmdUser, "passwd", flagPasswordStdin, "alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.EqualValues(t, 3, got["sessions_ended"], "the sign-in above, and the two since")
	assert.True(t, ended(one), "the sessions the user had are ended")
	assert.True(t, ended(two))
	kept := signIn()
	code, out = runArgsStdin(t, other+"\n", cmdUser, "passwd", flagPasswordStdin, flagKeepSessions, "alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.EqualValues(t, 0, got["sessions_ended"])
	assert.False(t, ended(kept), "--keep-sessions keeps the session")
	assert.NotContains(t, out.stdout+out.stderr, other)

	// disable: the sessions go in the same call, and the list carries the date.
	_, _, err = svc.Console().Login(t.Context(), "alice", other, "127.0.0.1")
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
	_, _, err = svc.Console().Login(t.Context(), "alice", other, "127.0.0.1")
	require.ErrorIs(t, err, service.ErrBadLogin, "a disabled user is refused like a wrong password")

	// enable: the same password signs in again; the answer says `enabled`.
	code, out = runArgs(t, cmdUser, "enable", "alice")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "alice", got["login"])
	assert.Equal(t, true, got["enabled"])
	assert.NotContains(t, got, "disabled")
	_, _, err = svc.Console().Login(t.Context(), "alice", other, "127.0.0.1")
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

// The administrator named by the environment: while CAPSA_ADMIN_PASSWORD is set, the command line
// refuses a hand's change on that login — exit 1, the message naming the setting, nothing written —
// and `user enable` is a no-op success. With the password unset the same calls succeed.
func TestUserCommandsOnTheEnvironmentAdministrator(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	const password = "correct horse battery staple"
	t.Setenv(envDatabaseURL, url)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	t.Setenv("CAPSA_ADMIN_LOGIN", "root")
	t.Setenv("CAPSA_ADMIN_PASSWORD", password)
	svc := serviceOn(t, url)

	// A refused command writes nothing: the login is not there afterwards.
	for _, c := range []struct {
		args []string
		in   string
	}{
		{[]string{cmdUser, cmdUserAdd, flagLogin, "ROOT", flagPasswordStdin}, password + "\n"},
		{[]string{cmdUser, "passwd", flagPasswordStdin, "root"}, password + "\n"},
		{[]string{cmdUser, "role", "root", "user"}, ""},
		{[]string{cmdUser, "disable", "root"}, ""},
	} {
		code, out := runArgsStdin(t, c.in, c.args...)
		assert.Equal(t, exitFail, code, "%v", c.args)
		assert.Empty(t, out.stdout, "%v", c.args)
		assert.Contains(t, out.stderr, "CAPSA_ADMIN_LOGIN", "%v", c.args)
	}
	users, err := svc.Console().ListUsers(t.Context())
	require.NoError(t, err)
	assert.Empty(t, users, "a refused command changed nothing")

	// enable is a no-op success.
	code, out := runArgs(t, cmdUser, "enable", "root")
	require.Equal(t, exitOK, code, out.stderr)
	assert.JSONEq(t, `{"login":"root","enabled":true}`, strings.TrimSpace(out.stdout))

	// With the password unset, the same calls succeed: the account is an ordinary administrator.
	t.Setenv("CAPSA_ADMIN_PASSWORD", "")
	code, out = runArgsStdin(t, password+"\n", cmdUser, cmdUserAdd, flagLogin, "root", flagPasswordStdin)
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgsStdin(t, "another long password\n", cmdUser, "passwd", flagPasswordStdin, "root")
	require.Equal(t, exitOK, code, out.stderr)
	// The one administrator of the installation: the door is not closed — the refusal names the last admin who
	// can sign in, and nothing is written. A second administrator standing, the same call succeeds.
	code, out = runArgs(t, cmdUser, "disable", "root")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "the last admin who can sign in is not demoted or disabled")
	_, _, err = svc.Console().Login(t.Context(), "root", "another long password", "127.0.0.1")
	require.NoError(t, err, "the administrator still signs in")
	code, out = runArgsStdin(t, password+"\n", cmdUser, cmdUserAdd, flagLogin, "ada", flagPasswordStdin)
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, cmdUser, "disable", "root")
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, cmdUser, "enable", "root")
	require.Equal(t, exitOK, code, out.stderr)
	_, _, err = svc.Console().Login(t.Context(), "root", "another long password", "127.0.0.1")
	require.NoError(t, err)
}

// A list of grants is read as the listing prints it: the groups of a grant are apart by commas, so a field
// with no colon after a grant naming its groups is one more group — a base there is written `slug:level`.
func TestGrantList(t *testing.T) {
	for _, c := range []struct {
		list string
		want []string
	}{
		{"", []string{}},
		{" , ", []string{}},
		{"ops", []string{"ops"}},
		{" ops , beta ,ops", []string{"ops", "beta", "ops"}},
		{"ops:read", []string{"ops:read"}},
		{"beta:read,tasks", []string{"beta:read", "tasks"}}, // no groups named before: a bare slug
		{"beta:read:lint,tasks", []string{"beta:read:lint,tasks"}},
		{"beta:read:lint, tasks ,", []string{"beta:read:lint,tasks"}},
		{"beta:read:lint,tasks,ops:owner:tasks", []string{"beta:read:lint,tasks", "ops:owner:tasks"}},
		{"beta:read:lint,tasks,ops:write", []string{"beta:read:lint,tasks", "ops:write"}},
		{"beta:read:lint,tasks,ops", []string{"beta:read:lint,tasks,ops"}},
		{"beta:write:,ops", []string{"beta:write:,ops"}}, // the third field stands, empty
	} {
		assert.Equal(t, c.want, grantList(c.list), "%q", c.list)
	}
	// The name that is no group's is the first such in the list; a base written bare after a grant with its
	// groups is read as one of its groups, and is the name refused.
	for list, want := range map[string]string{
		"ops:write:skills":           "skills",
		"ops:write:tasks,lint":       "",
		"ops:write:lint,beta:read":   "",
		"ops:write:lint,beta":        "beta",
		"ops:write:lint,skills,beta": "skills",
		"ops:write:tickets:v2":       "tickets:v2", // the whole name: a group's name has no colon
	} {
		name, bad := refusedGroup(list)
		assert.Equal(t, want != "", bad, "%q", list)
		assert.Equal(t, want, name, "%q", list)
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

// A console user's role and bundles from the command line: the two flags of `user add`, the two commands
// that change them later, the list that answers them — and the refusals, each before anything is written:
// a role outside the two, a slug that is no bundle, a user left with no bundle, the last admin demoted.
func TestUserRolesAndBundles(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	t.Setenv(envDatabaseURL, url)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	const password = "correct horse battery"
	const bundleOps, bundleBeta, roleUser, roleAdmin = "ops", "beta", "user", "admin"
	svc := serviceOn(t, url)
	add := func(login string, args ...string) (int, captured) {
		return runArgsStdin(t, password+"\n", append([]string{cmdUser, cmdUserAdd, flagLogin, login, flagPasswordStdin}, args...)...)
	}

	// The first user, as the call without the flags made it always: an admin that holds no bundle.
	code, out := add("Alice")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, roleAdmin, got["role"])
	assert.Equal(t, []any{}, got["bundles"], "no bundle: an empty list, not null")

	// A wrong invocation is a usage error, before any configuration is read and any password asked.
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{cmdUser, cmdUserAdd, flagLogin, "bob", "--role", "owner", flagPasswordStdin}, "takes --role admin or user"},
		{[]string{cmdUser, "role", "alice"}, "accepts 2 arg(s)"},
		{[]string{cmdUser, "role", "alice", "owner"}, `takes admin or user, not "owner"`},
		{[]string{cmdUser, "role", "nobody", "admin", "user"}, "accepts 2 arg(s)"},
		{[]string{cmdUser, "bundles"}, "accepts between 1 and 2 arg(s)"},
		{[]string{cmdUser, "bundles", "alice", "ops", "beta"}, "accepts between 1 and 2 arg(s)"},
		{[]string{cmdUser, "bundles", "alice", "ops:root"}, `takes a level read, write or owner, not "ops:root"`},
		{[]string{cmdUser, "bundles", "alice", "ops:write:skills"}, `takes a tool group memory, tasks, lint, core or literal, not "skills"`},
		{[]string{cmdUser, cmdUserAdd, flagLogin, "bob", "--role", "user", "--bundles", "ops:write:skills", flagPasswordStdin}, `takes a tool group memory, tasks, lint, core or literal, not "skills"`},
		{[]string{cmdUser, "bundles", "alice", "ops:write:tasks,beta"}, `takes a tool group memory, tasks, lint, core or literal, not "beta"`},
		{[]string{cmdUser, cmdUserAdd, flagLogin, "bob", "--role", "user", "--bundles", "ops:write:tasks,beta", flagPasswordStdin}, `takes a tool group memory, tasks, lint, core or literal, not "beta"`},
		// A group's name has no colon: the grant's separator is its own, and the name is refused whole.
		{[]string{cmdUser, "bundles", "alice", "ops:write:tickets:v2"}, `takes a tool group memory, tasks, lint, core or literal, not "tickets:v2"`},
		{[]string{cmdUser, cmdUserAdd, flagLogin, "bob", "--role", "user", "--bundles", "ops:write:tickets:v2", flagPasswordStdin}, `takes a tool group memory, tasks, lint, core or literal, not "tickets:v2"`},
	} {
		code, out = runArgs(t, c.args...)
		assert.Equal(t, exitUsage, code, "%v: %s", c.args, out.stderr)
		assert.Contains(t, out.stderr, c.want, "%v", c.args)
	}

	// A user of role user is given at least one bundle — with none, and with a slug that is no bundle,
	// the user is not made.
	for _, c := range []struct{ args, want []string }{
		{[]string{"--role", roleUser}, []string{"at least one bundle"}},
		{[]string{"-r", roleUser, "--bundles", bundleOps}, []string{bundleOps}},
	} {
		code, out = add("bob", c.args...)
		assert.Equal(t, exitFail, code, "%v", c.args)
		assert.Empty(t, out.stdout)
		assert.Contains(t, out.stderr, c.want[0], "%v", c.args)
	}
	users, err := svc.Console().ListUsers(t.Context())
	require.NoError(t, err)
	require.Len(t, users, 1, "nothing was written")

	// Made with the bundles by slug — trimmed, as the flags give them — once the bundles exist.
	for _, slug := range []string{bundleOps, bundleBeta} {
		_, err = svc.CreateBundle(t.Context(), "cli:user", slug, "", "")
		require.NoError(t, err)
	}
	code, out = add("Bob", "-r", roleUser, "-b", bundleBeta+" , "+bundleOps+" ,"+bundleBeta)
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "bob", got["login"])
	assert.Equal(t, roleUser, got["role"])
	assert.Equal(t, []any{bundleBeta + ":write", bundleOps + ":write"}, got["bundles"], "as stored: in slug order, a repeat left out, each with its level")

	// The list answers each user's role and the slugs of their bundles.
	code, out = runArgs(t, cmdUser, "list")
	require.Equal(t, exitOK, code, out.stderr)
	list := usersOf(t, out)
	require.Len(t, list, 2)
	assert.Equal(t, roleAdmin, list[0]["role"])
	assert.Equal(t, []any{}, list[0]["bundles"])
	assert.Equal(t, roleUser, list[1]["role"])
	assert.Equal(t, []any{bundleBeta + ":write", bundleOps + ":write"}, list[1]["bundles"])

	// `user role` and `user bundles`: the answers name the login and what was set.
	code, out = runArgs(t, cmdUser, "role", "Bob", roleAdmin)
	require.Equal(t, exitOK, code, out.stderr)
	assert.JSONEq(t, `{"login":"bob","role":"admin"}`, strings.TrimSpace(out.stdout))
	code, out = runArgs(t, cmdUser, "bundles", "Bob", "")
	require.Equal(t, exitOK, code, out.stderr, "an admin's list may be emptied")
	assert.JSONEq(t, `{"login":"bob","bundles":[]}`, strings.TrimSpace(out.stdout))
	code, out = runArgs(t, cmdUser, "bundles", "bob", " "+bundleOps+" ")
	require.Equal(t, exitOK, code, out.stderr)
	assert.JSONEq(t, `{"login":"bob","bundles":["ops:write"]}`, strings.TrimSpace(out.stdout), "a bare slug is at write, and is printed with it")
	code, out = runArgs(t, cmdUser, "role", "bob", roleUser)
	require.Equal(t, exitOK, code, out.stderr, "a user given a bundle is made a user")

	// The refusals: a user left with no bundle; the last admin demoted — a grant held does not make a
	// second admin; a slug that is no bundle; an unknown login.
	code, out = runArgs(t, cmdUser, "bundles", "bob", "")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "at least one bundle")
	code, out = runArgs(t, cmdUser, "role", "alice", roleUser)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "at least one bundle", "an admin given no bundle is not made a user")
	code, out = runArgs(t, cmdUser, "bundles", "alice", bundleBeta)
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, cmdUser, "role", "alice", roleUser)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "the last admin who can sign in is not demoted")
	// A level is given with the base — at a make, and by `user bundles`, which lists them without a list. The
	// same list at the same levels again writes no row; a level outside the three is refused by the service at
	// a make, before the store is asked.
	rows := func() int {
		all, err := svc.RecentAudit(t.Context(), 100)
		require.NoError(t, err)
		return len(all)
	}
	code, out = add("Carol", "-r", roleUser, "-b", bundleOps+":read,"+bundleBeta)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, []any{bundleBeta + ":write", bundleOps + ":read"}, mustJSON(t, out)["bundles"])
	code, out = runArgs(t, cmdUser, "bundles", "carol", bundleBeta+":read, "+bundleOps+":owner")
	require.Equal(t, exitOK, code, out.stderr)
	assert.JSONEq(t, `{"login":"carol","bundles":["beta:read","ops:owner"]}`, strings.TrimSpace(out.stdout))
	code, out = runArgs(t, cmdUser, "bundles", "carol")
	require.Equal(t, exitOK, code, out.stderr)
	assert.JSONEq(t, `{"login":"carol","bundles":["beta:read","ops:owner"]}`, strings.TrimSpace(out.stdout))
	before := rows()
	code, out = runArgs(t, cmdUser, "bundles", "carol", "ops:owner,beta:read")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, before, rows(), "the same list at the same levels writes no row")
	// A grant names the tool groups a member may use: the third field, apart by commas; listed in the catalog's
	// order, and the same list again writes no row.
	before = rows()
	code, out = runArgs(t, cmdUser, "bundles", "carol", bundleBeta+":read:lint,tasks,"+bundleOps+":owner:tasks")
	require.Equal(t, exitOK, code, out.stderr)
	assert.JSONEq(t, `{"login":"carol","bundles":["beta:read:tasks,lint","ops:owner:tasks"]}`, strings.TrimSpace(out.stdout))
	code, out = runArgs(t, cmdUser, "bundles", "carol", bundleBeta+":read:tasks,lint,"+bundleOps+":owner:tasks")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, before+1, rows(), "the same list with the same groups again writes no row")
	code, out = runArgs(t, cmdUser, "bundles", "carol")
	require.Equal(t, exitOK, code, out.stderr)
	assert.JSONEq(t, `{"login":"carol","bundles":["beta:read:tasks,lint","ops:owner:tasks"]}`, strings.TrimSpace(out.stdout))
	// The list is read as the listing prints it: the groups of a grant apart by commas, and a base that follows
	// such a grant written with its level. Written bare there it is one more group of the grant, and refused —
	// the message says how a base is written — before anything is read or written.
	before = rows()
	code, out = runArgs(t, cmdUser, "bundles", "carol", bundleBeta+":read:lint,tasks,"+bundleOps+":write")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, before+1, rows(), "the level of the second grant moved: a row")
	code, out = runArgs(t, cmdUser, "bundles", "carol")
	require.Equal(t, exitOK, code, out.stderr)
	assert.JSONEq(t, `{"login":"carol","bundles":["beta:read:tasks,lint","ops:write"]}`, strings.TrimSpace(out.stdout))
	code, out = runArgs(t, cmdUser, "bundles", "carol", bundleBeta+":read:tasks,lint,"+bundleOps)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, `takes a tool group memory, tasks, lint, core or literal, not "ops"`)
	assert.Contains(t, out.stderr, "is written slug:level")
	assert.Equal(t, before+1, rows(), "a refused list wrote nothing")
	code, out = add("erin", "-r", roleUser, "-b", bundleBeta+":read:lint,tasks,"+bundleOps+":owner")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, []any{bundleBeta + ":read:tasks,lint", bundleOps + ":owner"}, mustJSON(t, out)["bundles"], "`user add` reads the list the same way")
	code, out = add("dan", "-r", roleUser, "-b", bundleOps+":root")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "a level is read, write or owner")
	for _, args := range [][]string{
		{cmdUser, "bundles", "alice", "ghost"},
		{cmdUser, "bundles", "alice", bundleBeta + ",ghost"},
		{cmdUser, "role", "nobody", roleUser},
		{cmdUser, "bundles", "nobody", bundleOps},
	} {
		code, out = runArgs(t, args...)
		assert.Equal(t, exitFail, code, "%v", args)
		assert.Empty(t, out.stdout)
	}
	users, err = svc.Console().ListUsers(t.Context())
	require.NoError(t, err)
	assert.Equal(t, roleUser, users[1].Role)
	assert.ElementsMatch(t, []string{bundleOps}, slugsOf(&users[1]))
	assert.Equal(t, roleAdmin, users[0].Role, "the last admin stands")
	assert.ElementsMatch(t, []string{bundleBeta}, slugsOf(&users[0]), "a refused command changed nothing")
}

// slugsOf answers the slugs of the bundles a user holds.
func slugsOf(u *store.User) []string {
	out := make([]string, 0, len(u.Bundles))
	for _, b := range u.Bundles {
		out = append(out, b.Slug)
	}
	return out
}

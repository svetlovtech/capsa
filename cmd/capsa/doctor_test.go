package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/teststore"
)

// check is one line of the doctor's report as the command prints it.
func check(t *testing.T, got map[string]any, name string) map[string]any {
	t.Helper()
	checks, _ := got["checks"].([]any)
	for _, c := range checks {
		if m, _ := c.(map[string]any); m["name"] == name {
			return m
		}
	}
	t.Fatalf("no %q check in %v", name, checks)
	return nil
}

func TestDoctorCommand(t *testing.T) {
	clearSettings(t)

	// A database that does not answer: the report is printed, the exit is 1, the address masked — its user
	// information whole, a key written as the user name as a password.
	for _, tc := range []struct{ name, userinfo string }{
		{"a user name and a password", "nobody:" + dsnPassword},
		{"a key as the user name", dsnPassword},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CAPSA_DATABASE_URL", "postgres://"+tc.userinfo+"@127.0.0.1:1/capsa")
			code, out := runArgs(t, "doctor")
			assert.Equal(t, exitFail, code)
			got := mustJSON(t, out)
			assert.Equal(t, false, got["ready"])
			server := check(t, got, "server")
			assert.Equal(t, "failed", server["status"])
			assert.Regexp(t, `^postgres://\*\*\*@127\.0\.0\.1:1$`, got["url"], "the report's address is by its scheme and its host, the user information masked")
			assert.Contains(t, out.stderr, "error: the database is not ready for capsa", "the failure is said in words")
			assert.Contains(t, out.stderr, "server:", "and every check that is not ok warns with its fix")
			assert.NotContains(t, out.stdout+out.stderr, dsnPassword, "neither the password nor the key is echoed")
		})
	}

	// An address that is not the URL form is refused, not a crash.
	t.Setenv("CAPSA_DATABASE_URL", "mysql://user@host/capsa")
	code, out := runArgs(t, "doctor")
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "CAPSA_DATABASE_URL")

	// A database of the test's own: reached, ready, the two extensions, the ledger at the binary's head.
	// One database for the three runs of the doctor, and the user row goes into it too.
	_, udb, dsn := teststore.StoreOnDB(t)
	t.Setenv("CAPSA_DATABASE_URL", dsn)
	code, out = runArgs(t, "doctor")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, true, got["ready"])
	assert.Equal(t, "ok", check(t, got, "server")["status"])
	assert.Equal(t, "ok", check(t, got, "extensions")["status"])
	assert.Equal(t, "ok", check(t, got, "ledger")["status"])
	storage := check(t, got, "storage")
	assert.Equal(t, "warn", storage["status"], "the tests' server runs with fsync off: a word, never a failure")
	assert.Contains(t, storage["detail"], "fsync")

	// The plugins on: a plugin nobody set stands in its default.
	plugins := check(t, got, "plugins")
	assert.Equal(t, "ok", plugins["status"])
	assert.Equal(t, "on: tasks", plugins["detail"])

	// CAPSA_PLUGINS is the whole truth: the row says so, and ready does not move.
	t.Setenv("CAPSA_PLUGINS", "none")
	code, out = runArgs(t, "doctor")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ready"])
	plugins = check(t, got, "plugins")
	assert.Equal(t, "ok", plugins["status"])
	assert.Equal(t, "none on — named by CAPSA_PLUGINS", plugins["detail"])
	t.Setenv("CAPSA_PLUGINS", "")

	// --fix is accepted and adds nothing.
	code, out = runArgs(t, "doctor", "--fix")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ready"])
	assert.Equal(t, "ok", check(t, got, "ledger")["status"])

	// No user is a warning that names the command, and ready stays true.
	users := check(t, got, "users")
	assert.Equal(t, "warn", users["status"])
	assert.Contains(t, users["detail"], "no user")
	assert.Equal(t, "run capsa user add --login NAME", users["fix"])
	_, err := udb.ExecContext(t.Context(), `INSERT INTO users (id, login, password_hash, created_at) VALUES ('u1', 'alice', 'not-a-hash', now())`)
	require.NoError(t, err)
	code, out = runArgs(t, "doctor")
	require.Equal(t, exitOK, code, out.stderr)
	users = check(t, mustJSON(t, out), "users")
	assert.Equal(t, "ok", users["status"])
	assert.Contains(t, users["detail"], "1 users")

	code, _ = runArgs(t, "doctor", "extra")
	assert.Equal(t, exitUsage, code)
}

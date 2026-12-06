package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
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

	// A server that does not answer: the report is printed, the exit is 1,
	// and the address — a password in it — is masked everywhere.
	url := refusingURL(t)
	t.Setenv("CAPSA_HELIX_URL", url)
	code, out := runArgs(t, "doctor")
	assert.Equal(t, exitFail, code)
	got := mustJSON(t, out)
	assert.Equal(t, false, got["ready"])
	server := check(t, got, "server")
	assert.Equal(t, "failed", server["status"])
	assert.Regexp(t, `^http://nobody:\*\*\*@127\.0\.0\.1:\d+$`, got["url"], "the report's address is masked")
	assert.Contains(t, out.stderr, "error: the HelixDB server is not ready for capsa", "the failure is said in words")
	assert.Contains(t, out.stderr, "server:", "and every check that is not ok warns with its fix")
	assert.Contains(t, out.stderr, "connection refused", "the network's own reason, never a secret")
	assert.NotContains(t, out.stdout+out.stderr, "nothing@127.0.0.1", "the password is not echoed")

	// A URL that is not a server address is refused by the configuration,
	// not by a crash.
	t.Setenv("CAPSA_HELIX_URL", "mysql://user@host/capsa")
	code, out = runArgs(t, "doctor")
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "CAPSA_HELIX_URL must be an http(s) URL with a host")

	// The harness's server: reached, ready, a writer, the indexes built —
	// and the storage worth a word, the test's server keeping its data in
	// memory.
	t.Setenv("CAPSA_HELIX_URL", scratch(t))
	code, out = runArgs(t, "doctor")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ready"])
	assert.Equal(t, "writer", got["mode"])
	assert.Equal(t, "open", got["storage"])
	assert.Equal(t, "ok", check(t, got, "server")["status"])
	assert.Equal(t, "ok", check(t, got, "mode")["status"])
	assert.Equal(t, "ok", check(t, got, "indexes")["status"])
	storage := check(t, got, "storage")
	assert.Equal(t, "warn", storage["status"], "a throwaway server is a fair use, and worth a word")
	assert.Contains(t, storage["fix"], "HELIX_DATA_DIR")

	// --fix is accepted and adds nothing: a missing index is built as at
	// every start, and there is nothing left to build by hand.
	code, out = runArgs(t, "doctor", "--fix")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ready"])
	assert.Equal(t, "ok", check(t, got, "indexes")["status"])

	// The console's users (P3e): none is a warning that names the command —
	// nobody can sign in and no route makes one — and ready stays true. With a
	// user (made behind the service: no hash is computed here) it is ok.
	users := check(t, got, "users")
	assert.Equal(t, "warn", users["status"])
	assert.Contains(t, users["detail"], "no user")
	assert.Equal(t, "capsa user add --login NAME", users["fix"])
	client, err := helixdb.New(os.Getenv("CAPSA_HELIX_URL"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	_, err = store.New(client).CreateUser(t.Context(), "alice", "not-a-hash", nil)
	require.NoError(t, err)
	code, out = runArgs(t, "doctor")
	require.Equal(t, exitOK, code, out.stderr)
	users = check(t, mustJSON(t, out), "users")
	assert.Equal(t, "ok", users["status"])
	assert.Contains(t, users["detail"], "1 users")

	code, _ = runArgs(t, "doctor", "extra")
	assert.Equal(t, exitUsage, code)
}

package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// `capsa doctor` on the database's door keeps the command's contract: the JSON on stdout, the diagnostics on
// stderr, the exit codes, and the address masked. The database is one an administrator made ready; the tests'
// server runs with fsync off.
func TestDoctorCommandOnPostgreSQL(t *testing.T) {
	clearSettings(t)

	// An address nobody answers at: the report is printed, the exit is 1, the address masked.
	t.Setenv(envDatabaseURL, "postgres://nobody:"+dsnPassword+"@"+closedPort(t)+"/capsa")
	code, out := runArgs(t, "doctor")
	assert.Equal(t, exitFail, code)
	got := mustJSON(t, out)
	assert.Equal(t, false, got["ready"])
	server := check(t, got, "server")
	assert.Equal(t, "failed", server["status"])
	assert.Regexp(t, `^postgres://\*\*\*@127\.0\.0\.1:\d+$`, got["url"], "the report's address is by its scheme and its host, the user information masked")
	assert.Contains(t, out.stderr, "error: the database is not ready for capsa", "the failure is said in words")
	assert.Contains(t, out.stderr, "server:", "and every check that is not ok warns with its fix")
	assert.NotContains(t, out.stdout+out.stderr, dsnPassword, "the password is not echoed")

	// An address that is not a connection string is refused, not a crash.
	t.Setenv(envDatabaseURL, "mysql://user@host/capsa")
	code, out = runArgs(t, "doctor")
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "CAPSA_DATABASE_URL")

	// A database as a start leaves it: ready, and a server without fsync is worth a word.
	t.Setenv(envDatabaseURL, readyDatabase(t))
	code, out = runArgs(t, "doctor")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ready"])
	for _, name := range []string{"transport", "server", "extensions", "library", "ledger", "role"} {
		assert.Equal(t, "ok", check(t, got, name)["status"], name)
	}
	assert.Contains(t, check(t, got, "server")["detail"], "PostgreSQL")
	assert.Contains(t, check(t, got, "extensions")["detail"], postgres.VectorExt)
	storage := check(t, got, "storage")
	assert.Equal(t, "warn", storage["status"], "the tests' server runs with fsync off")
	assert.Contains(t, storage["fix"], "fsync = on")
	assert.Empty(t, got["indexes_built"], "the ledger is brought here, and no index is named")

	// --fix is accepted and adds nothing.
	code, out = runArgs(t, "doctor", "--fix")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ready"])
	assert.Contains(t, check(t, got, "ledger")["detail"], "none pending")

	// A database without the extensions: a failed check with the administrator's command, and the exit is 1.
	// A database from nothing: the stand's template stands the extensions in every copy of it.
	t.Setenv(envDatabaseURL, testdb.BarePG(t).URL)
	code, out = runArgs(t, "doctor")
	assert.Equal(t, exitFail, code)
	got = mustJSON(t, out)
	assert.Equal(t, false, got["ready"])
	extensions := check(t, got, "extensions")
	assert.Equal(t, "failed", extensions["status"])
	assert.Contains(t, extensions["detail"], "CREATE EXTENSION "+postgres.VectorExt+";")

	code, _ = runArgs(t, "doctor", "extra")
	assert.Equal(t, exitUsage, code)
}

// `capsa config check` examines the home by the doctor of the door that names it: reached and ready, or the
// check that failed in the doctor's words; no address and no password in the answer.
func TestConfigCheckOnPostgreSQL(t *testing.T) {
	clearSettings(t)
	t.Setenv(envDatabaseURL, "postgres://nobody:"+dsnPassword+"@"+closedPort(t)+"/capsa")
	code, out := runArgs(t, cmdConfig, "check")
	assert.Equal(t, exitFail, code)
	got := mustJSON(t, out)
	assert.Equal(t, false, got["ok"])
	assert.Equal(t, false, got["database"].(map[string]any)["reachable"])
	assert.Contains(t, got["error"], "server:", "the check that failed, in the doctor's own words")
	assert.Contains(t, out.stderr, "config check failed:")
	assert.NotContains(t, out.stdout+out.stderr, dsnPassword)

	url := readyDatabase(t)
	t.Setenv(envDatabaseURL, url)
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ok"])
	masked, _ := httpx.MaskUserInfo(url, "***")
	assert.Equal(t, map[string]any{keyURL: masked, "reachable": true}, got["database"])
	assert.Empty(t, got["indexes_built"])
	assert.Contains(t, warningsOf(t, got), "storage:", "the tests' server runs without fsync, and the check says so")
}

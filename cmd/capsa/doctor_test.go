package main

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

	// A database that does not answer: the report is printed, the exit is 1.
	t.Setenv("CAPSA_DATABASE_URL", refusingDSN(t))
	code, out := runArgs(t, "doctor")
	assert.Equal(t, exitFail, code)
	got := mustJSON(t, out)
	assert.Equal(t, false, got["ready"])
	connect := check(t, got, "connect")
	assert.Equal(t, "failed", connect["status"])
	assert.Contains(t, out.stderr, "error: the database is not ready for capsa", "the failure is said in words")
	assert.Contains(t, out.stderr, "connect:", "and every check that is not ok warns with its fix")
	assert.Contains(t, out.stderr, "sslmode")

	// A URL that is not a database URL is refused by the report, not by a crash.
	t.Setenv("CAPSA_DATABASE_URL", "mysql://user@host/capsa")
	code, out = runArgs(t, "doctor")
	assert.Equal(t, exitFail, code)
	got = mustJSON(t, out)
	checks, _ := got["checks"].([]any)
	require.Len(t, checks, 1, "nothing else is examined on a bad URL")
	assert.Contains(t, check(t, got, "database url")["fix"], "postgres://")

	// A database with neither extension is not ready: both are named, and
	// --fix creates them — pg_search with the pgvector it requires.
	dsn := scratch(t)
	conn, err := pgx.Connect(t.Context(), dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(t.Context()) })
	_, err = conn.Exec(t.Context(), `DROP EXTENSION vector CASCADE`) // takes pg_search with it
	require.NoError(t, err)

	code, out = runArgs(t, "doctor")
	assert.Equal(t, exitFail, code)
	got = mustJSON(t, out)
	assert.Equal(t, false, got["ready"])
	pgvector := check(t, got, "pgvector")
	assert.Equal(t, "failed", pgvector["status"])
	assert.Contains(t, pgvector["fix"], "capsa doctor --fix")
	pgsearch := check(t, got, "pg_search")
	assert.Equal(t, "failed", pgsearch["status"])
	assert.Contains(t, pgsearch["detail"], "not created in this database")
	assert.Contains(t, pgsearch["fix"], "CREATE EXTENSION pg_search CASCADE")

	code, out = runArgs(t, "doctor", "--fix")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ready"])
	checks, _ = got["checks"].([]any)
	require.Len(t, checks, 6, "with both extensions in place the schema is examined too: %v", checks)
	assert.Equal(t, "ok", check(t, got, "pg_search")["status"])
	assert.Contains(t, out.stderr, "doctor created the pgvector extension")
	assert.Contains(t, out.stderr, "doctor created the pg_search extension")

	code, out = runArgs(t, "doctor")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, true, mustJSON(t, out)["ready"])
	assert.NotContains(t, out.stderr, "WARN", "nothing left to warn about")

	code, _ = runArgs(t, "doctor", "extra")
	assert.Equal(t, exitUsage, code)
}

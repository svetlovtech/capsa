package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// settings are every environment variable the CLI reads. A test that does
// not set one wants it unset: the developer's shell must not leak in. The
// content key is still among them — `capsa decrypt` reads it, and every
// other command refuses while it is set — though it is no longer a setting.
var settings = []string{
	"ENV_FILE", "READINESS_ADDR",
	"CAPSA_DATABASE_URL", "CAPSA_HTTP_ADDR", "CAPSA_LOG_LEVEL", "CAPSA_LOG_FORMAT",
	"CAPSA_EMBEDDINGS_BASE_URL", "CAPSA_EMBEDDINGS_API_KEY", "CAPSA_EMBEDDINGS_MODEL", "CAPSA_EMBEDDINGS_DIM",
	"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "CAPSA_EMBEDDINGS_DOC_PREFIX", "CAPSA_EMBEDDINGS_INPUT_TYPE", "CAPSA_EMBEDDINGS_DATA_COLLECTION", "CAPSA_EMBEDDINGS_FALLBACK_URL", "CAPSA_EMBEDDINGS_FALLBACK_API_KEY",
	"CAPSA_EMBEDDINGS_TIMEOUT_SECONDS",
	"CAPSA_VECTOR_EF_SEARCH", "CAPSA_FTS_CONFIG", "CAPSA_INDEX_INTERVAL_SECONDS", "CAPSA_TASK_LEASE_SECONDS", "CAPSA_CONTENT_KEY", "CAPSA_CONTENT_KEY_FILE",
	"CAPSA_RERANK_BASE_URL", "CAPSA_RERANK_API_KEY", "CAPSA_RERANK_MODEL", "CAPSA_RERANK_API",
	"CAPSA_RERANK_CANDIDATES", "CAPSA_RERANK_MIN_SCORE",
	"CAPSA_INSTRUCTIONS_FILE", "CAPSA_MCP_MAX_RESULT_BYTES", "CAPSA_TOOLS", "CAPSA_TOKEN",
}

// clearSettings unsets every setting for the test and restores the
// environment afterwards.
func clearSettings(t *testing.T) {
	t.Helper()
	for _, k := range settings {
		t.Setenv(k, "") // registers the restore to whatever the variable was
		require.NoError(t, os.Unsetenv(k))
	}
}

// captured is what a command printed, on stdout and on stderr.
type captured struct {
	stdout, stderr string
}

// capsys replaces os.Stdout and os.Stderr with pipes for the test; the
// function it returns puts the originals back and gives what was written.
func capsys(t *testing.T) func() captured {
	t.Helper()
	outR, outW, err := os.Pipe()
	require.NoError(t, err)
	errR, errW, err := os.Pipe()
	require.NoError(t, err)
	prevOut, prevErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	var out, errs bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&out, outR)
		_, _ = io.Copy(&errs, errR)
		close(done)
	}()
	return func() captured {
		os.Stdout, os.Stderr = prevOut, prevErr
		_ = outW.Close()
		_ = errW.Close()
		<-done
		_ = outR.Close()
		_ = errR.Close()
		return captured{stdout: out.String(), stderr: errs.String()}
	}
}

// runArgs runs `capsa args...` the way main does, in an empty working
// directory (no stray .env), and returns the exit code and the output.
func runArgs(t *testing.T, args ...string) (int, captured) {
	t.Helper()
	t.Chdir(t.TempDir())
	prev := os.Args
	os.Args = append([]string{"capsa"}, args...)
	t.Cleanup(func() { os.Args = prev })
	read := capsys(t)
	code := run()
	return code, read()
}

// scratch makes a scratch database for the test and names it in
// CAPSA_DATABASE_URL: what the commands of the CLI run against.
func scratch(t *testing.T) string {
	t.Helper()
	dsn := testdb.Create(t)
	t.Setenv("CAPSA_DATABASE_URL", dsn)
	return dsn
}

// loadedCLI is a cli of a scratch database with its configuration loaded,
// for the tests that call the helpers directly.
func loadedCLI(t *testing.T) *cli {
	t.Helper()
	clearSettings(t)
	scratch(t)
	c := &cli{}
	require.NoError(t, c.load("stats"))
	return c
}

// closedPort is a local address with nothing listening: a connection to it
// is refused at once.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}

// refusingDSN is a database URL on a closed local port.
func refusingDSN(t *testing.T) string {
	t.Helper()
	return "postgres://nobody:nothing@" + closedPort(t) + "/none?sslmode=disable"
}

// mustJSON decodes the JSON object a command printed on stdout.
func mustJSON(t *testing.T, out captured) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &m), "stdout: %s\nstderr: %s", out.stdout, out.stderr)
	return m
}

// capsa index rebuilds the stored full-text vectors before it looks for an
// embeddings endpoint — the backfill needs none — and then answers about the
// pending chunks as before: with no endpoint that is an error, exit 1. The
// document on stdout says what was done — the rebuild's count among it —
// before the command fails, so a script can tell the rebuild happened; the
// reason is the error, on stderr.
func TestIndexRebuildsFullTextVectorsWithoutAProvider(t *testing.T) {
	clearSettings(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	dsn := scratch(t)
	code, out := runArgs(t, "import", "--dir", smoke, "--slug", "smoke")
	require.Equal(t, 0, code, out.stderr)
	pool, err := pgxpool.New(t.Context(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	// What an upgrade leaves: the vectors without their record of a shape.
	ct, err := pool.Exec(t.Context(), `UPDATE memory_chunks SET tsv_version = 0`)
	require.NoError(t, err)
	n := int(ct.RowsAffected())
	require.Positive(t, n)

	code, out = runArgs(t, "index")
	assert.Equal(t, 1, code, "no embeddings endpoint: index says so and exits 1")
	assert.Contains(t, out.stderr, fmt.Sprintf("rebuilt the full-text vectors of %d chunks", n))
	assert.Contains(t, out.stderr, "no embeddings endpoint configured")
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, n, got["rebuilt"], "the document says the rebuild happened, and how many")
	assert.EqualValues(t, 0, got["embedded"], "and that nothing was embedded")
	assert.NotContains(t, out.stdout, "no embeddings endpoint", "the reason is the error, on stderr")
	var due int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM memory_chunks WHERE tsv_version <> 1 OR tsv_config IS DISTINCT FROM 'simple'`).Scan(&due))
	assert.Zero(t, due, "nothing is left to rebuild")

	// Nothing due: the same document, with a rebuild of zero.
	code, out = runArgs(t, "index")
	assert.Equal(t, 1, code)
	assert.NotContains(t, out.stderr, "rebuilt", "nothing due, nothing said")
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["rebuilt"])
	assert.EqualValues(t, 0, got["embedded"])
}

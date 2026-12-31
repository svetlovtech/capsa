package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// settings: a test that does not set one wants it unset, so the shell's own value must not leak in.
var settings = []string{
	"ENV_FILE", "READINESS_ADDR",
	envDatabaseURL, envDatabases, "CAPSA_DATABASE_PER_BASE", "CAPSA_ADMIN_LOGIN", "CAPSA_ADMIN_PASSWORD", envHTTPAddr, envLogLevel, envLogFormat, "CAPSA_TRUSTED_PROXIES",
	"CAPSA_EMBEDDINGS_BASE_URL", envEmbeddingsAPIKey, envEmbeddingsModel, "CAPSA_EMBEDDINGS_DIM", "CAPSA_EMBEDDINGS_RECIPE",
	"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "CAPSA_EMBEDDINGS_DOC_PREFIX", "CAPSA_EMBEDDINGS_INPUT_TYPE", "CAPSA_EMBEDDINGS_DATA_COLLECTION", "CAPSA_EMBEDDINGS_FALLBACK_URL", "CAPSA_EMBEDDINGS_FALLBACK_API_KEY",
	"CAPSA_EMBEDDINGS_TIMEOUT_SECONDS", "CAPSA_EMBEDDINGS_USD_PER_MTOK", "CAPSA_INDEX_BUILD_MEM",
	"CAPSA_INDEX_INTERVAL_SECONDS", "CAPSA_TASK_LEASE_SECONDS", "CAPSA_TRASH_DAYS", "CAPSA_QUERYLOG_RETENTION_DAYS", "CAPSA_JOURNAL_RETENTION_DAYS", "CAPSA_VERSIONS_KEEP", "CAPSA_FTS_NORM", "CAPSA_FTS_K1", "CAPSA_FTS_B", "CAPSA_VECTOR_HALF", "CAPSA_FILE_MAX_MB", "CAPSA_TEXT_PDF_COMMAND", "CAPSA_FETCH_ALLOW", "CAPSA_FILE_ROOTS", "CAPSA_FILES_DIR", "CAPSA_S3_BUCKET", "CAPSA_S3_ENDPOINT", "CAPSA_S3_REGION", "CAPSA_S3_ACCESS_KEY_ID", "CAPSA_S3_SECRET_ACCESS_KEY",
	"CAPSA_RERANK_BASE_URL", envRerankAPIKey, "CAPSA_RERANK_MODEL", "CAPSA_RERANK_API",
	"CAPSA_RERANK_CANDIDATES", "CAPSA_RERANK_MIN_SCORE", "CAPSA_RERANK_USD_PER_MTOK", "CAPSA_CONNECTION_PAGE",
	"CAPSA_RERANK_WORDS", "CAPSA_RERANK_VECTOR", "CAPSA_RERANK_CACHE_MIN", "CAPSA_RERANK_TIMEOUT_SECONDS", "CAPSA_UPDATE_CHECK",
	envInstructionsFile, envWarmQueriesFile, "CAPSA_MCP_MAX_RESULT_BYTES", "CAPSA_MCP_UNCHANGED_MIN", envTools, envPlugins, tokenEnv, serverEnv, "CAPSA_SERVERS_FILE",
}

// clearSettings unsets every setting for the test and restores the environment afterwards.
func clearSettings(t *testing.T) {
	t.Helper()
	for _, k := range slices.Clone(settings) {
		t.Setenv(k, "") // registers the restore to whatever the variable was
		require.NoError(t, os.Unsetenv(k))
	}
}

// TestClearSettingsNamesEverySetting: a setting the configuration reads and the
// list leaves out leaks from the shell into every test that does not name it.
func TestClearSettingsNamesEverySetting(t *testing.T) {
	for _, s := range configSettings {
		assert.Contains(t, settings, s.name, "%s is unset for no test that does not name it", s.name)
	}
}

// captured is what a command printed, on stdout and on stderr.
type captured struct {
	stdout, stderr string
}

// capsys replaces stdout and stderr with pipes; the function it returns restores them and gives what was written.
func capsys(t *testing.T) func() captured {
	t.Helper()
	outR, outW, err := os.Pipe()
	require.NoError(t, err)
	errR, errW, err := os.Pipe()
	require.NoError(t, err)
	prevOut, prevErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	var out, errs bytes.Buffer
	// Both ends are read at once: a pipe holds little on some systems, and a run that prints more on one
	// end than that before it ends waits for its reader.
	var drained sync.WaitGroup
	drained.Add(2)
	go func() { defer drained.Done(); _, _ = io.Copy(&out, outR) }()
	go func() { defer drained.Done(); _, _ = io.Copy(&errs, errR) }()
	return func() captured {
		os.Stdout, os.Stderr = prevOut, prevErr
		_ = outW.Close()
		_ = errW.Close()
		drained.Wait()
		_ = outR.Close()
		_ = errR.Close()
		return captured{stdout: out.String(), stderr: errs.String()}
	}
}

// A run prints more on the standard error than a pipe holds before it ends: the end is read while the run
// stands, and the run never waits for its reader. The bound is of that wait alone: no machine needs it for
// these bytes.
func TestCapturedReadsEachEndWhileTheRunStands(t *testing.T) {
	const want = 256 << 10
	read := capsys(t)
	var written atomic.Int64
	go func() {
		for written.Load() < want {
			n, err := fmt.Fprintln(os.Stderr, "a line of the standard error, printed while the run stands")
			if err != nil {
				return
			}
			written.Add(int64(n))
		}
	}()
	require.Eventually(t, func() bool { return written.Load() >= want }, 10*time.Second, time.Millisecond,
		"the standard error is read while the run stands")
	out := read()
	assert.GreaterOrEqual(t, len(out.stderr), want)
	assert.Empty(t, out.stdout)
}

// runArgs runs `capsa args...` the way main does, in an empty working directory: no stray .env.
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

// scratch points the CLI at a database of the test's own: the store's schema applied.
func scratch(t *testing.T) string {
	t.Helper()
	st, _, dsn := teststore.StoreOnDB(t)
	_ = st
	t.Setenv(envDatabaseURL, dsn)
	return dsn
}

// loadedCLI is a cli of the harness's server with its configuration loaded, for the tests that call the helpers directly.
func loadedCLI(t *testing.T) *cli {
	t.Helper()
	clearSettings(t)
	scratch(t)
	c := &cli{}
	require.NoError(t, c.load())
	return c
}

// closedPort is a local address with nothing listening.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}

// closedServer is the store of a database that is closed: every question fails.
func closedServer(t *testing.T) store.Store {
	t.Helper()
	st, db, _ := teststore.StoreOnDB(t)
	require.NoError(t, db.Close())
	return st
}

// anotherServer is a second database of the test's own, with nothing in it.
func anotherServer(t *testing.T) string {
	t.Helper()
	return scratch(t)
}

// mustJSON decodes the JSON object a command printed on stdout.
func mustJSON(t *testing.T, out captured) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &m), "stdout: %s\nstderr: %s", out.stdout, out.stderr)
	return m
}

// `capsa index` without an embeddings endpoint exits 1 and still answers one
// document on stdout, so a script reads one answer; the reason is on stderr.
func TestIndexWithoutAProviderSaysSoAndAnswers(t *testing.T) {
	clearSettings(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	scratch(t)
	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke)
	require.Equal(t, 0, code, out.stderr)

	code, out = runArgs(t, "index")
	assert.Equal(t, 1, code, "no embeddings endpoint: index says so and exits 1")
	assert.Contains(t, out.stderr, "no embeddings endpoint configured")
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["embedded"], "nothing was embedded, and the document says so")
	assert.NotContains(t, got, "rebuilt", "nothing is rebuilt: a chunk's words are indexed from its write")
	assert.NotContains(t, out.stdout, "no embeddings endpoint", "the reason is the error, on stderr")
}

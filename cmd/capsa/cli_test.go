package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// settings: a test that does not set one wants it unset, so the shell's own value must not leak in.
var settings = []string{
	"ENV_FILE", "READINESS_ADDR",
	envHelixURL, envDatabaseURL, envHelixAPIKey, envHelixDatabases, envHTTPAddr, envLogLevel, envLogFormat,
	"CAPSA_EMBEDDINGS_BASE_URL", envEmbeddingsAPIKey, envEmbeddingsModel, "CAPSA_EMBEDDINGS_DIM",
	"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "CAPSA_EMBEDDINGS_DOC_PREFIX", "CAPSA_EMBEDDINGS_INPUT_TYPE", "CAPSA_EMBEDDINGS_DATA_COLLECTION", "CAPSA_EMBEDDINGS_FALLBACK_URL", "CAPSA_EMBEDDINGS_FALLBACK_API_KEY",
	"CAPSA_EMBEDDINGS_TIMEOUT_SECONDS", "CAPSA_EMBEDDINGS_USD_PER_MTOK",
	"CAPSA_INDEX_INTERVAL_SECONDS", "CAPSA_TASK_LEASE_SECONDS", "CAPSA_QUERYLOG_RETENTION_DAYS",
	"CAPSA_RERANK_BASE_URL", envRerankAPIKey, "CAPSA_RERANK_MODEL", "CAPSA_RERANK_API",
	"CAPSA_RERANK_CANDIDATES", "CAPSA_RERANK_MIN_SCORE", "CAPSA_RERANK_USD_PER_MTOK",
	envInstructionsFile, "CAPSA_MCP_MAX_RESULT_BYTES", envTools, tokenEnv,
}

// envDatabaseKeyPrefix: a database's key is CAPSA_HELIX_API_KEY_<NAME>.
const envDatabaseKeyPrefix = "CAPSA_HELIX_API_KEY_"

// clearSettings unsets every setting for the test and restores the environment afterwards. A database's key
// is CAPSA_HELIX_API_KEY_<NAME>: unset by its prefix, whichever is named in the shell.
func clearSettings(t *testing.T) {
	t.Helper()
	names := slices.Clone(settings)
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, envDatabaseKeyPrefix) {
			names = append(names, name)
		}
	}
	for _, k := range names {
		t.Setenv(k, "") // registers the restore to whatever the variable was
		require.NoError(t, os.Unsetenv(k))
	}
}

// A shell that carries a database's key would refuse every load of the suite: the harness unsets it under
// the key's prefix, whichever database is named.
func TestClearSettingsUnsetsADatabaseKey(t *testing.T) {
	t.Setenv(envDatabaseKeyPrefix+"WORK", "MARKER-shell-key")
	clearSettings(t)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		assert.False(t, strings.HasPrefix(name, envDatabaseKeyPrefix), "%s is left in the environment", name)
	}
	t.Setenv(envHelixURL, "http://127.0.0.1:1")
	_, err := capsa.LoadConfig("")
	require.NoError(t, err, "no key of the shell reaches a load")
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

// scratch points the CLI at the test binary's HelixDB server: an empty graph, the indexes built.
func scratch(t *testing.T) string {
	t.Helper()
	client := testdb.New(t)
	t.Setenv(envHelixURL, client.URL())
	return client.URL()
}

// loadedCLI is a cli of the harness's server with its configuration loaded, for the tests that call the helpers directly.
func loadedCLI(t *testing.T) *cli {
	t.Helper()
	clearSettings(t)
	scratch(t)
	c := &cli{}
	require.NoError(t, c.load("stats"))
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

// refusingURL is a server address on a closed local port; it may carry a password, to be masked.
func refusingURL(t *testing.T) string {
	t.Helper()
	return "http://nobody:nothing@" + closedPort(t)
}

// closedServer is a client of a server nothing runs: a request to it is refused at once.
func closedServer(t *testing.T) *helixdb.Client {
	t.Helper()
	c, err := helixdb.New("http://" + closedPort(t))
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// anotherServer is a second server of the test's own, with an empty graph.
func anotherServer(t *testing.T) string {
	t.Helper()
	client := testdb.Another(t)
	t.Setenv(envHelixURL, client.URL())
	return client.URL()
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

package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/testdb"
)

func TestCLILoad(t *testing.T) {
	clearSettings(t)
	c := &cli{}
	err := c.load("stats")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "configuration: CAPSA_HELIX_URL")

	t.Setenv(envHelixURL, "http://u:p@db:6969")
	t.Setenv(envLogLevel, "debug")
	require.NoError(t, c.load("stats"))
	assert.Equal(t, "debug", c.cfg.LogLevel)
	assert.Equal(t, addrLoopback8116, c.cfg.HTTPAddr, "the defaults are the configuration's")
	assert.Equal(t, "http://u:p@db:6969", c.cfg.HelixURL)

	// ENV_FILE names the file, and the file wins over the environment.
	env := filepath.Join(t.TempDir(), "capsa.env")
	require.NoError(t, os.WriteFile(env, []byte("CAPSA_LOG_LEVEL=warn\nCAPSA_HELIX_URL=http://from-file@db:6969\n"), 0o600))
	t.Setenv("ENV_FILE", env)
	t.Setenv(envLogLevel, "debug")
	require.NoError(t, c.load("stats"))
	assert.Equal(t, "warn", c.cfg.LogLevel, "the file wins")
	assert.Equal(t, "http://from-file@db:6969", c.cfg.HelixURL)

	require.NoError(t, os.WriteFile(env, []byte("CAPSA_LOG_LEVEL\n"), 0o600))
	err = c.load("stats")
	require.Error(t, err, "a line that is not KEY=VALUE")
	assert.Contains(t, err.Error(), "env file")
	t.Setenv("ENV_FILE", "")
}

func TestCLIService(t *testing.T) {
	loaded := loadedCLI(t)
	svc, err := loaded.service()
	require.NoError(t, err)
	require.NotNil(t, loaded.client)
	st, err := svc.Stats(t.Context())
	require.NoError(t, err, "the service runs against the schema's indexes")
	assert.Empty(t, st.Bundles)

	again, err := loaded.service()
	require.NoError(t, err)
	assert.Same(t, svc, again, "the service is opened once per process")
	loaded.close()
	loaded.close() // twice is fine
	same, err := loaded.service()
	require.NoError(t, err)
	assert.Same(t, svc, same, "and stays the one that was opened")

	quiet := slog.New(slog.DiscardHandler)
	t.Run("the server does not answer", func(t *testing.T) {
		c := &cli{cfg: capsa.Config{HelixURL: refusingURL(t)}, logger: quiet}
		_, err := c.service()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "configuration:", "the indexes are the first question, and the refusal is the doctor's own words")
		assert.Contains(t, err.Error(), "connection refused")
		assert.Nil(t, c.client)
	})
	t.Run("the embeddings configuration", func(t *testing.T) {
		c := &cli{cfg: capsa.Config{HelixURL: loaded.cfg.HelixURL, EmbeddingsBaseURL: "http://127.0.0.1:11434/v1"}, logger: quiet}
		_, err := c.service()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "embeddings configuration: embeddings provider:")
	})
}

// Every command of the root is listed once, and the help prints each once:
// `capsa --help` listed `lint`, `mcp` and `config` twice (the acceptance
// test of 2026-12-06) — the three were added to the root on two lines.
func TestRootListsEachCommandOnce(t *testing.T) {
	clearSettings(t)
	seen := map[string]bool{}
	for _, c := range newRootCmd().Commands() {
		assert.False(t, seen[c.Name()], "the command %q is added to the root twice", c.Name())
		seen[c.Name()] = true
	}
	for _, name := range []string{cmdLint, cmdMCP, cmdConfig, cmdUser, cmdEval} {
		assert.True(t, seen[name], "%s is a command of the root", name)
	}

	code, out := runArgs(t, "--help")
	require.Equal(t, exitOK, code, out.stderr)
	for _, name := range []string{cmdLint, cmdMCP, cmdConfig, cmdUser} {
		var printed int
		for line := range strings.SplitSeq(out.stdout, "\n") {
			if fields := strings.Fields(line); len(fields) > 1 && fields[0] == name {
				printed++
			}
		}
		assert.Equal(t, 1, printed, "%s is printed %d times in the help:\n%s", name, printed, out.stdout)
	}
}

func TestSplit(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"a comma-separated list", "read, write", []string{scopeRead, "write"}},
		{"one value with space around it", " read ", []string{scopeRead}},
		{"an empty list", "", nil},
		{"only separators", " , ,", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, split(tt.in))
		})
	}
}

func TestPrintJSON(t *testing.T) {
	// The document is pinned byte for byte: the indent, the order of the
	// keys and the newline the encoder ends with are the CLI's contract,
	// so the comparison is assert.Equal on the exact string, not JSONEq.
	// The string is written in pieces: encoded-compare folds a single
	// literal and would ask for JSONEq, which cannot pin the last newline.
	want := "{\n" +
		"  \"n\": 2,\n" +
		"  \"slug\": \"ops\"\n" +
		"}\n"
	read := capsys(t)
	printJSON(map[string]any{"slug": "ops", "n": 2})
	assert.Equal(t, want, read().stdout, "indented, one line per key")

	// A value JSON cannot hold is dropped, not panicked on: the output is
	// best effort, the exit code is the contract.
	read = capsys(t)
	printJSON(make(chan int))
	assert.Empty(t, read().stdout)
}

// The CLI's service is built from the loaded configuration, as the server's
// is (capsa.Config.NewService): `capsa mcp` searches with the configured
// reranker and claims with the configured lease. wire used to build it with
// an empty service.Config — no reranker, the default lease — so the stdio
// server answered differently from `serve`.
func TestCLIWireCarriesTheServiceSettings(t *testing.T) {
	clearSettings(t)
	cfg := capsa.Config{
		HelixURL:         testdb.New(t).URL(),
		RerankBaseURL:    "http://127.0.0.1:8099/v1",
		RerankModel:      "reranker-x",
		RerankCandidates: 17,
		RerankMinScore:   0.25,
		TaskLease:        17 * time.Second,
	}
	c := &cli{cfg: cfg, logger: slog.New(slog.DiscardHandler)}
	svc, err := c.service()
	require.NoError(t, err)
	got := svc.Config()
	rr, err := rerank.New(&rerank.Config{BaseURL: cfg.RerankBaseURL, Model: cfg.RerankModel, API: rerank.API(cfg.RerankAPI)})
	require.NoError(t, err)
	assert.Equal(t, rr.Name(), svc.RerankerName(), "the configured reranker, where there was none")
	assert.Equal(t, 17, got.RerankCandidates)
	assert.InDelta(t, 0.25, got.RerankMinScore, 1e-6)
	assert.Equal(t, 17*time.Second, got.TaskLease, "the configured lease, where the default was")
	// The server's construction, from the same settings, gives the same.
	other, err := cfg.NewService(nil, nil, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	assert.Equal(t, serviceSettings(got), serviceSettings(other.Config()), "one construction for both doors")
	assert.Equal(t, svc.RerankerName(), other.RerankerName())
}

// serviceSettings is a service configuration without its reranker, which is
// a client and never equal to another client: what is compared here.
func serviceSettings(c service.Config) string {
	return fmt.Sprintf("limits %d/%d, candidates %d, floor %.4f, lease %s", c.MaxLimit, c.DefaultLimit, c.RerankCandidates, c.RerankMinScore, c.TaskLease)
}

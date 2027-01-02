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
	"github.com/svetlovtech/capsa/internal/store/postgres"
)

func TestCLILoad(t *testing.T) {
	clearSettings(t)
	c := &cli{}
	err := c.load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "configuration: CAPSA_DATABASE_URL")

	t.Setenv(envDatabaseURL, "postgres://u:p@db:5432/capsa")
	t.Setenv(envLogLevel, "debug")
	require.NoError(t, c.load())
	assert.Equal(t, "debug", c.cfg.LogLevel)
	assert.Equal(t, addrLoopback8116, c.cfg.HTTPAddr, "the defaults are the configuration's")
	assert.Equal(t, "postgres://u:p@db:5432/capsa", c.cfg.DatabaseURL)

	// ENV_FILE names the file, and the file wins over the environment.
	env := filepath.Join(t.TempDir(), "capsa.env")
	require.NoError(t, os.WriteFile(env, []byte("CAPSA_LOG_LEVEL=warn\nCAPSA_DATABASE_URL=postgres://from-file@db:5432/capsa\n"), 0o600))
	t.Setenv("ENV_FILE", env)
	t.Setenv(envLogLevel, "debug")
	require.NoError(t, c.load())
	assert.Equal(t, "warn", c.cfg.LogLevel, "the file wins")
	assert.Equal(t, "postgres://from-file@db:5432/capsa", c.cfg.DatabaseURL)
	assert.Equal(t, capsa.EnvFile{Path: env, Rule: capsa.EnvNamed}, c.envFile, "the file read, and its rule")

	require.NoError(t, os.WriteFile(env, []byte("CAPSA_LOG_LEVEL\n"), 0o600))
	err = c.load()
	require.Error(t, err, "a line that is not KEY=VALUE")
	assert.Contains(t, err.Error(), "env file")
	t.Setenv("ENV_FILE", "")

	// No file anywhere: the environment alone, and no file is named. A home's file that stands is read,
	// and the environment wins over it.
	t.Chdir(t.TempDir())
	require.NoError(t, c.load())
	assert.Equal(t, capsa.EnvFile{Rule: capsa.EnvNone}, c.envFile)
	require.NoError(t, os.Unsetenv(envLogLevel)) // what the environment does not hold
	home := homeWithEnvFile(t, "CAPSA_DATABASE_URL=postgres://home-file@db:5432/capsa\nCAPSA_LOG_LEVEL=error\n")
	require.NoError(t, c.load())
	assert.Equal(t, "error", c.cfg.LogLevel, "what the environment does not hold comes from the home's file")
	assert.Equal(t, "postgres://from-file@db:5432/capsa", c.cfg.DatabaseURL, "the environment's value — the earlier file's — wins over the home's file")
	assert.Equal(t, capsa.EnvFile{Path: home, Rule: capsa.EnvHome}, c.envFile)
}

func TestCLIService(t *testing.T) {
	loaded := loadedCLI(t)
	svc, err := loaded.service()
	require.NoError(t, err)
	require.NotNil(t, svc)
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
		c := &cli{cfg: capsa.Config{DatabaseURL: "postgres://nobody@127.0.0.1:1/capsa"}, logger: quiet}
		_, err := c.service()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "open the database: CAPSA_DATABASE_URL:", "the door names the setting")
		assert.Contains(t, err.Error(), "does not answer", "the refusal is the door's own words, the server's message none")
		assert.Nil(t, c.svc)
	})
	t.Run("the embeddings configuration", func(t *testing.T) {
		c := &cli{cfg: capsa.Config{DatabaseURL: loaded.cfg.DatabaseURL, EmbeddingsBaseURL: "http://127.0.0.1:11434/v1"}, logger: quiet}
		_, err := c.service()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "embeddings configuration: embeddings provider:")
	})
}

// The CLI's one door to a database is the configuration's: beside the store it answers what the start read and
// how the ledger is read, and its error is the door's own — under the setting's name, with neither the CLI's
// wording nor an address in it.
func TestCLIOpenStore(t *testing.T) {
	loaded := loadedCLI(t)
	c := &cli{logger: slog.New(slog.DiscardHandler)}
	st, facts, read, err := c.openStore(t.Context(), &loaded.cfg)
	require.NoError(t, err)
	require.NotNil(t, st)
	t.Cleanup(func() { _ = st.Close() })
	require.NoError(t, st.Ping(t.Context()), "the store answers")
	assert.NotEmpty(t, facts.Version, "what the start read of the database stands beside the store")
	require.NotNil(t, read, "and how its ledger is read")
	applied, _, err := read(t.Context())
	require.NoError(t, err)
	assert.NotEmpty(t, applied, "the ledger of a database at the schema")

	t.Run("the server does not answer", func(t *testing.T) {
		closed := &cli{cfg: capsa.Config{DatabaseURL: "postgres://nobody@127.0.0.1:1/capsa"}, logger: slog.New(slog.DiscardHandler)}
		st, _, _, err := closed.openStore(t.Context(), &closed.cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CAPSA_DATABASE_URL", "the door names the setting")
		assert.Contains(t, err.Error(), "does not answer", "the door's own words, the server's message none")
		assert.NotContains(t, err.Error(), "open the database", "the CLI's wording is the caller's, never the door's")
		assert.NotContains(t, err.Error(), "127.0.0.1", "no address is in it")
		assert.Nil(t, st)
	})
	t.Run("no database is named", func(t *testing.T) {
		none := &cli{logger: slog.New(slog.DiscardHandler)}
		st, _, _, err := none.openStore(t.Context(), &none.cfg)
		require.ErrorIs(t, err, postgres.ErrNotURL, "the door's refusal, before anything is sent")
		assert.Contains(t, err.Error(), "CAPSA_DATABASE_URL")
		assert.Nil(t, st)
	})
}

// Every command of the root is listed once, and the help prints each once.
func TestRootListsEachCommandOnce(t *testing.T) {
	clearSettings(t)
	seen := map[string]bool{}
	root, _ := newRootCmd()
	for _, c := range root.Commands() {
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
			assert.Equal(t, tt.want, splitCommas(tt.in))
		})
	}
}

func TestPrintJSON(t *testing.T) {
	// The document is pinned byte for byte: the indent, the order of the keys and
	// the last newline are the CLI's contract. In pieces, since a single literal
	// would ask encoded-compare for JSONEq, which cannot pin that newline.
	want := "{\n" +
		"  \"n\": 2,\n" +
		"  \"slug\": \"ops\"\n" +
		"}\n"
	read := capsys(t)
	printJSON(map[string]any{"slug": "ops", "n": 2})
	assert.Equal(t, want, read().stdout, "indented, one line per key")

	// A value JSON cannot hold is dropped: the exit code is the contract.
	read = capsys(t)
	printJSON(make(chan int))
	assert.Empty(t, read().stdout)
}

// The CLI's service is built from the loaded configuration, as the server's
// is: `capsa mcp` searches with the configured reranker and claims with the configured lease.
func TestCLIWireCarriesTheServiceSettings(t *testing.T) {
	clearSettings(t)
	// A database of the test's own: the wire's questions go to a store that answers.
	cfg := capsa.Config{
		DatabaseURL:      scratch(t),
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

// serviceSettings leaves the reranker out: a client is never equal to another client.
func serviceSettings(c service.Config) string { //nolint:gocritic // hugeParam: a fixture's Config by value: the test's own copy
	return fmt.Sprintf("limits %d/%d, candidates %d, floor %.4f, lease %s", c.MaxLimit, c.DefaultLimit, c.RerankCandidates, c.RerankMinScore, c.TaskLease)
}

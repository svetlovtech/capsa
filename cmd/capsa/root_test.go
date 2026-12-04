package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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
	assert.Contains(t, err.Error(), "configuration: CAPSA_DATABASE_URL")

	t.Setenv("CAPSA_DATABASE_URL", "postgres://u:p@db:5432/capsa")
	t.Setenv("CAPSA_LOG_LEVEL", "debug")
	require.NoError(t, c.load("stats"))
	assert.Equal(t, "debug", c.cfg.LogLevel)
	assert.Equal(t, "127.0.0.1:8116", c.cfg.HTTPAddr, "the defaults are the configuration's")

	// ENV_FILE names the file, and the file wins over the environment.
	env := filepath.Join(t.TempDir(), "capsa.env")
	require.NoError(t, os.WriteFile(env, []byte("CAPSA_LOG_LEVEL=warn\nCAPSA_DATABASE_URL=postgres://from-file@db:5432/capsa\n"), 0o600))
	t.Setenv("ENV_FILE", env)
	t.Setenv("CAPSA_LOG_LEVEL", "debug")
	require.NoError(t, c.load("stats"))
	assert.Equal(t, "warn", c.cfg.LogLevel, "the file wins")
	assert.Equal(t, "postgres://from-file@db:5432/capsa", c.cfg.DatabaseURL)

	require.NoError(t, os.WriteFile(env, []byte("CAPSA_LOG_LEVEL\n"), 0o600))
	err = c.load("stats")
	require.Error(t, err, "a line that is not KEY=VALUE")
	assert.Contains(t, err.Error(), "env file")

	// A content key — in the environment, or in the env file once it is
	// read — stops every command but decrypt, with the way out.
	require.NoError(t, os.WriteFile(env, []byte("CAPSA_DATABASE_URL=postgres://from-file@db:5432/capsa\nCAPSA_LOG_LEVEL=warn\n"), 0o600))
	t.Setenv("CAPSA_CONTENT_KEY", contentKey("a key"))
	err = c.load("stats")
	require.ErrorIs(t, err, errContentKeySet)
	assert.Contains(t, err.Error(), "`capsa decrypt --yes`")
	assert.NotContains(t, err.Error(), contentKey("a key"), "the message names the variable, never the key")
	require.NoError(t, c.load("decrypt"), "the one command that reads the key")
	t.Setenv("CAPSA_CONTENT_KEY", "")
	require.NoError(t, os.WriteFile(env, []byte("CAPSA_DATABASE_URL=postgres://from-file@db:5432/capsa\nCAPSA_LOG_LEVEL=warn\nCAPSA_CONTENT_KEY_FILE=/nowhere/content.key\n"), 0o600))
	err = c.load("serve")
	require.ErrorIs(t, err, errContentKeySet, "a key named in the env file is seen like an exported one")
	require.NoError(t, c.load("decrypt"), "and the command that reads it gets as far as the key file, which is its own error to make")
	t.Setenv("ENV_FILE", "")
}

func TestCLIService(t *testing.T) {
	loaded := loadedCLI(t)
	svc, err := loaded.service()
	require.NoError(t, err)
	require.NotNil(t, loaded.pool)
	st, err := svc.Stats(t.Context())
	require.NoError(t, err, "the service runs against the migrated schema")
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
	t.Run("the database does not answer", func(t *testing.T) {
		c := &cli{cfg: capsa.Config{DatabaseURL: refusingDSN(t)}, logger: quiet}
		_, err := c.service()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "open the database:")
		assert.Nil(t, c.pool)
	})
	t.Run("the migrations fail", func(t *testing.T) {
		dsn := testdb.Create(t)
		conn, err := pgx.Connect(t.Context(), dsn)
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close(t.Context()) })
		// A ledger that is not one: the migrator cannot read it.
		_, err = conn.Exec(t.Context(), `CREATE TABLE schema_migrations (x int)`)
		require.NoError(t, err)
		c := &cli{cfg: capsa.Config{DatabaseURL: dsn}, logger: quiet}
		_, err = c.service()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "migrate the database:")
		assert.Nil(t, c.pool, "a service that could not be wired releases its pool")
		assert.Nil(t, c.svc)
	})
	t.Run("the embeddings configuration", func(t *testing.T) {
		c := &cli{cfg: capsa.Config{DatabaseURL: loaded.cfg.DatabaseURL, EmbeddingsBaseURL: "http://127.0.0.1:11434/v1"}, logger: quiet}
		_, err := c.service()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "embeddings configuration: embeddings provider:")
	})
	t.Run("the text-search configuration", func(t *testing.T) {
		// What NewRepo refuses is the database's to refuse, and the error
		// names the setting — never "the content key", which is no setting.
		c := &cli{cfg: capsa.Config{DatabaseURL: loaded.cfg.DatabaseURL, FTSConfig: "no_such_configuration"}, logger: quiet}
		_, err := c.service()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "configuration: CAPSA_FTS_CONFIG:")
		assert.Contains(t, err.Error(), "no_such_configuration")
		assert.NotContains(t, err.Error(), "content key")
		assert.Nil(t, c.pool)
	})
}

func TestSplit(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"a comma-separated list", "read, write", []string{"read", "write"}},
		{"one value with space around it", " read ", []string{"read"}},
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
	read := capsys(t)
	printJSON(map[string]any{"slug": "ops", "n": 2})
	assert.Equal(t, "{\n  \"n\": 2,\n  \"slug\": \"ops\"\n}\n", read().stdout, "indented, one line per key")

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
		DatabaseURL:      testdb.Create(t),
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

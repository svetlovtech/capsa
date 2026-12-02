package capsa

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Two distinct 32-byte keys for the sealing tests.
var (
	testContentKey  = sha256.Sum256([]byte("content key"))
	otherContentKey = sha256.Sum256([]byte("other content key"))
)

// clearEnv unsets every setting (an empty value means "set to empty" for the
// query instruction, so unset, not blank) and points ENV_FILE at nothing.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"CAPSA_DATABASE_URL", "CAPSA_HTTP_ADDR", "CAPSA_LOG_LEVEL", "CAPSA_LOG_FORMAT",
		"CAPSA_EMBEDDINGS_BASE_URL", "CAPSA_EMBEDDINGS_API_KEY", "CAPSA_EMBEDDINGS_MODEL", "CAPSA_EMBEDDINGS_DIM",
		"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "CAPSA_EMBEDDINGS_DOC_PREFIX", "CAPSA_EMBEDDINGS_INPUT_TYPE",
		"CAPSA_INDEX_INTERVAL_SECONDS", "CAPSA_TASK_LEASE_SECONDS", "CAPSA_CONTENT_KEY", "CAPSA_CONTENT_KEY_FILE",
		"CAPSA_RERANK_BASE_URL", "CAPSA_RERANK_API_KEY", "CAPSA_RERANK_MODEL", "CAPSA_RERANK_API",
		"CAPSA_RERANK_CANDIDATES", "CAPSA_RERANK_MIN_SCORE"} {
		prev, had := os.LookupEnv(k)
		require.NoError(t, os.Unsetenv(k))
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(k, prev)
				return
			}
			_ = os.Unsetenv(k)
		})
	}
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
}

func TestLoadConfigDefaultsAndOverrides(t *testing.T) {
	clearEnv(t)
	_, err := LoadConfig("")
	require.Error(t, err, "the database is the one thing capsa cannot default")
	assert.Contains(t, err.Error(), "CAPSA_DATABASE_URL")

	t.Setenv("CAPSA_DATABASE_URL", "postgres://u:p@db:5432/capsa")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:8116", cfg.HTTPAddr, "loopback unless told otherwise")
	assert.Equal(t, "info", cfg.LogLevel)
	assert.Equal(t, "text", cfg.LogFormat)
	assert.Equal(t, defaultEmbeddingsModel, cfg.EmbeddingsModel)
	assert.Equal(t, store.VectorDim, cfg.EmbeddingsDim)
	assert.Equal(t, qwenQueryInstruction, cfg.EmbeddingsQueryInstruction)
	assert.True(t, cfg.EmbeddingsInputType)
	assert.Equal(t, 2*time.Minute, cfg.IndexInterval)
	assert.Equal(t, 15*time.Minute, cfg.TaskLease)
	p, err := cfg.NewProvider()
	require.NoError(t, err)
	assert.Nil(t, p, "no base URL: no provider, full-text only")

	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "http://127.0.0.1:8080/v1") // a local endpoint: no key needed
	t.Setenv("CAPSA_EMBEDDINGS_MODEL", "intfloat/multilingual-e5-large")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "query: ")
	t.Setenv("CAPSA_EMBEDDINGS_DOC_PREFIX", "passage: ")
	t.Setenv("CAPSA_EMBEDDINGS_INPUT_TYPE", "false")
	t.Setenv("CAPSA_INDEX_INTERVAL_SECONDS", "30")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "passage: ", cfg.EmbeddingsDocPrefix)
	// An explicitly empty instruction stays empty: bge-m3 wants none.
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.EmbeddingsQueryInstruction)
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "query: ")
	assert.Equal(t, 30*time.Second, cfg.IndexInterval)
	assert.False(t, cfg.EmbeddingsInputType)
	p, err = cfg.NewProvider()
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Equal(t, "intfloat/multilingual-e5-large", p.Name())
	assert.Equal(t, store.VectorDim, p.Dim())

	for bad, msg := range map[string]string{
		"CAPSA_EMBEDDINGS_DIM=7":                  "must be 1024",
		"CAPSA_EMBEDDINGS_DIM=x":                  "must be an integer",
		"CAPSA_EMBEDDINGS_INPUT_TYPE=x":           "must be a boolean",
		"CAPSA_INDEX_INTERVAL_SECONDS=x":          "must be an integer",
		"CAPSA_TASK_LEASE_SECONDS=x":              "must be an integer",
		"CAPSA_TASK_LEASE_SECONDS=0":              "greater than 0",
		"CAPSA_TASK_LEASE_SECONDS=-60":            "greater than 0",
		"CAPSA_EMBEDDINGS_BASE_URL=tei:8080":      "http(s) URL",
		"CAPSA_LOG_LEVEL=verbose":                 "CAPSA_LOG_LEVEL",
		"CAPSA_LOG_FORMAT=yaml":                   "CAPSA_LOG_FORMAT",
		"CAPSA_EMBEDDINGS_BASE_URL=http://x/v1\n": "",
	} {
		t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
		t.Setenv("CAPSA_EMBEDDINGS_DIM", "1024")
		t.Setenv("CAPSA_EMBEDDINGS_INPUT_TYPE", "true")
		t.Setenv("CAPSA_INDEX_INTERVAL_SECONDS", "120")
		t.Setenv("CAPSA_TASK_LEASE_SECONDS", "900")
		t.Setenv("CAPSA_LOG_LEVEL", "info")
		t.Setenv("CAPSA_LOG_FORMAT", "text")
		k, v, _ := strings.Cut(bad, "=")
		v = strings.TrimSuffix(v, "\n")
		t.Setenv(k, v)
		_, err = LoadConfig("")
		if msg == "" {
			require.NoError(t, err, bad)
			continue
		}
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), msg, bad)
	}
}

// The task lease is a length: the default is 15 minutes, any positive
// number of seconds is taken, and zero or a negative one is refused — a
// lease that ends at once would hand every task to whoever asks.
func TestTaskLeaseConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv("CAPSA_DATABASE_URL", "postgres://u:p@db:5432/capsa")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 15*time.Minute, cfg.TaskLease, "the default")

	t.Setenv("CAPSA_TASK_LEASE_SECONDS", "45")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 45*time.Second, cfg.TaskLease)

	// A Config built by hand: zero is the default, a negative one is refused.
	assert.NoError(t, (&Config{DatabaseURL: "postgres://u:p@db:5432/capsa"}).Validate())
	assert.ErrorContains(t, (&Config{DatabaseURL: "postgres://u:p@db:5432/capsa", TaskLease: -time.Second}).Validate(), "greater than 0")
}

// .env.example is the template a local setup starts from. Every key it lists
// must be read by LoadConfig, and the file must load once the database is set.
func TestEnvExampleListsOnlyWhatTheServerReads(t *testing.T) {
	const path = ".env.example"
	clearEnv(t)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	keys := map[string]bool{}
	for n, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		key, _, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		switch key {
		case "CAPSA_DATABASE_URL", "CAPSA_HTTP_ADDR", "CAPSA_LOG_LEVEL", "CAPSA_LOG_FORMAT",
			"CAPSA_EMBEDDINGS_API_KEY", "CAPSA_EMBEDDINGS_BASE_URL", "CAPSA_EMBEDDINGS_MODEL",
			"CAPSA_EMBEDDINGS_DIM", "CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "CAPSA_EMBEDDINGS_DOC_PREFIX",
			"CAPSA_EMBEDDINGS_INPUT_TYPE", "CAPSA_INDEX_INTERVAL_SECONDS", "CAPSA_TASK_LEASE_SECONDS",
			"CAPSA_CONTENT_KEY", "CAPSA_CONTENT_KEY_FILE",
			"CAPSA_RERANK_BASE_URL", "CAPSA_RERANK_API_KEY", "CAPSA_RERANK_MODEL", "CAPSA_RERANK_API",
			"CAPSA_RERANK_CANDIDATES", "CAPSA_RERANK_MIN_SCORE":
			keys[key] = true
		default:
			t.Errorf("%s:%d: no code reads %s", path, n+1, key)
		}
	}
	require.True(t, keys["CAPSA_DATABASE_URL"] && keys["CAPSA_CONTENT_KEY"], "the template names the essentials")

	dir := t.TempDir()
	env := filepath.Join(dir, ".env.example")
	require.NoError(t, os.WriteFile(env, bytes.ReplaceAll(raw, []byte("CAPSA_DATABASE_URL=\n"), []byte("CAPSA_DATABASE_URL=postgres://u:p@db:5432/capsa\n")), 0o600))
	_, err = LoadConfig(env)
	require.NoError(t, err, "the template as shipped loads and validates once the database is set")
}

// Reranking is off until an endpoint is set; the request shape follows the
// host unless said otherwise; a floor is a number from 0 to 1.
func TestRerankConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv("CAPSA_DATABASE_URL", "postgres://u:p@db:5432/capsa")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	rr, err := cfg.NewReranker()
	require.NoError(t, err)
	assert.Nil(t, rr, "no endpoint: no reranker")
	assert.Equal(t, 20, cfg.RerankCandidates)

	t.Setenv("CAPSA_RERANK_BASE_URL", "https://api.voyageai.com/v1")
	_, err = LoadConfig("")
	require.Error(t, err, "voyage needs a model")
	t.Setenv("CAPSA_RERANK_MODEL", "rerank-3-lite")
	t.Setenv("CAPSA_RERANK_API_KEY", "vk")
	t.Setenv("CAPSA_RERANK_CANDIDATES", "50")
	t.Setenv("CAPSA_RERANK_MIN_SCORE", "0.2")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 50, cfg.RerankCandidates)
	assert.InDelta(t, 0.2, cfg.RerankMinScore, 1e-6)
	rr, err = cfg.NewReranker()
	require.NoError(t, err)
	require.NotNil(t, rr)
	assert.Equal(t, "rerank:rerank-3-lite", rr.Name())

	for bad, msg := range map[string]string{"CAPSA_RERANK_API=nope": "unknown rerank API", "CAPSA_RERANK_MIN_SCORE=1.5": "0 to 1",
		"CAPSA_RERANK_CANDIDATES=x": "integer", "CAPSA_RERANK_BASE_URL=ftp://x": "http(s) URL"} {
		t.Setenv("CAPSA_RERANK_API", "")
		t.Setenv("CAPSA_RERANK_MIN_SCORE", "0")
		t.Setenv("CAPSA_RERANK_CANDIDATES", "20")
		t.Setenv("CAPSA_RERANK_BASE_URL", "https://api.voyageai.com/v1")
		k, v, _ := strings.Cut(bad, "=")
		t.Setenv(k, v)
		_, err = LoadConfig("")
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), msg, bad)
	}
}

// The content key comes from the variable, or from the file when
// CAPSA_CONTENT_KEY_FILE is set — the file wins, must be private and must not
// be empty; a placeholder key is refused.
func TestContentKeyFromFileWins(t *testing.T) {
	clearEnv(t)
	t.Setenv("CAPSA_DATABASE_URL", "postgres://u:p@db:5432/capsa")
	key := base64.StdEncoding.EncodeToString(testContentKey[:])
	other := base64.StdEncoding.EncodeToString(otherContentKey[:])

	t.Setenv("CAPSA_CONTENT_KEY", key)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, key, cfg.ContentKey)

	file := filepath.Join(t.TempDir(), "content.key")
	require.NoError(t, os.WriteFile(file, []byte(other+"\n"), 0o600))
	t.Setenv("CAPSA_CONTENT_KEY_FILE", file)
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, other, cfg.ContentKey, "the file wins over the variable")

	require.NoError(t, os.WriteFile(file, []byte(other), 0o600))
	require.NoError(t, os.Chmod(file, 0o644))
	_, err = LoadConfig("")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "chmod 600")

	t.Setenv("CAPSA_CONTENT_KEY_FILE", filepath.Join(t.TempDir(), "missing.key"))
	_, err = LoadConfig("")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CAPSA_CONTENT_KEY_FILE")

	t.Setenv("CAPSA_CONTENT_KEY_FILE", file)
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	require.NoError(t, os.Chmod(file, 0o600)) // WriteFile keeps the mode of an existing file
	_, err = LoadConfig("")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is empty")

	t.Setenv("CAPSA_CONTENT_KEY_FILE", "")
	t.Setenv("CAPSA_CONTENT_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	_, err = LoadConfig("")
	require.Error(t, err, "a repeated byte is a placeholder, not a key")
	assert.Contains(t, err.Error(), "repeated byte")
}

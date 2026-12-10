package capsa

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/joho/godotenv"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

const (
	envLogFormat                = "CAPSA_LOG_FORMAT"
	envEmbeddingsBaseURL        = "CAPSA_EMBEDDINGS_BASE_URL"
	envEmbeddingsDataCollection = "CAPSA_EMBEDDINGS_DATA_COLLECTION"
	envEmbeddingsFallbackAPIKey = "CAPSA_EMBEDDINGS_FALLBACK_API_KEY"
	envEmbeddingsTimeoutSeconds = "CAPSA_EMBEDDINGS_TIMEOUT_SECONDS"
	envEmbeddingsDim            = "CAPSA_EMBEDDINGS_DIM"
	envEmbeddingsRecipe         = "CAPSA_EMBEDDINGS_RECIPE"
	envTaskLeaseSeconds         = "CAPSA_TASK_LEASE_SECONDS"
	envQueryLogRetentionDays    = "CAPSA_QUERYLOG_RETENTION_DAYS"
	envRerankBaseURL            = "CAPSA_RERANK_BASE_URL"
	envRerankAPI                = "CAPSA_RERANK_API"
	envMCPMaxResultBytes        = "CAPSA_MCP_MAX_RESULT_BYTES"

	urlLocalHelix     = "http://127.0.0.1:6969"
	urlHelixContainer = "http://db:6969"
	urlXV1            = "http://x/v1"

	providerFake         = "fake"
	tokenNope            = "nope"
	modelBGEM3           = "bge-m3"
	modelQwenEmbedding8B = "qwen/qwen3-embedding-8b"
	instructionQuery     = "query: "
	logLevelVerbose      = "verbose"
	logFormatText        = "text"
	groupMemory          = "memory"
	groupLint            = "lint"
	envTools             = "CAPSA_TOOLS"
	envLogLevel          = "CAPSA_LOG_LEVEL"
	envRerankMinScore    = "CAPSA_RERANK_MIN_SCORE"
	envRerankWords       = "CAPSA_RERANK_WORDS"
	envRerankVector      = "CAPSA_RERANK_VECTOR"

	envRerankTimeoutSeconds = "CAPSA_RERANK_TIMEOUT_SECONDS"

	envEmbeddingsUSDPerMTOK = "CAPSA_EMBEDDINGS_USD_PER_MTOK"
	envRerankUSDPerMTOK     = "CAPSA_RERANK_USD_PER_MTOK"

	envEmbeddingsFallbackURL = "CAPSA_EMBEDDINGS_FALLBACK_URL"
	hostTei                  = "tei:8080"

	msgHTTPSURL         = "http(s) URL"
	msgUnknownRerankAPI = "unknown rerank API"

	msgDimRange        = "must be from 64 to 4096"
	msgNotAnInteger    = "must be an integer"
	msgScoreRange      = "0 to 1"
	msgPrice           = "must be a number of USD per million tokens, zero or more"
	caseBaseURLNotHTTP = "a base URL that is not http(s)"
)

// settings are every variable LoadConfig reads.
var settings = []string{"CAPSA_HELIX_URL", "CAPSA_HELIX_API_KEY", envDatabaseURL, envHelixDatabases, "CAPSA_HTTP_ADDR", envLogLevel, envLogFormat,
	envEmbeddingsBaseURL, "CAPSA_EMBEDDINGS_API_KEY", "CAPSA_EMBEDDINGS_MODEL", envEmbeddingsDim,
	"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "CAPSA_EMBEDDINGS_DOC_PREFIX", "CAPSA_EMBEDDINGS_INPUT_TYPE", envEmbeddingsDataCollection,
	envEmbeddingsFallbackURL, envEmbeddingsFallbackAPIKey, envEmbeddingsTimeoutSeconds,
	envEmbeddingsRecipe, envEmbeddingsUSDPerMTOK, "CAPSA_FTS_NORM",
	"CAPSA_INDEX_INTERVAL_SECONDS", envTaskLeaseSeconds, envQueryLogRetentionDays,
	envRerankBaseURL, "CAPSA_RERANK_API_KEY", "CAPSA_RERANK_MODEL", envRerankAPI, envRerankWords, envRerankVector, envRerankTimeoutSeconds,
	"CAPSA_RERANK_CANDIDATES", envRerankMinScore, envRerankUSDPerMTOK, "CAPSA_INSTRUCTIONS_FILE", envMCPMaxResultBytes, envTools, "CAPSA_UPDATE_CHECK"}

// The release check is on until it is turned off; on and off are the only words it takes.
func TestUpdateCheckConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.UpdateCheck, "unset is on")

	t.Setenv("CAPSA_UPDATE_CHECK", "off")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.False(t, cfg.UpdateCheck)

	t.Setenv("CAPSA_UPDATE_CHECK", "on")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.UpdateCheck)

	assert.Contains(t, refusal(t, map[string]string{"CAPSA_UPDATE_CHECK": "false"}), `CAPSA_UPDATE_CHECK must be on or off, got "false"`)
}

// databaseKeysInEnv are the settings the shell carries that hold a database's key (CAPSA_HELIX_API_KEY_<NAME>),
// whichever is named.
func databaseKeysInEnv() []string {
	var names []string
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, envDatabaseKeyPrefix) {
			names = append(names, name)
		}
	}
	return names
}

// clearEnv unsets every setting (for the query instruction, empty means set to empty) and points ENV_FILE at nothing.
// A database's key is unset under its prefix: one in the shell would refuse every load of the suite.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range slices.Concat(settings, databaseKeysInEnv()) {
		t.Setenv(k, "") // registers the restore to whatever the variable was
		require.NoError(t, os.Unsetenv(k))
	}
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
}

// A shell that carries a database's key refuses every load until the table names it: the harness unsets it.
func TestClearEnvUnsetsADatabaseKey(t *testing.T) {
	t.Setenv(envDatabaseKeyPrefix+"WORK", "MARKER-shell-key")
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.Databases)
}

// withDatabase is the environment of a loadable configuration: clear, with the one setting capsa cannot default.
func withDatabase(t *testing.T) {
	t.Helper()
	clearEnv(t)
	t.Setenv("CAPSA_HELIX_URL", urlLocalHelix)
}

// refusal loads a configuration of env, on top of a loadable one, and returns the error that refused it.
func refusal(t *testing.T, env map[string]string) string {
	t.Helper()
	withDatabase(t)
	for k, v := range env {
		t.Setenv(k, v)
	}
	_, err := LoadConfig("")
	require.Error(t, err, "%v was accepted", env)
	return err.Error()
}

func TestLoadConfigDefaultsAndOverrides(t *testing.T) {
	clearEnv(t)
	_, err := LoadConfig("")
	require.Error(t, err, "the HelixDB server is the one thing capsa cannot default")
	assert.Contains(t, err.Error(), "CAPSA_HELIX_URL")

	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:8116", cfg.HTTPAddr, "loopback unless told otherwise")
	assert.Equal(t, "info", cfg.LogLevel)
	assert.Equal(t, logFormatText, cfg.LogFormat)
	assert.Equal(t, defaultEmbeddingsModel, cfg.EmbeddingsModel)
	assert.Equal(t, VectorDim, cfg.EmbeddingsDim)
	assert.Empty(t, cfg.EmbeddingsQueryInstruction, "the default model adds its own: none is sent")
	assert.True(t, cfg.EmbeddingsInputType)
	assert.Equal(t, 2*time.Minute, cfg.IndexInterval)
	assert.Equal(t, 20, cfg.RerankCandidates)
	assert.Zero(t, cfg.RerankMinScore)
	assert.Nil(t, cfg.EmbeddingsUSDPerMTok, "no price by default: the tokens stand alone")
	assert.Nil(t, cfg.RerankUSDPerMTok)
	assert.Equal(t, 15*time.Minute, cfg.TaskLease)
	assert.Equal(t, 30, cfg.QueryLogRetentionDays, "the default: the number the documents proposed")
	assert.Equal(t, embed.DefaultTimeout, cfg.EmbeddingsTimeout, "the default: 30 s a request")
	p, err := cfg.NewProvider()
	require.NoError(t, err)
	assert.Nil(t, p, "no base URL: no provider, by words only")

	t.Setenv(envEmbeddingsBaseURL, "http://127.0.0.1:8080/v1") // a local endpoint: no key needed
	t.Setenv("CAPSA_EMBEDDINGS_MODEL", "intfloat/multilingual-e5-large")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", instructionQuery)
	t.Setenv("CAPSA_EMBEDDINGS_DOC_PREFIX", "passage: ")
	t.Setenv("CAPSA_EMBEDDINGS_INPUT_TYPE", "false")
	t.Setenv(envEmbeddingsDataCollection, "deny")
	t.Setenv("CAPSA_INDEX_INTERVAL_SECONDS", "30")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "passage: ", cfg.EmbeddingsDocPrefix)
	// An explicitly empty instruction stays empty: bge-m3 wants none.
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.EmbeddingsQueryInstruction)
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", instructionQuery)
	assert.Equal(t, 30*time.Second, cfg.IndexInterval)
	assert.False(t, cfg.EmbeddingsInputType)
	assert.Equal(t, "deny", cfg.EmbeddingsDataCollection, "read as written: the provider sends it (internal/embed pins the body)")
	p, err = cfg.NewProvider()
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Equal(t, "intfloat/multilingual-e5-large", p.Name())
	assert.Equal(t, VectorDim, p.Dim())

	// Space around a value is not part of it.
	t.Setenv(envEmbeddingsBaseURL, " http://x/v1 \n")
	t.Setenv("CAPSA_EMBEDDINGS_MODEL", " m ")
	t.Setenv(envEmbeddingsDim, " 1024 ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, urlXV1, cfg.EmbeddingsBaseURL)
	assert.Equal(t, "m", cfg.EmbeddingsModel)

	// A count of zero or less is the default, not a setting.
	t.Setenv(envEmbeddingsBaseURL, "")
	t.Setenv("CAPSA_RERANK_CANDIDATES", "0")
	t.Setenv("CAPSA_INDEX_INTERVAL_SECONDS", "-5")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 20, cfg.RerankCandidates)
	assert.Equal(t, 2*time.Minute, cfg.IndexInterval)

	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"a dimension too narrow", map[string]string{envEmbeddingsDim: "63"}, msgDimRange},
		{"a dimension too wide", map[string]string{envEmbeddingsDim: "4097"}, msgDimRange},
		{"a negative dimension", map[string]string{envEmbeddingsDim: "-512"}, msgDimRange},
		{"a dimension that is not a number", map[string]string{envEmbeddingsDim: "x"}, msgNotAnInteger},
		{"an input type that is not a boolean", map[string]string{"CAPSA_EMBEDDINGS_INPUT_TYPE": "x"}, "must be a boolean"},
		{"a data collection that is not deny", map[string]string{envEmbeddingsDataCollection: "allow"}, `must be "deny" or empty`},
		{"a fallback URL that is not http(s)", map[string]string{envEmbeddingsBaseURL: urlXV1, envEmbeddingsFallbackURL: hostTei}, "CAPSA_EMBEDDINGS_FALLBACK_URL must be an http(s) URL"},
		{"a fallback key without a URL", map[string]string{envEmbeddingsBaseURL: urlXV1, envEmbeddingsFallbackAPIKey: "k"}, "CAPSA_EMBEDDINGS_FALLBACK_URL is not"},
		{"a fallback without a first endpoint", map[string]string{envEmbeddingsFallbackURL: urlXV1}, "needs a first endpoint"},
		{"a timeout that is not a number", map[string]string{envEmbeddingsTimeoutSeconds: "x"}, msgNotAnInteger},
		{"a timeout of zero", map[string]string{envEmbeddingsTimeoutSeconds: "0"}, "at least 1"},
		{"a timeout that is negative", map[string]string{envEmbeddingsTimeoutSeconds: "-30"}, "at least 1"},
		{"a timeout that cannot be a duration", map[string]string{envEmbeddingsTimeoutSeconds: "9223372037"}, "at most"},
		{"an interval that is not a number", map[string]string{"CAPSA_INDEX_INTERVAL_SECONDS": "x"}, msgNotAnInteger},
		{caseBaseURLNotHTTP, map[string]string{envEmbeddingsBaseURL: hostTei}, msgHTTPSURL},
		{"a base URL without a host", map[string]string{envEmbeddingsBaseURL: "http://"}, msgHTTPSURL},
		{"a log level that does not exist", map[string]string{envLogLevel: logLevelVerbose}, envLogLevel},
		{"a log format that does not exist", map[string]string{envLogFormat: "yaml"}, envLogFormat},
		{"a lease that is not a number", map[string]string{envTaskLeaseSeconds: "x"}, msgNotAnInteger},
		{"a lease of zero", map[string]string{envTaskLeaseSeconds: "0"}, "greater than 0"},
		{"a lease that is negative", map[string]string{envTaskLeaseSeconds: "-60"}, "greater than 0"},
		{"a retention that is not a number", map[string]string{envQueryLogRetentionDays: "x"}, msgNotAnInteger},
		{"a retention that is negative", map[string]string{envQueryLogRetentionDays: "-1"}, "CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to 3650"},
		{"a retention over ten years", map[string]string{envQueryLogRetentionDays: "3651"}, "CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to 3650"},
		{"a recipe that is neither v1 nor v2", map[string]string{envEmbeddingsRecipe: "v3"}, `CAPSA_EMBEDDINGS_RECIPE must be "v1" or "v2"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, refusal(t, tt.env), tt.want)
		})
	}
	// An API key alone is fine: the model defaults. That a key needs a model is Validate's, for a Config built by hand.
	withDatabase(t)
	t.Setenv(envEmbeddingsBaseURL, urlXV1)
	t.Setenv("CAPSA_EMBEDDINGS_API_KEY", "k")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, defaultEmbeddingsModel, cfg.EmbeddingsModel)
}

// The task lease is a length: a lease that ends at once would hand every task to whoever asks.
func TestTaskLeaseConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv("CAPSA_HELIX_URL", urlLocalHelix)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 15*time.Minute, cfg.TaskLease, "the default")

	t.Setenv(envTaskLeaseSeconds, "45")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 45*time.Second, cfg.TaskLease)

	// A Config built by hand: zero is the default, a negative one is refused.
	require.NoError(t, (&Config{HelixURL: urlLocalHelix}).Validate())
	require.ErrorContains(t, (&Config{HelixURL: urlLocalHelix, TaskLease: -time.Second}).Validate(), "greater than 0")
}

// The query log's retention is a number of days: 0 keeps every row, ten years is the most, outside is refused.
func TestQueryLogRetentionConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv("CAPSA_HELIX_URL", urlLocalHelix)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, defaultQueryLogRetentionDays, cfg.QueryLogRetentionDays, "the default")

	for _, tt := range []struct {
		env  string
		want int
	}{{"0", 0}, {"45", 45}, {"3650", maxQueryLogRetentionDays}} {
		t.Setenv(envQueryLogRetentionDays, tt.env)
		cfg, err = LoadConfig("")
		require.NoError(t, err)
		assert.Equal(t, tt.want, cfg.QueryLogRetentionDays, "CAPSA_QUERYLOG_RETENTION_DAYS=%s", tt.env)
	}
	for _, days := range []string{"-1", "3651"} {
		assert.Contains(t, refusal(t, map[string]string{envQueryLogRetentionDays: days}), "CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to 3650")
	}

	// A Config built by hand: zero keeps every row, and outside is refused.
	require.NoError(t, (&Config{HelixURL: urlLocalHelix}).Validate(), "the zero value keeps every row")
	require.NoError(t, (&Config{HelixURL: urlLocalHelix, QueryLogRetentionDays: maxQueryLogRetentionDays}).Validate())
	require.ErrorContains(t, (&Config{HelixURL: urlLocalHelix, QueryLogRetentionDays: -1}).Validate(), "CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to 3650")
	require.ErrorContains(t, (&Config{HelixURL: urlLocalHelix, QueryLogRetentionDays: maxQueryLogRetentionDays + 1}).Validate(), "CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to 3650")
}

// An embeddings request's time is a length too: zero or a negative one is refused, and both endpoints get the value.
func TestEmbeddingsTimeoutConfig(t *testing.T) {
	withDatabase(t)
	t.Setenv(envEmbeddingsBaseURL, "http://127.0.0.1:8080/v1")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, cfg.EmbeddingsTimeout, "the default")
	primary, _ := clientsOf(t, mustProvider(t, &cfg))
	assert.Equal(t, 30*time.Second, primary.Timeout(), "the client's request timeout follows the setting")

	// Both endpoints get it: the second is built from the first's configuration.
	t.Setenv(envEmbeddingsFallbackURL, "https://mirror.example/v1")
	t.Setenv(envEmbeddingsTimeoutSeconds, " 120 ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 2*time.Minute, cfg.EmbeddingsTimeout, "trimmed")
	primary, secondary := clientsOf(t, mustProvider(t, &cfg))
	assert.Equal(t, 2*time.Minute, primary.Timeout())
	assert.Equal(t, 2*time.Minute, secondary.Timeout(), "the fallback endpoint gets the same time")

	// A Config built by hand: zero is the default, a negative one is refused.
	require.NoError(t, (&Config{HelixURL: urlLocalHelix}).Validate())
	require.ErrorContains(t, (&Config{HelixURL: urlLocalHelix, EmbeddingsTimeout: -time.Second}).Validate(), "at least 1")
	handBuilt := &Config{HelixURL: urlLocalHelix, EmbeddingsBaseURL: "http://127.0.0.1:8080/v1", EmbeddingsModel: "m"}
	primary, secondary = clientsOf(t, mustProvider(t, handBuilt))
	assert.Equal(t, embed.DefaultTimeout, primary.Timeout(), "a zero is the client's default")
	assert.Nil(t, secondary)
}

// The reranker's switch is read per mode — on for the words, off for the vectors — and only while an
// endpoint is set; the bound of a call is read always, as the embeddings' is.
func TestRerankSwitchesAndTimeoutConfig(t *testing.T) {
	withDatabase(t)
	t.Setenv(envRerankBaseURL, "http://127.0.0.1:8080")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.RerankWords, "the words: on by default")
	assert.False(t, cfg.RerankVector, "the vectors: off by default")
	assert.Equal(t, rerank.DefaultTimeout, cfg.RerankTimeout, "the default")

	t.Setenv(envRerankWords, " off ")
	t.Setenv(envRerankVector, "on")
	t.Setenv(envRerankTimeoutSeconds, " 120 ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.False(t, cfg.RerankWords, "trimmed")
	assert.True(t, cfg.RerankVector)
	assert.Equal(t, 2*time.Minute, cfg.RerankTimeout)

	// An empty value is unset: a compose file passes an unset variable through as empty.
	t.Setenv(envRerankWords, "")
	t.Setenv(envRerankVector, "")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.RerankWords)
	assert.False(t, cfg.RerankVector)

	for _, tc := range []struct{ name, key, value, want string }{
		{"the words' switch that is neither", envRerankWords, "maybe", "CAPSA_RERANK_WORDS must be on or off, got \"maybe\""},
		{"the vectors' switch that is neither", envRerankVector, "1", "CAPSA_RERANK_VECTOR must be on or off, got \"1\""},
		{"a call's time of zero", envRerankTimeoutSeconds, "0", "CAPSA_RERANK_TIMEOUT_SECONDS must be at least 1, got 0"},
		{"a call's time past the bound", envRerankTimeoutSeconds, "99999999999", "CAPSA_RERANK_TIMEOUT_SECONDS must be at most"},
		{"a call's time that is not a number", envRerankTimeoutSeconds, "soon", "CAPSA_RERANK_TIMEOUT_SECONDS must be an integer, got \"soon\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envRerankWords, "")
			t.Setenv(envRerankVector, "")
			t.Setenv(envRerankTimeoutSeconds, "")
			t.Setenv(tc.key, tc.value)
			_, err := LoadConfig("")
			require.ErrorContains(t, err, tc.want)
		})
	}

	// No endpoint: the switches order nothing, so they are neither read nor refused; a call's time is
	// still a length, and is refused as the embeddings' is.
	withDatabase(t)
	t.Setenv(envRerankBaseURL, "")
	t.Setenv(envRerankWords, "maybe")
	t.Setenv(envRerankVector, "1")
	t.Setenv(envRerankTimeoutSeconds, "")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.RerankWords, "the default stands")
	assert.False(t, cfg.RerankVector)
	rr, err := cfg.NewReranker()
	require.NoError(t, err)
	assert.Nil(t, rr, "no endpoint: no reranker, whatever the switches say")
	t.Setenv(envRerankTimeoutSeconds, "0")
	_, err = LoadConfig("")
	require.ErrorContains(t, err, "CAPSA_RERANK_TIMEOUT_SECONDS must be at least 1")

	// A Config built by hand: zero is the default, a negative one is refused.
	hand := &Config{HelixURL: urlLocalHelix, RerankBaseURL: "http://127.0.0.1:8080"}
	require.NoError(t, hand.Validate())
	require.ErrorContains(t, (&Config{HelixURL: urlLocalHelix, RerankTimeout: -time.Second}).Validate(), "CAPSA_RERANK_TIMEOUT_SECONDS must be at least 1")
}

func mustProvider(t *testing.T, cfg *Config) embed.Provider {
	t.Helper()
	p, err := cfg.NewProvider()
	require.NoError(t, err)
	return p
}

// clientsOf is the client under the provider's query cache and, under a failover, the second endpoint's.
func clientsOf(t *testing.T, p embed.Provider) (primary, secondary *embed.OpenAI) {
	t.Helper()
	if cached, ok := p.(*embed.Cached); ok {
		p = cached.Inner()
	}
	if fo, ok := p.(*embed.Failover); ok {
		p, secondary = fo.Primary(), openAIOf(t, fo.Secondary())
	}
	return openAIOf(t, p), secondary
}

func openAIOf(t *testing.T, p embed.Provider) *embed.OpenAI {
	t.Helper()
	client, ok := p.(*embed.OpenAI)
	require.True(t, ok, "an *embed.OpenAI: %T", p)
	return client
}

// The MCP settings: the house's instructions come from a file, and the byte budget has a floor.
func TestMCPConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.InstructionsFile)
	assert.Equal(t, mcp.DefaultMaxResultBytes, cfg.MaxResultBytes, "the default")
	text, err := cfg.InstructionsText()
	require.NoError(t, err)
	assert.Empty(t, text, "no file: the agreement alone")

	file := filepath.Join(t.TempDir(), "instructions.md")
	require.NoError(t, os.WriteFile(file, []byte("  Search before you guess.\n"), 0o600))
	t.Setenv("CAPSA_INSTRUCTIONS_FILE", file)
	t.Setenv(envMCPMaxResultBytes, "8192")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, file, cfg.InstructionsFile)
	assert.Equal(t, 8192, cfg.MaxResultBytes)
	text, err = cfg.InstructionsText()
	require.NoError(t, err)
	assert.Equal(t, "Search before you guess.", text, "trimmed")

	// An empty file changes nothing: the agreement is sent alone.
	require.NoError(t, os.WriteFile(file, []byte(" \n"), 0o600))
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	text, err = cfg.InstructionsText()
	require.NoError(t, err)
	assert.Empty(t, text, "an empty file changes nothing")

	for name, content := range map[string]string{
		"a file over the cap": strings.Repeat("x", maxInstructionsBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
			require.ErrorContains(t, (&Config{HelixURL: urlLocalHelix, InstructionsFile: file}).Validate(), "CAPSA_INSTRUCTIONS_FILE:")
		})
	}
	require.ErrorContains(t, (&Config{HelixURL: urlLocalHelix, InstructionsFile: filepath.Join(t.TempDir(), "none")}).Validate(), "CAPSA_INSTRUCTIONS_FILE:")
	assert.NoError(t, os.WriteFile(file, []byte("ok"), 0o600))

	// A Config built by hand: zero is the default; a budget under the floor is refused at load.
	require.NoError(t, (&Config{HelixURL: urlLocalHelix}).Validate())
	require.ErrorContains(t, (&Config{HelixURL: urlLocalHelix, MaxResultBytes: 512}).Validate(), "at least 1024")
	assert.Contains(t, refusal(t, map[string]string{envMCPMaxResultBytes: "512"}), "at least 1024")
	assert.Contains(t, refusal(t, map[string]string{envMCPMaxResultBytes: "many"}), msgNotAnInteger)
}

// The tool groups: every group by default, an allow-list when one is given, memory always among them.
func TestToolGroupsConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, mcp.AllGroups, cfg.Tools, "the default is every group")

	for name, c := range map[string]struct {
		env  string
		want []string
	}{
		"one group":  {groupMemory, []string{groupMemory}},
		"padded":     {" memory , lint ", []string{groupLint, groupMemory}},
		"duplicate":  {"lint,lint", []string{groupLint, groupMemory}},
		"two groups": {"tasks,lint", []string{groupLint, groupMemory, "tasks"}},
		"all three":  {"memory,tasks,lint", []string{groupLint, groupMemory, "tasks"}},
		"empty":      {",", mcp.AllGroups},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(envTools, c.env)
			cfg, err := LoadConfig("")
			require.NoError(t, err)
			assert.Equal(t, c.want, cfg.Tools)
		})
	}
	assert.Contains(t, refusal(t, map[string]string{envTools: "memory,notes"}), `unknown tool group "notes"`)
	assert.Contains(t, refusal(t, map[string]string{envTools: "Memory"}), `unknown tool group "Memory"`)
	// A group that left — `skills`, `consolidate` — is an unknown one, and the message says it was removed.
	for _, gone := range []string{"skills", "consolidate"} {
		removed := refusal(t, map[string]string{envTools: "memory," + gone})
		assert.Contains(t, removed, `unknown tool group "`+gone+`"`)
		assert.Contains(t, removed, "removed")
	}
	// A Config built by hand: nothing is every group, an unknown one is refused.
	require.NoError(t, (&Config{HelixURL: urlLocalHelix}).Validate())
	require.ErrorContains(t, (&Config{HelixURL: urlLocalHelix, Tools: []string{groupMemory, "notes"}}).Validate(), "unknown tool group")
}

// Every key of .env.example is read by LoadConfig, and every setting is in it.
func TestEnvExampleListsOnlyWhatTheServerReads(t *testing.T) {
	const path = ".env.example"
	clearEnv(t)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	listed := map[string]bool{}
	for n, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		key, _, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		if !slices.Contains(settings, key) {
			t.Errorf("%s:%d: no code reads %s", path, n+1, key)
			continue
		}
		listed[key] = true
	}
	for _, key := range settings {
		assert.True(t, listed[key], "%s does not list %s", path, key)
	}

	dir := t.TempDir()
	env := filepath.Join(dir, ".env.example")
	require.NoError(t, os.WriteFile(env, bytes.ReplaceAll(raw, []byte("CAPSA_HELIX_URL=\n"), []byte("CAPSA_HELIX_URL=http://127.0.0.1:6969\n")), 0o600))
	_, err = LoadConfig(env)
	require.NoError(t, err, "the template as shipped loads and validates once the server is set")
}

// Reranking is off until an endpoint is set; the request shape follows the host; a floor is a number from 0 to 1.
func TestRerankConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	rr, err := cfg.NewReranker()
	require.NoError(t, err)
	assert.Nil(t, rr, "no endpoint: no reranker")

	voyage := "https://api.voyageai.com/v1"
	assert.Contains(t, refusal(t, map[string]string{envRerankBaseURL: voyage}), "rerank model is required", "voyage names its model")

	withDatabase(t)
	t.Setenv(envRerankBaseURL, voyage)
	t.Setenv("CAPSA_RERANK_MODEL", "rerank-3-lite")
	t.Setenv("CAPSA_RERANK_API_KEY", "vk")
	t.Setenv("CAPSA_RERANK_CANDIDATES", "50")
	t.Setenv(envRerankMinScore, " 0.2 ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 50, cfg.RerankCandidates)
	assert.InDelta(t, 0.2, cfg.RerankMinScore, 1e-6)
	rr, err = cfg.NewReranker()
	require.NoError(t, err)
	require.NotNil(t, rr)
	assert.Equal(t, "rerank:rerank-3-lite", rr.Name())

	withModel := map[string]string{envRerankBaseURL: voyage, "CAPSA_RERANK_MODEL": "rerank-3-lite"}
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"an API that is not one", map[string]string{envRerankAPI: tokenNope}, msgUnknownRerankAPI},
		{"a floor above 1", map[string]string{envRerankMinScore: "1.5"}, msgScoreRange},
		{"a floor below 0", map[string]string{envRerankMinScore: "-0.1"}, msgScoreRange},
		{"a floor that is not a number", map[string]string{envRerankMinScore: "half"}, msgScoreRange},
		{"a count that is not a number", map[string]string{"CAPSA_RERANK_CANDIDATES": "x"}, "integer"},
		{caseBaseURLNotHTTP, map[string]string{envRerankBaseURL: "ftp://x"}, msgHTTPSURL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := maps.Clone(withModel)
			maps.Copy(env, tt.env)
			assert.Contains(t, refusal(t, env), tt.want)
		})
	}
	t.Run("a named provider without a model", func(t *testing.T) {
		assert.Contains(t, refusal(t, map[string]string{envRerankBaseURL: voyage, envRerankAPI: "cohere"}), "rerank model is required")
	})
	t.Run("a generic endpoint needs no model", func(t *testing.T) {
		withDatabase(t)
		t.Setenv(envRerankBaseURL, "http://127.0.0.1:8080")
		cfg, err := LoadConfig("")
		require.NoError(t, err)
		rr, err := cfg.NewReranker()
		require.NoError(t, err)
		assert.Equal(t, "rerank:127.0.0.1", rr.Name(), "the host stands in for the model")
	})
}

// A price is a number of USD per million tokens, zero among them: unset names none, and NaN, an infinity, a
// negative and a word are refused at load — as a Config built by hand is by Validate.
func TestPrices(t *testing.T) {
	tests := []struct {
		name string
		key  string
		// field is where the price lives in a Config: read and written through it.
		field func(*Config) **float64
	}{
		{"embeddings", envEmbeddingsUSDPerMTOK, func(c *Config) **float64 { return &c.EmbeddingsUSDPerMTok }},
		{"rerank", envRerankUSDPerMTOK, func(c *Config) **float64 { return &c.RerankUSDPerMTok }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withDatabase(t)
			cfg, err := LoadConfig("")
			require.NoError(t, err)
			assert.Nil(t, *tt.field(&cfg), "unset: no price")

			for _, ok := range []struct {
				value string
				want  float64
			}{{"0", 0}, {" 0.02 ", 0.02}, {"1e-1", 0.1}} {
				withDatabase(t)
				t.Setenv(tt.key, ok.value)
				cfg, err := LoadConfig("")
				require.NoError(t, err, "%s=%q", tt.key, ok.value)
				require.NotNil(t, *tt.field(&cfg))
				assert.InDelta(t, ok.want, **tt.field(&cfg), 1e-9)
			}
			for _, value := range []string{"NaN", "Inf", "-1", "-0.5", "x"} {
				err := refusal(t, map[string]string{tt.key: value})
				assert.Contains(t, err, tt.key)
				assert.Contains(t, err, msgPrice)
			}

			// A Config built by hand is held to the same.
			withDatabase(t)
			cfg, err = LoadConfig("")
			require.NoError(t, err)
			negative := -1.0
			*tt.field(&cfg) = &negative
			err = cfg.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), msgPrice)
		})
	}
}

// Validate is what the server and the commands run first: a hand-built configuration needs neither the defaults nor the env file.
// An address capsa quotes in a refusal is masked, the fallback's and the reranker's as the server's is: a key
// may sit in its user info. maskMarker stands for the password in the fixture.
const maskMarker = "MARKER-what-was-sent"

func TestARefusedAddressIsQuotedMasked(t *testing.T) {
	refused := "ftp://operator:" + maskMarker + "@example.invalid/v1"

	fallback := Config{HelixURL: urlHelixContainer, EmbeddingsBaseURL: urlXV1, EmbeddingsFallbackURL: refused}
	err := fallback.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CAPSA_EMBEDDINGS_FALLBACK_URL")
	assert.NotContains(t, err.Error(), maskMarker)

	reranker := Config{HelixURL: urlHelixContainer, RerankBaseURL: refused}
	_, err = reranker.NewReranker()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CAPSA_RERANK_BASE_URL")
	assert.NotContains(t, err.Error(), maskMarker)
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string // "" for a configuration that validates
	}{
		{name: "only a server", cfg: Config{HelixURL: urlHelixContainer}},
		{name: "no server", cfg: Config{}, want: "CAPSA_HELIX_URL is required"},
		{name: "a server address that is not http(s)", cfg: Config{HelixURL: "db:6969"}, want: "CAPSA_HELIX_URL must be an http(s) URL with a host"},
		{name: "a zero dimension is the stored one", cfg: Config{HelixURL: urlHelixContainer, EmbeddingsBaseURL: "http://x", EmbeddingsModel: "m"}},
		{name: "the narrowest dimension", cfg: Config{HelixURL: urlHelixContainer, EmbeddingsDim: 64}},
		{name: "the widest dimension", cfg: Config{HelixURL: urlHelixContainer, EmbeddingsDim: 4096}},
		{name: "a dimension under the range", cfg: Config{HelixURL: urlHelixContainer, EmbeddingsDim: 7}, want: "CAPSA_EMBEDDINGS_DIM must be from 64 to 4096"},
		{name: "a dimension over the range", cfg: Config{HelixURL: urlHelixContainer, EmbeddingsDim: 4097}, want: "CAPSA_EMBEDDINGS_DIM must be from 64 to 4096"},
		{name: caseBaseURLNotHTTP, cfg: Config{HelixURL: urlHelixContainer, EmbeddingsBaseURL: hostTei}, want: msgHTTPSURL},
		{name: "an API key without a model", cfg: Config{HelixURL: urlHelixContainer, EmbeddingsBaseURL: "http://x", EmbeddingsAPIKey: "k"}, want: "CAPSA_EMBEDDINGS_MODEL is required"},
		{name: "an unknown rerank API", cfg: Config{HelixURL: urlHelixContainer, RerankBaseURL: "https://x", RerankAPI: tokenNope}, want: msgUnknownRerankAPI},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if tt.want == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestNewLogger(t *testing.T) {
	tests := []struct {
		name, level, format string
		want                slog.Level
		json                bool
	}{
		{"debug as json", "debug", "json", slog.LevelDebug, true},
		{"warn as text", "warn", logFormatText, slog.LevelWarn, false},
		{"error", "error", logFormatText, slog.LevelError, false},
		{"empty is info", "", "", slog.LevelInfo, false},
		{"a level that does not exist is info", logLevelVerbose, logFormatText, slog.LevelInfo, false},
		{"json with a level that does not exist", logLevelVerbose, "json", slog.LevelInfo, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := (&Config{LogLevel: tt.level, LogFormat: tt.format}).NewLogger()
			_, isJSON := logger.Handler().(*slog.JSONHandler)
			assert.Equal(t, tt.json, isJSON, "the format picks the handler")
			assert.Equal(t, tt.want, lowestLevel(logger), "the level the handler answers at")
		})
	}
}

// lowestLevel is the lowest level the logger's handler is enabled at.
func lowestLevel(logger *slog.Logger) slog.Level {
	for _, l := range []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
		if logger.Handler().Enabled(context.Background(), l) {
			return l
		}
	}
	return slog.LevelError + 1
}

// NewProvider builds the configured provider or nothing; NewRepo a repository that takes no key from any setting.
func TestConstructors(t *testing.T) {
	cfg := &Config{HelixURL: urlLocalHelix}
	p, err := cfg.NewProvider()
	require.NoError(t, err)
	assert.Nil(t, p)

	cfg.EmbeddingsBaseURL, cfg.EmbeddingsModel = "http://127.0.0.1:8080/v1", modelBGEM3
	p, err = cfg.NewProvider()
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Equal(t, modelBGEM3, p.Name())
	assert.Equal(t, VectorDim, p.Dim(), "a zero dimension is the stored one")
	cfg.EmbeddingsDim = 512
	p, err = cfg.NewProvider()
	require.NoError(t, err)
	assert.Equal(t, 512, p.Dim(), "unless it is set: the width is the configured model's")
	assert.Equal(t, uint(512), cfg.VectorWidth(), "and the vector indexes are built at it")
	cfg.EmbeddingsBaseURL = ""
	assert.Zero(t, cfg.VectorWidth(), "without a provider no vector index is built, whatever the setting says")

	// A nil client keeps the hand-built configuration's meaning: no index is asked
	// of any server, and the repository comes back over it.
	repo, err := cfg.NewRepo(t.Context(), nil)
	require.NoError(t, err)
	assert.NotNil(t, repo)
}

// The query instruction follows the model when the setting is left to capsa:
// a Qwen3 embedding model takes Qwen's, any other none. An explicit value wins.
func TestQueryInstructionFollowsTheModel(t *testing.T) {
	for name, tc := range map[string]struct {
		model       string
		instruction string
		explicit    bool
		want        string
	}{
		"the default model":                 {model: "", want: ""},
		"the former default":                {model: modelQwenEmbedding8B, want: qwenQueryInstruction},
		"a Qwen3 embedding model":           {model: "qwen/qwen3-embedding-4b", want: qwenQueryInstruction},
		"a Qwen3 embedding model, any case": {model: "Qwen/Qwen3-Embedding-4B", want: qwenQueryInstruction},
		"a Qwen3 embedding model on Ollama": {model: "qwen3-embedding:0.6b", want: qwenQueryInstruction},
		modelBGEM3:                          {model: modelBGEM3, want: ""},
		"e5":                                {model: "intfloat/multilingual-e5-large", want: ""},
		"OpenAI":                            {model: "text-embedding-3-small", want: ""},
		"an unknown model":                  {model: "some/model-capsa-never-heard-of", want: ""},
		// An explicit value is taken as written: its last space is part of it (e5's prefix is `query: `).
		"bge-m3 with an explicit value":          {model: modelBGEM3, instruction: instructionQuery, explicit: true, want: instructionQuery},
		"the former default's text, set by hand": {model: modelQwenEmbedding8B, instruction: qwenQueryInstruction, explicit: true, want: qwenQueryInstruction},
		"only a line break at its ends":          {model: modelBGEM3, instruction: "\r\nquery: \n", explicit: true, want: instructionQuery},
		"Qwen with an explicitly empty one":      {model: modelQwenEmbedding8B, explicit: true, want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			withDatabase(t)
			if tc.model != "" {
				t.Setenv("CAPSA_EMBEDDINGS_MODEL", tc.model)
			}
			if tc.explicit {
				t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", tc.instruction)
			}
			cfg, err := LoadConfig("")
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.EmbeddingsQueryInstruction)
		})
	}
}

// The provider the configuration builds caches queries, and names the wrapped provider's model.
func TestNewProviderCachesQueries(t *testing.T) {
	clearEnv(t)
	t.Setenv("CAPSA_HELIX_URL", urlLocalHelix)
	t.Setenv(envEmbeddingsBaseURL, "http://127.0.0.1:8080/v1")
	t.Setenv("CAPSA_EMBEDDINGS_MODEL", "intfloat/multilingual-e5-large")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	p, err := cfg.NewProvider()
	require.NoError(t, err)
	cached, ok := p.(*embed.Cached)
	require.True(t, ok, "a *embed.Cached: %T", p)
	assert.Equal(t, "intfloat/multilingual-e5-large", cached.Name(), "the wrapped provider's model")
	assert.Equal(t, embed.DefaultQueryCacheEntries, 4096, "4,096 vectors in fp16: 8 MB")
}

// The fallback endpoint is built into the provider as the one more try: the
// same model and flags, its own key, a single attempt. Without the setting, nothing changes.
func TestEmbeddingsFallback(t *testing.T) {
	clearEnv(t)
	t.Setenv("CAPSA_HELIX_URL", urlLocalHelix)
	t.Setenv(envEmbeddingsBaseURL, "http://127.0.0.1:8080/v1")
	t.Setenv("CAPSA_EMBEDDINGS_API_KEY", "primary-key")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	p, err := cfg.NewProvider()
	require.NoError(t, err)
	assert.Nil(t, failoverUnder(p), "no fallback configured: today's provider")
	assert.NotNil(t, p.(*embed.Cached), "under the query cache")

	t.Setenv(envEmbeddingsFallbackURL, " https://mirror.example/v1 ")
	t.Setenv(envEmbeddingsFallbackAPIKey, "mirror-key")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "https://mirror.example/v1", cfg.EmbeddingsFallbackURL, "trimmed")
	assert.Equal(t, "mirror-key", cfg.EmbeddingsFallbackAPIKey)
	p, err = cfg.NewProvider()
	require.NoError(t, err)
	fo := failoverUnder(p)
	require.NotNil(t, fo, "the fallback sits under the query cache")
	assert.Equal(t, "mirror.example", fo.Host, "named by host: an identifier")
	assert.Equal(t, defaultEmbeddingsModel, p.Name(), "the primary's model, the only one sent anywhere")

	// A fallback with no first endpoint is refused.
	t.Setenv(envEmbeddingsBaseURL, "")
	_, err = LoadConfig("")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "needs a first endpoint")
}

// failoverUnder is the failover under a provider built by NewProvider, if there is one.
func failoverUnder(p embed.Provider) *embed.Failover {
	if cached, ok := p.(*embed.Cached); ok {
		p = cached.Inner()
	}
	fo, _ := p.(*embed.Failover)
	return fo
}

// .env.example's query instruction means what the built-in default does:
// godotenv turns a written backslash-n into a newline only inside quotes, so the template's line is quoted.
func TestEnvExampleQueryInstructionMeansTheDefault(t *testing.T) {
	clearEnv(t)
	raw, err := os.ReadFile(".env.example")
	require.NoError(t, err)
	values, err := godotenv.Parse(bytes.NewReader(raw))
	require.NoError(t, err)
	got := values["CAPSA_EMBEDDINGS_QUERY_INSTRUCTION"]
	assert.Empty(t, got, "the default model takes no instruction: the template's value is empty")
	assert.Equal(t, queryInstructionOf(defaultEmbeddingsModel), got, "the template's value is the default, byte for byte")
	// Through the loader: the template loads with no instruction, the default model's own.
	assert.Contains(t, string(raw), `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION="Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery: "`, "the instruction a Qwen3 model needs is in the template, for a user who sets that model")
	env := filepath.Join(t.TempDir(), ".env.template")
	require.NoError(t, os.WriteFile(env, raw, 0o600))
	cfg, err := LoadConfig(env)
	require.NoError(t, err)
	assert.Empty(t, cfg.EmbeddingsQueryInstruction, "with the default model, no instruction")
	assert.Equal(t, "perplexity/pplx-embed-v2-context-0.6b", cfg.EmbeddingsModel, "the template names the default model")
	assert.Equal(t, 1024, cfg.EmbeddingsDim, "at its own width")
}

// The defaults of an unset configuration, each pinned: the model, its own width, the input_type field, and no instruction and no prefix.
func TestTheDefaultModelIsPplxEmbedV2(t *testing.T) {
	clearEnv(t)
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "perplexity/pplx-embed-v2-context-0.6b", cfg.EmbeddingsModel)
	assert.Equal(t, 1024, cfg.EmbeddingsDim, "the model's own width, the width its row was measured at")
	// Without a provider there is no width: the vector indexes are built once one is set.
	assert.Equal(t, uint(0), cfg.VectorWidth(), "no provider, no width")
	assert.Equal(t, store.FirstVectorDim, VectorDim, "the shipped width is the first one: the bare identities stay valid")
	assert.True(t, cfg.EmbeddingsInputType, "input_type query/document on every request: the measured row ran with it")
	assert.Empty(t, cfg.EmbeddingsQueryInstruction, "no instruction: the model adds its own")
	assert.Empty(t, cfg.EmbeddingsDocPrefix, "no prefix: the model adds its own")
	assert.Equal(t, "perplexity/pplx-embed-v2-context-0.6b@v2", cfg.VectorIdentity())

	cfg.EmbeddingsBaseURL, cfg.EmbeddingsAPIKey = "https://openrouter.ai/api/v1", "k"
	p, err := cfg.NewProvider()
	require.NoError(t, err)
	assert.Equal(t, 1024, p.Dim(), "the provider is asked for the model's own width")
	assert.Equal(t, 1024, int(cfg.VectorWidth()), "and the vector indexes are built at it")
}

// A graph 512 wide is refused at its start under the defaults that follow: the
// index exists with another definition. Under the two variables it names, the same graph opens.
func TestAGraphOfTheFormerDefaultIsRefusedAndNamesTheWayOut(t *testing.T) {
	client := testdb.New(t)
	for _, vix := range helixdb.VectorIndexes(VectorDim) {
		require.NoError(t, client.Drop(t.Context(), vix))
	}
	t.Cleanup(func() {
		// The shipped width back for the next test: best effort, on a context of the cleanup's own.
		ctx := context.Background()
		for _, vix := range helixdb.VectorIndexes(512) {
			_ = client.Drop(ctx, vix)
		}
	})

	// The graph as the former default built it: 512 wide.
	former := &Config{HelixURL: client.URL(), EmbeddingsModel: modelQwenEmbedding8B, EmbeddingsDim: 512, EmbeddingsBaseURL: urlXV1}
	_, err := former.NewRepo(t.Context(), client)
	require.NoError(t, err)

	// The new binary, the two variables unset and its provider built: refused at its start.
	clearEnv(t)
	withDatabase(t)
	t.Setenv(envEmbeddingsBaseURL, urlXV1)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, uint(1024), cfg.VectorWidth(), "the provider's width is the new default's")
	_, refused := cfg.NewRepo(t.Context(), client)
	var conflict *helixdb.DefinitionConflictError
	require.ErrorAs(t, refused, &conflict)
	assert.Equal(t, helixdb.IdxChunkVector, conflict.Index)
	assert.Contains(t, refused.Error(), "CAPSA_EMBEDDINGS_MODEL=qwen/qwen3-embedding-8b CAPSA_EMBEDDINGS_DIM=512", "the two variables that keep what it has")
	assert.Contains(t, refused.Error(), "capsa import", "or a fresh graph")

	// The doctor says the same, and its fix is no drop.
	report, err := Doctor(t.Context(), client, cfg.VectorWidth(), false, nil)
	require.NoError(t, err)
	for _, check := range report.Checks {
		if check.Name == "indexes" {
			assert.Equal(t, StatusFailed, check.Status)
			assert.Equal(t, refused.Error(), check.Detail, "the refusal, as the start prints it")
			assert.Contains(t, check.Fix, "CAPSA_EMBEDDINGS_MODEL", "the doctor's fix names the variables")
			assert.Contains(t, check.Fix, "capsa import")
		}
	}

	// Under the two variables the graph opens as it is.
	t.Setenv("CAPSA_EMBEDDINGS_MODEL", modelQwenEmbedding8B)
	t.Setenv(envEmbeddingsDim, "512")
	t.Setenv(envEmbeddingsBaseURL, urlXV1)
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, uint(512), cfg.VectorWidth(), "the width it was built at")
	assert.Equal(t, "qwen/qwen3-embedding-8b@v2@512", cfg.VectorIdentity(), "the identity carries the width now: the bare vectors are pending, and `capsa index` makes them again")
	repo, err := cfg.NewRepo(t.Context(), client)
	require.NoError(t, err)
	require.NotNil(t, repo)
	built, err := client.Ensure(t.Context(), 512)
	require.NoError(t, err)
	assert.Empty(t, built, "nothing was dropped and built again")
}

// The width is the configured model's: CAPSA_EMBEDDINGS_DIM takes 64 to 4096,
// the provider is asked for it and the indexes are built at it. Unset is the shipped width.
func TestTheWidthOfTheVectorsIsTheConfiguredOnes(t *testing.T) {
	withDatabase(t)
	for _, dim := range []string{"64", "512", "768", "4096"} {
		t.Setenv(envEmbeddingsDim, dim)
		t.Setenv(envEmbeddingsBaseURL, "http://127.0.0.1:8080/v1")
		cfg, err := LoadConfig("")
		require.NoError(t, err)
		n, err := strconv.Atoi(dim)
		require.NoError(t, err)
		assert.Equal(t, n, cfg.EmbeddingsDim)
		p, err := cfg.NewProvider()
		require.NoError(t, err)
		require.NotNil(t, p)
		assert.Equal(t, n, p.Dim(), "the request asks for the configured width")
		assert.Equal(t, uint(n), cfg.VectorWidth(), "and the indexes are built at it")
	}

	// A configuration of 768 builds the vector index at 768, and one of the shipped
	// width is then refused until it is dropped and built again.
	client := testdb.NewDim(t, 0)
	narrow := helixdb.VectorIndexes(768)
	defer func() {
		// Best effort, on a context of the cleanup's own: the server is left with no vector index.
		ctx := context.Background()
		for _, vix := range helixdb.VectorIndexes(768) {
			_ = client.Drop(ctx, vix)
		}
	}()
	cfg := &Config{HelixURL: client.URL(), EmbeddingsBaseURL: urlXV1, EmbeddingsModel: "m", EmbeddingsDim: 768}
	repo, err := cfg.NewRepo(t.Context(), client)
	require.NoError(t, err)
	assert.NotNil(t, repo)
	_, err = client.Ensure(t.Context(), 768)
	require.NoError(t, err, "the vector indexes are at the configured width")
	var conflict *helixdb.DefinitionConflictError
	_, err = client.Ensure(t.Context(), VectorDim)
	require.ErrorAs(t, err, &conflict, "not at the shipped width")
	assert.Equal(t, helixdb.IdxChunkVector, conflict.Index)
	assert.Contains(t, err.Error(), "CAPSA_EMBEDDINGS_MODEL=qwen/qwen3-embedding-8b CAPSA_EMBEDDINGS_DIM=512", "the refusal names the two variables that keep a graph")
	assert.Contains(t, err.Error(), "capsa import", "and the fresh graph")
	built, err := client.Ensure(t.Context(), 0)
	require.NoError(t, err)
	assert.Empty(t, built, "every other index was built; the vector ones are the configured width's")

	// Unset, the shipped width.
	cfg.EmbeddingsDim = 0
	assert.Equal(t, uint(VectorDim), cfg.VectorWidth())
	for _, vix := range narrow {
		require.NoError(t, client.Drop(t.Context(), vix))
	}
	_, err = cfg.NewRepo(t.Context(), client)
	require.NoError(t, err)
	_, err = client.Ensure(t.Context(), VectorDim)
	require.NoError(t, err)
}

// The doctor counts the stored vectors another identity made and names `capsa index`: a warning, never a failure.
func TestDoctorCountsTheVectorsThatWait(t *testing.T) {
	client := testdb.New(t)
	cfg := &Config{HelixURL: client.URL(), EmbeddingsBaseURL: urlXV1, EmbeddingsModel: providerFake}
	repo, err := cfg.NewRepo(t.Context(), client)
	require.NoError(t, err)
	svc, err := cfg.NewService(repo, embed.NewFake(store.VectorDim), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	_, writer, err := svc.CreateToken(t.Context(), "agent", "a", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "a", "---\ntype: Note\n---\nalpha beta\n")
	require.NoError(t, err)
	check := func(opts ...DoctorOption) Check {
		report, err := Doctor(t.Context(), client, uint(VectorDim), false, nil, opts...)
		require.NoError(t, err)
		require.True(t, report.Ready, "a warning leaves it ready")
		for _, c := range report.Checks {
			if c.Name == "vectors" {
				return c
			}
		}
		return Check{Name: "none"}
	}
	assert.Equal(t, "none", check().Name, "no identity: no vectors check")
	ok := check(WithVectorIdentity(cfg.VectorIdentity()))
	assert.Equal(t, StatusOK, ok.Status, "the configured model's own vectors: %v", ok)
	assert.Equal(t, providerFake, cfg.VectorIdentity(), "at the shipped width the identity is the bare name")
	waiting := check(WithVectorIdentity("another-model"))
	assert.Equal(t, StatusWarn, waiting.Status)
	assert.Contains(t, waiting.Detail, "1 chunks carry a vector")
	assert.Contains(t, waiting.Fix, "capsa index")
	narrow := &Config{HelixURL: client.URL(), EmbeddingsBaseURL: urlXV1, EmbeddingsModel: providerFake, EmbeddingsDim: 768}
	assert.Equal(t, "fake@768", narrow.VectorIdentity(), "another width is another identity")
	assert.Equal(t, StatusWarn, check(WithVectorIdentity(narrow.VectorIdentity())).Status)
}

// NewRepo ensures the graph's indexes: one dropped is built again, one of another definition is refused in the doctor's own words.
func TestNewRepoEnsuresTheIndexes(t *testing.T) {
	client := testdb.New(t)
	cfg := &Config{HelixURL: client.URL()}
	repo, err := cfg.NewRepo(t.Context(), client)
	require.NoError(t, err)
	assert.NotNil(t, repo)

	// An index dropped is built again by the next process's NewRepo: the server holds nothing to build afterwards.
	ix, ok := helixdb.IndexOf("Concept", "status")
	require.True(t, ok)
	require.NoError(t, client.Drop(t.Context(), ix))
	_, err = cfg.NewRepo(t.Context(), client)
	require.NoError(t, err)
	built, err := client.Ensure(t.Context(), 0)
	require.NoError(t, err)
	assert.Empty(t, built, "NewRepo built the dropped index: nothing was left to build")

	// A definition the binary does not ask for is a conflict, named: NewRepo's error is the doctor's own words.
	for _, vix := range helixdb.VectorIndexes(VectorDim) {
		require.NoError(t, client.Drop(t.Context(), vix))
	}
	narrow := helixdb.VectorIndexes(3)
	defer func() {
		// The test's context is canceled by the time this runs: best effort, on a context of the cleanup's own.
		ctx := context.Background()
		for _, vix := range narrow {
			_ = client.Drop(ctx, vix)
		}
	}()
	_, err = client.Ensure(t.Context(), 3)
	require.NoError(t, err)

	withProvider := &Config{HelixURL: client.URL(), EmbeddingsBaseURL: urlXV1, EmbeddingsModel: "m", EmbeddingsDim: int(VectorDim)}
	_, refused := withProvider.NewRepo(t.Context(), client)
	var conflict *helixdb.DefinitionConflictError
	require.ErrorAs(t, refused, &conflict)
	assert.Equal(t, helixdb.IdxChunkVector, conflict.Index)

	report, err := Doctor(t.Context(), client, uint(VectorDim), false, nil)
	require.NoError(t, err)
	var indexes *Check
	for i := range report.Checks {
		if report.Checks[i].Name == "indexes" {
			indexes = &report.Checks[i]
		}
	}
	require.NotNil(t, indexes, "the doctor examines the indexes: %v", report.Checks)
	assert.Equal(t, StatusFailed, indexes.Status)
	assert.Equal(t, refused.Error(), indexes.Detail, "NewRepo says what the doctor says")
	// The `vectors` check names `capsa index` only while the indexes agree with the configuration.
	named := func(report *Report) Check {
		for _, c := range report.Checks {
			if c.Name == "vectors" {
				return c
			}
		}
		return Check{Name: "none"}
	}
	shut := named(mustDoctor(t, client, WithVectorIdentity("m@v2")))
	assert.Equal(t, StatusWarn, shut.Status, "%v", shut)
	assert.Contains(t, shut.Detail, "not counted while the indexes disagree")
	assert.NotContains(t, shut.Fix, "capsa index", "the fix would name a way out that is shut")

	// Dropped, the narrow indexes are built again at the width the provider names.
	for _, vix := range narrow {
		require.NoError(t, client.Drop(t.Context(), vix))
	}
	_, err = withProvider.NewRepo(t.Context(), client)
	require.NoError(t, err)
	// The indexes agree with the configuration again: an empty graph answers that every stored vector is the configured one's.
	open := named(mustDoctor(t, client, WithVectorIdentity("m@v2")))
	assert.Equal(t, StatusOK, open.Status, "%v", open)
	assert.Contains(t, open.Detail, "every stored vector")
}

// mustDoctor is the doctor's report on client at the shipped width.
func mustDoctor(t *testing.T, client *helixdb.Client, opts ...DoctorOption) *Report {
	t.Helper()
	report, err := Doctor(t.Context(), client, uint(VectorDim), false, nil, opts...)
	require.NoError(t, err)
	return report
}

// The shipped recipe is v2, the concept's title before the chunk's text, as the
// benchmark measured it (docs/benchmark.md). v1 stays a setting away.
func TestTheShippedRecipeIsV2(t *testing.T) {
	clearEnv(t)
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "v2", cfg.EmbeddingsRecipe, "unset is v2")
	assert.Equal(t, defaultEmbeddingsModel+"@v2", cfg.VectorIdentity())

	t.Setenv(envEmbeddingsRecipe, "v1")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "v1", cfg.EmbeddingsRecipe)
	assert.Equal(t, defaultEmbeddingsModel, cfg.VectorIdentity(), "v1 at the shipped width keeps the bare name: a stored graph stays valid")
}

// NewService carries the installation's tool groups to the service, which /status answers from
// there: the three on by default, the list's own, in the order the README documents them.
func TestNewServiceCarriesTheToolGroups(t *testing.T) {
	for _, c := range []struct {
		variable string
		want     []string
	}{
		{"", []string{"memory", "tasks", "lint"}},
		{"core", []string{"core"}},
		{"memory,literal", []string{"memory", "literal"}},
	} {
		groups, err := mcp.ParseGroups(c.variable)
		require.NoError(t, err)
		svc, err := (&Config{Tools: groups}).NewService(nil, nil, slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		assert.Equal(t, c.want, svc.ToolGroups(), "CAPSA_TOOLS=%q", c.variable)
	}
}

// closedAddress is a loopback address nothing listens on: a request to it is refused at once.
func closedAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := "http://" + l.Addr().String()
	require.NoError(t, l.Close())
	return address
}

// The table of named databases: unset or empty names no other database; what is named is read in order, with
// the key of its own setting when one is set.
func TestNamedDatabasesLoad(t *testing.T) {
	for _, empty := range []string{"", "   "} {
		withDatabase(t)
		t.Setenv(envHelixDatabases, empty)
		cfg, err := LoadConfig("")
		require.NoError(t, err)
		assert.Empty(t, cfg.Databases, "no other database")
	}
	// A name of 32 is the longest, and the last rune counts.
	withDatabase(t)
	long := strings.Repeat("a", 31) + "_"
	t.Setenv(envHelixDatabases, long+"="+closedAddress(t))
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	require.Len(t, cfg.Databases, 1)
	assert.Equal(t, long, cfg.Databases[0].Name)

	withDatabase(t)
	t.Setenv(envHelixDatabases, "work=http://10.0.0.2:6969, notes-2=https://u:MARKER-database-password@notes.internal:6969 , plain=http://127.0.0.1:6969/")
	t.Setenv(envDatabaseKeyPrefix+"WORK", "MARKER-database-key")
	t.Setenv(envDatabaseKeyPrefix+"NOTES_2", " MARKER-notes-key ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, []Database{
		{Name: "work", URL: "http://10.0.0.2:6969", APIKey: "MARKER-database-key"},
		{Name: "notes-2", URL: "https://u:MARKER-database-password@notes.internal:6969", APIKey: "MARKER-notes-key"},
		{Name: "plain", URL: "http://127.0.0.1:6969/"},
	}, cfg.Databases, "in the order named; the spaces around an entry are cut; the address and the key as written")
	_, err = cfg.NewDatabaseClient("notes_2")
	require.ErrorContains(t, err, `CAPSA_HELIX_DATABASES names no database "notes_2"`, "a key's spelling is not a name")
}

// Every refusal of the table names the setting and the name, and never an address: one may carry a password.
func TestNamedDatabasesRefusedAtLoad(t *testing.T) {
	const address = "http://u:MARKER-database-password@notes.internal:6969"
	home := "http://127.0.0.1:6969"
	tests := []struct{ name, table, want string }{
		{"a name twice", "work=" + home + ",work=" + address, `CAPSA_HELIX_DATABASES: "work" is named twice`},
		{"two names, one key setting", "my-notes=" + home + ",my_notes=" + address,
			`CAPSA_HELIX_DATABASES: "my_notes" takes the key setting of "my-notes", CAPSA_HELIX_API_KEY_MY_NOTES: - and _ are one in a key's setting`},
		{"the home's name", "home=" + home, `CAPSA_HELIX_DATABASES: "home" is the database CAPSA_HELIX_URL names`},
		{"an upper-case name", "Work=" + home, `CAPSA_HELIX_DATABASES: a name is 1 to 32 runes of a-z, 0-9, - and _, not "Work"`},
		{"a name of 33", strings.Repeat("a", 33) + "=" + home, "CAPSA_HELIX_DATABASES: a name is 1 to 32 runes"},
		{"a name of another shape", address, "CAPSA_HELIX_DATABASES: entry 1 is not name=address"},
		{"no name", "=" + home, `CAPSA_HELIX_DATABASES: a name is 1 to 32 runes of a-z, 0-9, - and _, not ""`},
		{"a space around the name", "work =" + home, `CAPSA_HELIX_DATABASES: a name is 1 to 32 runes of a-z, 0-9, - and _, not "work "`},
		{"an empty entry", "work=" + home + ",,notes=" + home, "CAPSA_HELIX_DATABASES: entry 2 is not name=address"},
		{"a trailing comma", "work=" + home + ",", "CAPSA_HELIX_DATABASES: entry 2 is not name=address"},
		{"no address", "notes=", `CAPSA_HELIX_DATABASES: "notes" needs an http(s) address with a host`},
		{"a path", "notes=" + address + "/db", `CAPSA_HELIX_DATABASES: "notes" needs an address with no path and no query`},
		{"a query", "notes=" + address + "?x=1", `CAPSA_HELIX_DATABASES: "notes" needs an address with no path and no query`},
		{"no scheme", "notes=notes.internal:6969", `CAPSA_HELIX_DATABASES: "notes" needs an http(s) address with a host`},
		{"no host", "notes=http://", `CAPSA_HELIX_DATABASES: "notes" needs an http(s) address with a host`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := refusal(t, map[string]string{envHelixDatabases: tt.table})
			assert.Contains(t, got, tt.want)
			for _, part := range []string{"MARKER-database-password", "notes.internal", "127.0.0.1"} {
				assert.NotContains(t, got, part, "no address reaches an error")
			}
		})
	}

	// A key for a database the table does not name is refused, an empty table included, its value left out.
	for _, table := range []string{"", "work=" + home} {
		got := refusal(t, map[string]string{envHelixDatabases: table, envDatabaseKeyPrefix + "NOTES": "MARKER-notes-key"})
		assert.Contains(t, got, "CAPSA_HELIX_API_KEY_NOTES names no database of CAPSA_HELIX_DATABASES")
		assert.NotContains(t, got, "MARKER-notes-key")
	}
	// An empty key is no key: it refuses nothing.
	withDatabase(t)
	t.Setenv(envHelixDatabases, "")
	t.Setenv(envDatabaseKeyPrefix+"NOTES", "")
	_, err := LoadConfig("")
	require.NoError(t, err)
	// A name under the other spelling is another database: in a key's setting - is _, so MYNOTES is no name's
	// where the table names my-notes — it would read its key under CAPSA_HELIX_API_KEY_MY_NOTES.
	got := refusal(t, map[string]string{envHelixDatabases: "my-notes=" + home, envDatabaseKeyPrefix + "MYNOTES": "MARKER-db-key"})
	assert.Contains(t, got, "CAPSA_HELIX_API_KEY_MYNOTES names no database")
	assert.NotContains(t, got, "MARKER-db-key")
}

// A Config built by hand is held to the rule of the table by Validate.
func TestNamedDatabasesHeldByValidate(t *testing.T) {
	require.NoError(t, (&Config{HelixURL: urlLocalHelix, Databases: []Database{{Name: "work", URL: "http://10.0.0.2:6969", APIKey: "k"}}}).Validate())
	tests := []struct {
		name string
		dbs  []Database
		want string
	}{
		{"the home", []Database{{Name: "home", URL: "http://10.0.0.2:6969"}}, `CAPSA_HELIX_DATABASES: "home" is the database CAPSA_HELIX_URL names`},
		{"a name twice", []Database{{Name: "work", URL: "http://10.0.0.2:6969"}, {Name: "work", URL: "http://10.0.0.3:6969"}}, `CAPSA_HELIX_DATABASES: "work" is named twice`},
		{"two names, one key setting", []Database{{Name: "my-notes", URL: "http://10.0.0.2:6969", APIKey: "k"}, {Name: "my_notes", URL: "http://10.0.0.3:6969"}},
			`CAPSA_HELIX_DATABASES: "my_notes" takes the key setting of "my-notes", CAPSA_HELIX_API_KEY_MY_NOTES`},
		{"a name of another shape", []Database{{Name: "Work", URL: "http://10.0.0.2:6969"}}, "CAPSA_HELIX_DATABASES: a name is 1 to 32 runes"},
		{"no name", []Database{{URL: "http://10.0.0.2:6969"}}, "CAPSA_HELIX_DATABASES: a name is 1 to 32 runes"},
		{"an address with a path", []Database{{Name: "work", URL: "http://u:MARKER-database-password@10.0.0.2:6969/db"}}, `CAPSA_HELIX_DATABASES: "work" needs an address with no path and no query`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (&Config{HelixURL: urlLocalHelix, Databases: tt.dbs}).Validate()
			require.ErrorContains(t, err, tt.want)
			assert.NotContains(t, err.Error(), "MARKER-database-password")
			assert.NotContains(t, err.Error(), "10.0.0.")
		})
	}
}

// A database prints its name and its address masked under every form — never its key.
func TestDatabasePrintsNoKey(t *testing.T) {
	db := Database{Name: "work", URL: "http://u:MARKER-password@10.0.0.2:6969", APIKey: "MARKER-key"}
	for _, form := range []string{"%v", "%+v", "%s", "%#v"} {
		for _, what := range []any{db, []Database{db}} {
			shown := fmt.Sprintf(form, what)
			assert.NotContains(t, shown, "MARKER-key", form)
			assert.NotContains(t, shown, "MARKER-password", form)
		}
	}
	assert.Equal(t, `work=http://u:***@10.0.0.2:6969`, db.String())
	assert.Equal(t, `[]capsa.Database{work=http://u:***@10.0.0.2:6969}`, fmt.Sprintf("%#v", []Database{db}))
}

// A client of a second server asks that server alone: the vector index the harness dropped is built there
// again, at the configured width, and nothing is asked of the home — which here answers nothing.
func TestDatabaseClientAsksItsOwnServer(t *testing.T) {
	other := testdb.Another(t)
	// The harness built the second server's vector index at the shipped width: dropped, what builds it again
	// says which server was asked, and at what width. The server is this test's own, so it is not put back.
	for _, vix := range helixdb.VectorIndexes(testdb.DefaultDim) {
		require.NoError(t, other.Drop(t.Context(), vix))
	}
	clearEnv(t)
	t.Setenv("CAPSA_HELIX_URL", closedAddress(t))
	t.Setenv(envHelixDatabases, "work="+other.URL())
	t.Setenv(envEmbeddingsBaseURL, "http://127.0.0.1:1/v1")
	t.Setenv(envEmbeddingsDim, "64")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	require.Equal(t, uint(64), cfg.VectorWidth())
	client, err := cfg.NewDatabaseClient("work")
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	repo, err := cfg.NewRepoAt(context.Background(), client, cfg.VectorWidth())
	require.NoError(t, err, "the indexes are built on the database named; the home, which answers nothing, is not asked")
	require.NotNil(t, repo)
	built, err := other.Ensure(context.Background(), cfg.VectorWidth())
	require.NoError(t, err)
	assert.Empty(t, built, "the vector index stands at the configured width on that server: nothing is left to build")
}

// A database's key travels on every request to it, as the home's does; a database without one sends none.
func TestDatabaseClientSendsItsKey(t *testing.T) {
	var saw atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		saw.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"ready":true}`))
	}))
	t.Cleanup(srv.Close)
	withDatabase(t)
	t.Setenv(envHelixDatabases, "work="+srv.URL+",plain="+srv.URL)
	t.Setenv(envDatabaseKeyPrefix+"WORK", "MARKER-database-key")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	for name, want := range map[string]string{"work": "Bearer MARKER-database-key", "plain": ""} {
		client, err := cfg.NewDatabaseClient(name)
		require.NoError(t, err)
		_, err = client.Reach(context.Background())
		require.NoError(t, err)
		assert.Equal(t, want, saw.Load(), name)
		require.NoError(t, client.Close())
	}
}

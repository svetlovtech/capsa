package capsa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/joho/godotenv"
	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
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
	envJournalRetentionDays     = "CAPSA_JOURNAL_RETENTION_DAYS"
	envTrashDays                = "CAPSA_TRASH_DAYS"
	envVersionsKeep             = "CAPSA_VERSIONS_KEEP"
	envRerankBaseURL            = "CAPSA_RERANK_BASE_URL"
	envRerankAPI                = "CAPSA_RERANK_API"
	envMCPMaxResultBytes        = "CAPSA_MCP_MAX_RESULT_BYTES"
	envMCPUnchangedMin          = "CAPSA_MCP_UNCHANGED_MIN"

	urlLocalDatabase = "postgres://capsa@127.0.0.1:5432/capsa"
	urlXV1           = "http://x/v1"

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
	envPlugins           = "CAPSA_PLUGINS"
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

	msgDimRange        = "must be from 64 to 4000"
	msgNotAnInteger    = "must be an integer"
	msgScoreRange      = "0 to 1"
	msgPrice           = "must be a number of USD per million tokens, zero or more"
	caseBaseURLNotHTTP = "a base URL that is not http(s)"
)

// settings are every variable LoadConfig reads.
var settings = []string{envDatabaseURL, envDatabases, envDatabasePerBase, envServerURL, envServersFile, envAdminLogin, envAdminPassword,
	"CAPSA_HTTP_ADDR", envLogLevel, envLogFormat, bearer.EnvTrustedProxies,
	envEmbeddingsBaseURL, "CAPSA_EMBEDDINGS_API_KEY", "CAPSA_EMBEDDINGS_MODEL", envEmbeddingsDim,
	"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "CAPSA_EMBEDDINGS_DOC_PREFIX", "CAPSA_EMBEDDINGS_INPUT_TYPE", envEmbeddingsDataCollection,
	envEmbeddingsFallbackURL, envEmbeddingsFallbackAPIKey, envEmbeddingsTimeoutSeconds,
	envEmbeddingsRecipe, envEmbeddingsUSDPerMTOK, "CAPSA_FTS_NORM", "CAPSA_FTS_K1", "CAPSA_FTS_B", "CAPSA_VECTOR_HALF", "CAPSA_FILE_MAX_MB", "CAPSA_TEXT_PDF_COMMAND", "CAPSA_FETCH_ALLOW", "CAPSA_FILE_ROOTS", "CAPSA_FILES_DIR", "CAPSA_S3_BUCKET", "CAPSA_S3_ENDPOINT", "CAPSA_S3_REGION", "CAPSA_S3_ACCESS_KEY_ID", "CAPSA_S3_SECRET_ACCESS_KEY", "CAPSA_INDEX_BUILD_MEM",
	"CAPSA_INDEX_INTERVAL_SECONDS", envTaskLeaseSeconds, envQueryLogRetentionDays, envJournalRetentionDays, envTrashDays, envVersionsKeep,
	envRerankBaseURL, "CAPSA_RERANK_API_KEY", "CAPSA_RERANK_MODEL", envRerankAPI, envRerankWords, envRerankVector, envRerankTimeoutSeconds,
	"CAPSA_RERANK_CANDIDATES", "CAPSA_RERANK_CACHE_MIN", "CAPSA_CONNECTION_PAGE", envRerankMinScore, envRerankUSDPerMTOK, "CAPSA_INSTRUCTIONS_FILE", "CAPSA_WARM_QUERIES_FILE", envMCPMaxResultBytes, envMCPUnchangedMin, envTools, envPlugins, "CAPSA_UPDATE_CHECK"}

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

// The trusted proxies are off until named: unset or empty trusts nobody, a list of addresses and ranges is read
// in the order named, and an entry that is neither — a hostname alone, which would be resolved at every request —
// refuses the configuration by name.
func TestTrustedProxiesConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.TrustedProxies.String(), "unset: nobody is trusted")
	assert.False(t, cfg.TrustedProxies.Trusted("127.0.0.1"))

	t.Setenv(bearer.EnvTrustedProxies, " , ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.TrustedProxies.String(), "empty: nobody is trusted")

	t.Setenv(bearer.EnvTrustedProxies, " 127.0.0.1 , 10.0.0.0/8, 2001:db8::1 ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1,10.0.0.0/8,2001:db8::1", cfg.TrustedProxies.String())
	assert.True(t, cfg.TrustedProxies.Trusted("10.1.2.3"))

	for entry, want := range map[string]string{
		"localhost":                   `CAPSA_TRUSTED_PROXIES: "localhost" is neither an IP address nor a CIDR range`,
		"proxy.example.test, 1.2.3.4": `CAPSA_TRUSTED_PROXIES: "proxy.example.test" is neither an IP address nor a CIDR range`,
		"10.0.0.0/33":                 `CAPSA_TRUSTED_PROXIES: "10.0.0.0/33" is neither an IP address nor a CIDR range`,
	} {
		assert.Contains(t, refusal(t, map[string]string{bearer.EnvTrustedProxies: entry}), want, entry)
	}
}

// A base lives in a database of its own only while CAPSA_DATABASE_PER_BASE says on: unset is off, and nothing on
// any path changes while it is. On and off are the two words it takes.
func TestDatabasePerBaseConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.DatabasePerBase, "unset is on")

	t.Setenv(envDatabasePerBase, "on")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.DatabasePerBase)

	t.Setenv(envDatabasePerBase, "off")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.False(t, cfg.DatabasePerBase)

	assert.Contains(t, refusal(t, map[string]string{envDatabasePerBase: "true"}), `CAPSA_DATABASE_PER_BASE must be on or off, got "true"`)
}

// The word search's normalisation is on until CAPSA_FTS_NORM turns it off; on and off are booleans, and nothing else.
func TestSearchConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.FTSNorm, "unset is on")

	t.Setenv("CAPSA_FTS_NORM", "0")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.False(t, cfg.FTSNorm)

	t.Setenv("CAPSA_FTS_NORM", "1")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.FTSNorm)

	assert.Contains(t, refusal(t, map[string]string{"CAPSA_FTS_NORM": "maybe"}), `CAPSA_FTS_NORM must be a boolean, got "maybe"`)
}

// BM25's two parameters are the engine's own until CAPSA_FTS_K1 and CAPSA_FTS_B name others; a number outside the
// bounds is refused naming them.
func TestBM25ParametersConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 1.2, cfg.FTSK1, "unset is the engine's own")
	assert.Equal(t, 0.75, cfg.FTSB, "unset is the engine's own")

	for _, tc := range []struct {
		k1, b  string
		wantK1 float64
		wantB  float64
	}{{"0.1", "0", 0.1, 0}, {"2", "1", 2, 1}, {"", "0.6", 1.2, 0.6}, {"1.5", ".5", 1.5, 0.5}, {"1e0", "7.5e-1", 1, 0.75}} {
		t.Setenv("CAPSA_FTS_K1", tc.k1)
		t.Setenv("CAPSA_FTS_B", tc.b)
		cfg, err = LoadConfig("")
		require.NoError(t, err, "k1=%q b=%q", tc.k1, tc.b)
		assert.Equal(t, tc.wantK1, cfg.FTSK1, "k1=%q", tc.k1)
		assert.Equal(t, tc.wantB, cfg.FTSB, "b=%q", tc.b)
	}
	t.Setenv("CAPSA_FTS_K1", "1.5")
	t.Setenv("CAPSA_FTS_B", "0.6")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 1.5, cfg.FTSK1)
	assert.Equal(t, 0.6, cfg.FTSB)

	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"CAPSA_FTS_K1": "2.5"}, `CAPSA_FTS_K1 must be a number between 0.1 and 2, got "2.5"`},
		{map[string]string{"CAPSA_FTS_K1": "-0.1"}, `CAPSA_FTS_K1 must be a number between 0.1 and 2, got "-0.1"`},
		{map[string]string{"CAPSA_FTS_K1": "0"}, `CAPSA_FTS_K1 must be a number between 0.1 and 2, got "0"`}, // the engine refuses it
		{map[string]string{"CAPSA_FTS_K1": "NaN"}, `CAPSA_FTS_K1 must be a number between 0.1 and 2, got "NaN"`},
		{map[string]string{"CAPSA_FTS_K1": "high"}, `CAPSA_FTS_K1 must be a number between 0.1 and 2, got "high"`},
		{map[string]string{"CAPSA_FTS_B": "1.5"}, `CAPSA_FTS_B must be a number between 0 and 1, got "1.5"`},
		{map[string]string{"CAPSA_FTS_B": "Inf"}, `CAPSA_FTS_B must be a number between 0 and 1, got "Inf"`},
	} {
		assert.Contains(t, refusal(t, tc.env), tc.want)
	}
}

// The index of the vector search is over vector until CAPSA_VECTOR_HALF turns it to halfvec; on and off are booleans.
func TestVectorHalfConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.False(t, cfg.VectorHalf, "unset is off")

	t.Setenv("CAPSA_VECTOR_HALF", "1")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.True(t, cfg.VectorHalf)

	t.Setenv("CAPSA_VECTOR_HALF", "0")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.False(t, cfg.VectorHalf)

	assert.Contains(t, refusal(t, map[string]string{"CAPSA_VECTOR_HALF": "maybe"}), `CAPSA_VECTOR_HALF must be a boolean, got "maybe"`)
}

// The bound of a file's write is 50 MB until CAPSA_FILE_MAX_MB names another, from 1 to 1024; its bytes are the
// store's bound. Anything else is refused at the load.
func TestFileMaxConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 50, cfg.FileMaxMB, "unset is 50")
	assert.EqualValues(t, 50<<20, cfg.fileMaxBytes())

	for _, mb := range []string{"1", "1024"} {
		t.Setenv("CAPSA_FILE_MAX_MB", mb)
		cfg, err = LoadConfig("")
		require.NoError(t, err)
		assert.Equal(t, mb, strconv.Itoa(cfg.FileMaxMB))
		assert.EqualValues(t, int64(cfg.FileMaxMB)<<20, cfg.fileMaxBytes())
	}

	for _, tc := range []struct{ name, mb, want string }{
		{"not a number", "x", "CAPSA_FILE_MAX_MB must be an integer"},
		{"zero", "0", "CAPSA_FILE_MAX_MB must be from 1 to 1024, got 0"},
		{"over the bound", "1025", "CAPSA_FILE_MAX_MB must be from 1 to 1024, got 1025"},
		{"negative", "-5", "CAPSA_FILE_MAX_MB must be from 1 to 1024, got -5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Contains(t, refusal(t, map[string]string{"CAPSA_FILE_MAX_MB": tc.mb}), tc.want)
		})
	}
}

// The bound is the service's too: the door's refusal by a declared length and its count of a stream are the
// store's bound, one setting — CAPSA_FILE_MAX_MB as the configuration read it, and the service's own default
// (service.DefaultFileMaxBytes) when the Config was built by hand and names none.
func TestTheFileBoundIsTheServices(t *testing.T) {
	clearEnv(t)
	t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa")
	for _, c := range []struct {
		mb   string
		want int64
	}{
		{"", 50 << 20},
		{"100", 100 << 20},
	} {
		t.Setenv("CAPSA_FILE_MAX_MB", c.mb)
		cfg, _, err := LoadConfigFrom("")
		require.NoError(t, err, "CAPSA_FILE_MAX_MB=%q", c.mb)
		cfg.DatabasePerBase = false // the service asks a store for the bases it stands; this one is nil
		svc, err := cfg.NewService(nil, nil, slog.New(slog.DiscardHandler))
		require.NoError(t, err, "CAPSA_FILE_MAX_MB=%q", c.mb)
		assert.EqualValues(t, c.want, svc.FileMaxBytes(), "CAPSA_FILE_MAX_MB=%q", c.mb)
	}

	svc, err := (&Config{}).NewService(nil, nil, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	assert.EqualValues(t, 50<<20, svc.FileMaxBytes(), "a Config built by hand names no bound: the service's default")
}

// CAPSA_TEXT_PDF_COMMAND names the program that reads a PDF's text: its words apart. Unset and blank are no
// reader — a PDF is stored as written.
func TestTextPDFCommandConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.TextPDFCommand, "unset is no PDF reader")

	t.Setenv("CAPSA_TEXT_PDF_COMMAND", "   ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.TextPDFCommand, "blank is no PDF reader")

	t.Setenv("CAPSA_TEXT_PDF_COMMAND", "pdftotext -layout - -")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, []string{"pdftotext", "-layout", "-", "-"}, cfg.TextPDFCommand)
}

// CAPSA_FETCH_ALLOW lifts the refusal of the private addresses for the list it names; unset or empty every one is
// refused, and an entry that is neither an address nor a range is refused by name at the load.
func TestFetchAllowConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.FetchAllow.String(), "unset: every private address is refused")
	assert.False(t, cfg.FetchAllow.Trusted("10.0.0.1"))

	t.Setenv("CAPSA_FETCH_ALLOW", " , ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.FetchAllow.String(), "empty: every private address is refused")

	t.Setenv("CAPSA_FETCH_ALLOW", " 10.0.0.0/8, 2001:db8::1 ")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "10.0.0.0/8,2001:db8::1", cfg.FetchAllow.String())
	assert.True(t, cfg.FetchAllow.Trusted("10.1.2.3"))

	assert.Contains(t, refusal(t, map[string]string{"CAPSA_FETCH_ALLOW": "proxy.example.test"}), `CAPSA_FETCH_ALLOW: "proxy.example.test" is neither an IP address nor a CIDR range`)
}

// CAPSA_FILE_ROOTS names the absolute paths memory_attach may read a file from: unset or empty a file goes in by
// its URL alone, and a path that is not absolute is refused by name at the load.
func TestFileRootsConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.FileRoots, "unset: by URL alone")

	// An absolute path is what the runner's own system says: its temporary directory, with a separator too many and one at the end.
	base := t.TempDir()
	docs := filepath.Join(base, "srv", "docs")
	notes := filepath.Join(base, "data", "notes")
	t.Setenv("CAPSA_FILE_ROOTS", docs+"/, "+filepath.Dir(notes)+"//notes")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, []string{docs, notes}, cfg.FileRoots)

	assert.Contains(t, refusal(t, map[string]string{"CAPSA_FILE_ROOTS": "docs"}), `CAPSA_FILE_ROOTS: "docs" is not an absolute path`)
	assert.Contains(t, refusal(t, map[string]string{"CAPSA_FILE_ROOTS": docs + ", ./notes"}), `CAPSA_FILE_ROOTS: "./notes" is not an absolute path`)
}

// The memory of the vector index's build is empty — the server's own value stands — or a number and its unit, read
// in any case and written as the server spells it; any other shape is refused at the load.
func TestIndexBuildMemConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.IndexBuildMem, "unset: the server's own value stands")

	for _, tt := range []struct{ set, want string }{{"64MB", "64MB"}, {"512mb", "512MB"}, {"1GB", "1GB"}, {"512kB", "512kB"}} {
		t.Setenv("CAPSA_INDEX_BUILD_MEM", tt.set)
		cfg, err = LoadConfig("")
		require.NoError(t, err)
		assert.Equal(t, tt.want, cfg.IndexBuildMem)
	}

	for _, v := range []string{"512", "MB", "512 MB", "512MiB"} {
		assert.Contains(t, refusal(t, map[string]string{"CAPSA_INDEX_BUILD_MEM": v}),
			`CAPSA_INDEX_BUILD_MEM must be a size with its unit — kB, MB, GB, TB — or empty, got "`+v+`"`)
	}
}

// The door: a server alone loads and names the client; both doors are refused by the command that walks
// through one; neither is the error of a configuration that cannot run.
func TestServerURLConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv(envServerURL, "http://127.0.0.1:8116")
	cfg, err := LoadConfig("")
	require.NoError(t, err, "a server alone loads")
	assert.Equal(t, "http://127.0.0.1:8116", cfg.ServerURL)
	assert.Empty(t, cfg.DatabaseURL)
	assert.NoError(t, cfg.OneDoor())
	t.Setenv(envDatabaseURL, urlLocalDatabase)
	_, err = LoadConfig("")
	require.NoError(t, err, "the configuration loads; the door is a command's to refuse")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Contains(t, cfg.OneDoor().Error(), "CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set")

	withDatabase(t)
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.NoError(t, cfg.OneDoor(), "a database alone is one door")
}

// The hub's file alone loads: a third door, the hub's — `capsa hub` reads it and opens no database.
// Beside a server the configuration loads alike; the two together are `capsa hub`'s to refuse.
func TestServersFileConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv(envServersFile, "/srv/capsa/servers.json")
	cfg, err := LoadConfig("")
	require.NoError(t, err, "the hub's file alone loads")
	assert.Equal(t, "/srv/capsa/servers.json", cfg.ServersFile)
	assert.Empty(t, cfg.DatabaseURL)
	assert.Empty(t, cfg.ServerURL)
	t.Setenv(envServerURL, "http://127.0.0.1:8116")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:8116", cfg.ServerURL)
	assert.Equal(t, "/srv/capsa/servers.json", cfg.ServersFile)
}

// wordOfMouth is the password of the one address of a test that carries user information.
const wordOfMouth = "word-of-mouth"

// A server's address is a scheme, a host and a port at most. The refusal names the setting and the rule,
// never the value.
func TestServerURLShape(t *testing.T) {
	for _, tt := range []struct{ name, address, want string }{
		{"a host", "https://capsa.example.com", ""},
		{"a path", "http://127.0.0.1:8116/mcp", "CAPSA_SERVER_URL must name the server alone: no path, no query, no fragment"},
		{"a trailing slash", "https://capsa.example.com/", "CAPSA_SERVER_URL must name the server alone: no path, no query, no fragment"},
		{"a query", "https://capsa.example.com?x=1", "CAPSA_SERVER_URL must name the server alone: no path, no query, no fragment"},
		// A delimiter alone leaves no query and no fragment to see: the /mcp the client appends
		// would land in the one or in the other. It is refused wherever it stands.
		{"an empty query", "https://capsa.example.com?", "CAPSA_SERVER_URL must name the server alone: no path, no query, no fragment"},
		{"an empty fragment", "https://capsa.example.com#", "CAPSA_SERVER_URL must name the server alone: no path, no query, no fragment"},
		{"a fragment", "https://capsa.example.com#mcp", "CAPSA_SERVER_URL must name the server alone: no path, no query, no fragment"},
		// The address is made of pieces: a fixture must not read as a credential.
		{"user information", "https://agent:" + wordOfMouth + "@capsa.example.com", "CAPSA_SERVER_URL must not carry user information: the token is set apart, in CAPSA_TOKEN"},
		{"no scheme", "capsa.example.com/mcp", "CAPSA_SERVER_URL must be a base address with the scheme http or https and a host"},
		{"another scheme", "ftp://capsa.example.com", "CAPSA_SERVER_URL must be a base address with the scheme http or https and a host"},
		{"no host", "https://?x=1", "CAPSA_SERVER_URL must be a base address with the scheme http or https and a host"},
		{"a port and no host", "http://:8116", "CAPSA_SERVER_URL must be a base address with the scheme http or https and a host"},
		{"not a port", "http://127.0.0.1:eight", "CAPSA_SERVER_URL must be a base address with the scheme http or https and a host"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv(envServerURL, tt.address)
			_, err := LoadConfig("")
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.NotContains(t, err.Error(), tt.address, "the value is never in the error")
		})
	}
}

// clearEnv unsets every setting (for the query instruction, empty means set to empty) and points ENV_FILE at nothing.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range settings {
		t.Setenv(k, "") // registers the restore to whatever the variable was
		require.NoError(t, os.Unsetenv(k))
	}
	// What a store capsa no longer reads is unset too: a value left in the environment is refused as removed,
	// and no test here means to meet that refusal.
	for _, k := range []string{"CAPSA_HE" + "LIX_URL", "CAPSA_HE" + "LIX_API_KEY", "CAPSA_HE" + "LIX_DATABASES"} {
		t.Setenv(k, "")
		require.NoError(t, os.Unsetenv(k))
	}
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
}

// withDatabase is the environment of a loadable configuration: clear, with the one setting capsa cannot default.
func withDatabase(t *testing.T) {
	t.Helper()
	clearEnv(t)
	t.Setenv(envDatabaseURL, urlLocalDatabase)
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
	require.Error(t, err, "the database is the one thing capsa cannot default")
	assert.Contains(t, err.Error(), "CAPSA_DATABASE_URL is required")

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
	assert.Equal(t, 30, cfg.TrashDays, "the trash's default: thirty days")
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
		{"a journal retention that is not a number", map[string]string{envJournalRetentionDays: "x"}, msgNotAnInteger},
		{"a journal retention that is negative", map[string]string{envJournalRetentionDays: "-1"}, "CAPSA_JOURNAL_RETENTION_DAYS must be from 0 to 3650"},
		{"a journal retention over ten years", map[string]string{envJournalRetentionDays: "3651"}, "CAPSA_JOURNAL_RETENTION_DAYS must be from 0 to 3650"},
		{"a trash of no day", map[string]string{envTrashDays: "0"}, "CAPSA_TRASH_DAYS must be from 1 to 3650"},
		{"a trash of negative days", map[string]string{envTrashDays: "-1"}, "CAPSA_TRASH_DAYS must be from 1 to 3650"},
		{"a trash over ten years", map[string]string{envTrashDays: "3651"}, "CAPSA_TRASH_DAYS must be from 1 to 3650"},
		{"a retention that is negative", map[string]string{envQueryLogRetentionDays: "-1"}, "CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to 3650"},
		{"a retention over ten years", map[string]string{envQueryLogRetentionDays: "3651"}, "CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to 3650"},
		{"a recipe that is neither v1, v2 nor v3", map[string]string{envEmbeddingsRecipe: "v4"}, `CAPSA_EMBEDDINGS_RECIPE must be "v1", "v2" or "v3"`},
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

// The first administrator is a setting: a login as a login is, a password in its bounds when set,
// the default login when none is named.
func TestAdminConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "admin", cfg.AdminLogin, "the default login")
	assert.Empty(t, cfg.AdminPassword, "the password unset names no account")

	t.Setenv(envAdminLogin, " Ops ")
	t.Setenv(envAdminPassword, "correct horse battery staple")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "Ops", cfg.AdminLogin, "the login as named; the assertion stores it in lowercase")
	assert.Equal(t, "correct horse battery staple", cfg.AdminPassword)
	assert.Equal(t, "Ops", cfg.envAdminLogin())

	for _, tt := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"a login that is not a login", map[string]string{envAdminLogin: "bad login!"}, "CAPSA_ADMIN_LOGIN must be"},
		{"a password that is too short", map[string]string{envAdminPassword: "short"}, "CAPSA_ADMIN_PASSWORD must be 8 to 1024 bytes"},
		{"a password that is too long", map[string]string{envAdminPassword: strings.Repeat("x", 1025)}, "CAPSA_ADMIN_PASSWORD must be 8 to 1024 bytes"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, refusal(t, tt.env), tt.want)
		})
	}

	// A Config built by hand: the login defaults where it names none, and the password is the account's.
	hand := &Config{DatabaseURL: urlLocalDatabase, AdminPassword: "correct horse battery staple"}
	require.NoError(t, hand.Validate())
	assert.Equal(t, "admin", hand.envAdminLogin())

	// A blank value is unset, as envOr reads every setting: the login is the default's, and the
	// start asserts the account of that default against the password.
	withDatabase(t)
	t.Setenv(envAdminLogin, "   ")
	t.Setenv(envAdminPassword, "correct horse battery staple")
	blank, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "admin", blank.AdminLogin)
}

// The task lease is a length: a lease that ends at once would hand every task to whoever asks.
func TestTaskLeaseConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv(envDatabaseURL, urlLocalDatabase)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 15*time.Minute, cfg.TaskLease, "the default")

	t.Setenv(envTaskLeaseSeconds, "45")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 45*time.Second, cfg.TaskLease)

	// A Config built by hand: zero is the default, a negative one is refused.
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase}).Validate())
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, TaskLease: -time.Second}).Validate(), "greater than 0")
}

// The query log's retention is a number of days: 0 keeps every row, ten years is the most, outside is refused.
func TestQueryLogRetentionConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv(envDatabaseURL, urlLocalDatabase)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, defaultQueryLogRetentionDays, cfg.QueryLogRetentionDays, "the default")
	assert.Equal(t, defaultJournalRetentionDays, cfg.JournalRetentionDays, "the journal's default: ninety days")
	assert.Equal(t, defaultTrashDays, cfg.TrashDays, "the trash's default: thirty days")
	// The trash keeps a concept at least a day: 0 is refused at load, and a hand-built 0 runs no purge.
	for _, tt := range []struct {
		env  string
		want int
	}{{"1", 1}, {"45", 45}, {"3650", maxQueryLogRetentionDays}} {
		t.Setenv(envTrashDays, tt.env)
		cfg, err = LoadConfig("")
		require.NoError(t, err)
		assert.Equal(t, tt.want, cfg.TrashDays, "CAPSA_TRASH_DAYS=%s", tt.env)
	}
	for _, days := range []string{"0", "-1", "3651"} {
		assert.Contains(t, refusal(t, map[string]string{envTrashDays: days}), "CAPSA_TRASH_DAYS must be from 1 to 3650")
	}
	t.Setenv(envTrashDays, "30")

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
	// The journal's retention has the query log's bound and the same reads.
	t.Setenv(envQueryLogRetentionDays, "30") // the refusals above leave the last one set
	for _, tt := range []struct {
		env  string
		want int
	}{{"0", 0}, {"45", 45}, {"3650", maxQueryLogRetentionDays}} {
		t.Setenv(envJournalRetentionDays, tt.env)
		cfg, err = LoadConfig("")
		require.NoError(t, err)
		assert.Equal(t, tt.want, cfg.JournalRetentionDays, "CAPSA_JOURNAL_RETENTION_DAYS=%s", tt.env)
	}
	for _, days := range []string{"-1", "3651"} {
		assert.Contains(t, refusal(t, map[string]string{envJournalRetentionDays: days}), "CAPSA_JOURNAL_RETENTION_DAYS must be from 0 to 3650")
	}

	// A Config built by hand: zero keeps every row, and outside is refused.
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase}).Validate(), "the zero value keeps every row")
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase, QueryLogRetentionDays: maxQueryLogRetentionDays}).Validate())
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, QueryLogRetentionDays: -1}).Validate(), "CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to 3650")
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, QueryLogRetentionDays: maxQueryLogRetentionDays + 1}).Validate(), "CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to 3650")
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase}).Validate(), "the trash: a hand-built 0 runs no purge")
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, TrashDays: -1}).Validate(), "CAPSA_TRASH_DAYS must be from 1 to 3650")
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, TrashDays: maxQueryLogRetentionDays + 1}).Validate(), "CAPSA_TRASH_DAYS must be from 1 to 3650")
}

// The versions kept of a concept are a number: unset or 0 keeps every version — the default, a pass that never
// runs —, a thousand is the most, and outside or a word is refused.
func TestVersionsKeepConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv(envDatabaseURL, urlLocalDatabase)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Zero(t, cfg.VersionsKeep, "unset keeps every version: the default")
	for _, tt := range []struct {
		env  string
		want int
	}{{"0", 0}, {"3", 3}, {"1000", maxVersionsKeep}} {
		t.Setenv(envVersionsKeep, tt.env)
		cfg, err = LoadConfig("")
		require.NoError(t, err)
		assert.Equal(t, tt.want, cfg.VersionsKeep, "CAPSA_VERSIONS_KEEP=%s", tt.env)
	}
	for _, keep := range []string{"-1", "1001"} {
		assert.Contains(t, refusal(t, map[string]string{envVersionsKeep: keep}), "CAPSA_VERSIONS_KEEP must be from 0 to 1000")
	}
	assert.Contains(t, refusal(t, map[string]string{envVersionsKeep: "x"}), msgNotAnInteger)

	// A Config built by hand: zero keeps every version, and outside is refused.
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase}).Validate(), "the zero value keeps every version")
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase, VersionsKeep: maxVersionsKeep}).Validate())
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, VersionsKeep: -1}).Validate(), "CAPSA_VERSIONS_KEEP must be from 0 to 1000")
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, VersionsKeep: maxVersionsKeep + 1}).Validate(), "CAPSA_VERSIONS_KEEP must be from 0 to 1000")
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
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase}).Validate())
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, EmbeddingsTimeout: -time.Second}).Validate(), "at least 1")
	handBuilt := &Config{DatabaseURL: urlLocalDatabase, EmbeddingsBaseURL: "http://127.0.0.1:8080/v1", EmbeddingsModel: "m"}
	primary, secondary = clientsOf(t, mustProvider(t, handBuilt))
	assert.Equal(t, embed.DefaultTimeout, primary.Timeout(), "a zero is the client's default")
	assert.Nil(t, secondary)
}

// The reranker's switch is read per mode — on for the words, off for the vectors — and only while an
// The reranker's cache stands for an hour by default; 0 turns it off, another count names the minutes, and a
// negative one or a word refuses the load — read without a reranker too, as the bound of a call is.
func TestRerankCacheSpanConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, 60*time.Minute, cfg.RerankCacheTTL, "the default")

	for _, tc := range []struct {
		value string
		want  time.Duration
	}{{" 0 ", 0}, {"5", 5 * time.Minute}, {"43200", 30 * 24 * time.Hour}} {
		value, want := tc.value, tc.want
		t.Setenv("CAPSA_RERANK_CACHE_MIN", value)
		cfg, err = LoadConfig("")
		require.NoError(t, err)
		assert.Equal(t, want, cfg.RerankCacheTTL, "%q", value)
	}
	for value, want := range map[string]string{"-1": "CAPSA_RERANK_CACHE_MIN must be 0 or more, got -1",
		"x": "CAPSA_RERANK_CACHE_MIN must be an integer", "43201": "CAPSA_RERANK_CACHE_MIN must be at most 43200, got 43201"} {
		assert.Contains(t, refusal(t, map[string]string{"CAPSA_RERANK_CACHE_MIN": value}), want, "%q", value)
	}

	// A Config built by hand carries no cache, and a negative span is a mistake, as a negative timeout is.
	hand := Config{DatabaseURL: urlLocalDatabase}
	require.NoError(t, hand.Validate())
	assert.Zero(t, hand.RerankCacheTTL)
	hand.RerankCacheTTL = -time.Minute
	assert.ErrorContains(t, hand.Validate(), "CAPSA_RERANK_CACHE_MIN must be 0 or more")
}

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
	rr, err := cfg.newReranker()
	require.NoError(t, err)
	assert.Nil(t, rr, "no endpoint: no reranker, whatever the switches say")
	t.Setenv(envRerankTimeoutSeconds, "0")
	_, err = LoadConfig("")
	require.ErrorContains(t, err, "CAPSA_RERANK_TIMEOUT_SECONDS must be at least 1")

	// A Config built by hand: zero is the default, a negative one is refused.
	hand := &Config{DatabaseURL: urlLocalDatabase, RerankBaseURL: "http://127.0.0.1:8080"}
	require.NoError(t, hand.Validate())
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, RerankTimeout: -time.Second}).Validate(), "CAPSA_RERANK_TIMEOUT_SECONDS must be at least 1")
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
	assert.Equal(t, 30, cfg.MCPUnchangedMin, "the default: half an hour")
	text, err := cfg.instructionsText()
	require.NoError(t, err)
	assert.Empty(t, text, "no file: the agreement alone")

	file := filepath.Join(t.TempDir(), "instructions.md")
	require.NoError(t, os.WriteFile(file, []byte("  Search before you guess.\n"), 0o600))
	t.Setenv("CAPSA_INSTRUCTIONS_FILE", file)
	t.Setenv(envMCPMaxResultBytes, "8192")
	t.Setenv(envMCPUnchangedMin, "0")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, file, cfg.InstructionsFile)
	assert.Equal(t, 8192, cfg.MaxResultBytes)
	assert.Equal(t, 0, cfg.MCPUnchangedMin, "0 turns the marker off")
	text, err = cfg.instructionsText()
	require.NoError(t, err)
	assert.Equal(t, "Search before you guess.", text, "trimmed")

	// An empty file changes nothing: the agreement is sent alone.
	require.NoError(t, os.WriteFile(file, []byte(" \n"), 0o600))
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	text, err = cfg.instructionsText()
	require.NoError(t, err)
	assert.Empty(t, text, "an empty file changes nothing")

	for name, content := range map[string]string{
		"a file over the cap": strings.Repeat("x", maxInstructionsBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
			require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, InstructionsFile: file}).Validate(), "CAPSA_INSTRUCTIONS_FILE:")
		})
	}
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, InstructionsFile: filepath.Join(t.TempDir(), "none")}).Validate(), "CAPSA_INSTRUCTIONS_FILE:")
	assert.NoError(t, os.WriteFile(file, []byte("ok"), 0o600))

	// A Config built by hand: zero is the default; a budget under the floor is refused at load.
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase}).Validate())
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, MaxResultBytes: 512}).Validate(), "at least 1024")
	assert.Contains(t, refusal(t, map[string]string{envMCPMaxResultBytes: "512"}), "at least 1024")
	assert.Contains(t, refusal(t, map[string]string{envMCPMaxResultBytes: "many"}), msgNotAnInteger)
	// The window of the unchanged marker: 0 to a day; a Config built by hand leaves it at 0, off, never refused.
	assert.NoError(t, (&Config{DatabaseURL: urlLocalDatabase}).Validate())
	assert.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, MCPUnchangedMin: 1441}).Validate(), "must be from 0 to 1440")
	assert.Contains(t, refusal(t, map[string]string{envMCPUnchangedMin: "-1"}), "must be from 0 to 1440")
	assert.Contains(t, refusal(t, map[string]string{envMCPUnchangedMin: "many"}), msgNotAnInteger)
}

// The warm-up of the queries' vectors is opt-in by a file a person keeps: unset, nothing is named and nothing is
// warmed; the file is read by the worker when it runs, so the load asks nothing of it — an absent file is no
// refusal, it may appear later (docs/design.md, §7).
func TestWarmQueriesFileConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.WarmQueriesFile, "unset: nothing is warmed")

	file := filepath.Join(t.TempDir(), "warm-queries.txt")
	t.Setenv("CAPSA_WARM_QUERIES_FILE", " "+file+"\n")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, file, cfg.WarmQueriesFile, "trimmed, as a path is read")
	require.NoError(t, cfg.Validate(), "the file is absent and the load asks nothing of it")

	t.Setenv("CAPSA_WARM_QUERIES_FILE", "")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.WarmQueriesFile, "empty is unset")
}

// The tool groups: every group by default, an allow-list when one is given, memory always among them.
func TestToolGroupsConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, plugin.AllGroups, cfg.Tools, "the default is every group")

	for name, c := range map[string]struct {
		env  string
		want []string
	}{
		"one group":  {groupMemory, []string{groupMemory}},
		"padded":     {" memory , lint ", []string{groupLint, groupMemory}},
		"duplicate":  {"lint,lint", []string{groupLint, groupMemory}},
		"two groups": {"tasks,lint", []string{groupLint, groupMemory, "tasks"}},
		"all three":  {"memory,tasks,lint", []string{groupLint, groupMemory, "tasks"}},
		"empty":      {",", plugin.AllGroups},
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
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase}).Validate())
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, Tools: []string{groupMemory, "notes"}}).Validate(), "unknown tool group")
}

// The plugins: unset by default (nil — the console decides), `none` a list that is set and empty, and a list
// of ids; an unknown name is refused at load and by a Config built by hand, as a tool group is.
func TestPluginsConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Nil(t, cfg.Plugins, "the variable is unset: nil, never an empty list")

	for name, c := range map[string]struct {
		env  string
		want []string
	}{
		"one plugin": {"tasks", []string{"tasks"}},
		"padded":     {" tasks , ", []string{"tasks"}},
		"duplicate":  {"tasks,tasks", []string{"tasks"}},
		"none":       {"none", []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(envPlugins, c.env)
			cfg, err := LoadConfig("")
			require.NoError(t, err)
			assert.Equal(t, c.want, cfg.Plugins)
			require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase, Plugins: cfg.Plugins}).Validate())
		})
	}
	assert.Contains(t, refusal(t, map[string]string{envPlugins: "memory"}), `unknown plugin "memory" (tasks)`)
	assert.Contains(t, refusal(t, map[string]string{envPlugins: "none,tasks"}), `unknown plugin "none"`)
	require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, Plugins: []string{"memory"}}).Validate(), "CAPSA_PLUGINS: unknown plugin")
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
	require.NoError(t, os.WriteFile(env, bytes.ReplaceAll(raw, []byte("CAPSA_DATABASE_URL=\n"), []byte("CAPSA_DATABASE_URL="+urlLocalDatabase+"\n")), 0o600))
	_, err = LoadConfig(env)
	require.NoError(t, err, "the template as shipped loads and validates once the database is named")
}

// Reranking is off until an endpoint is set; the request shape follows the host; a floor is a number from 0 to 1.
func TestRerankConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	rr, err := cfg.newReranker()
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
	rr, err = cfg.newReranker()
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
		rr, err := cfg.newReranker()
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
// An address capsa quotes in a refusal is masked, as the server's is: a key may sit in its user info — the endpoint's,
// the fallback's and the reranker's. maskMarker stands for the password in the fixture.
const maskMarker = "MARKER-what-was-sent"

func TestARefusedAddressIsQuotedMasked(t *testing.T) {
	refused := "ftp://operator:" + maskMarker + "@example.invalid/v1"

	fallback := Config{DatabaseURL: urlLocalDatabase, EmbeddingsBaseURL: urlXV1, EmbeddingsFallbackURL: refused}
	err := fallback.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CAPSA_EMBEDDINGS_FALLBACK_URL")
	assert.NotContains(t, err.Error(), maskMarker)

	reranker := Config{DatabaseURL: urlLocalDatabase, RerankBaseURL: refused}
	_, err = reranker.newReranker()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CAPSA_RERANK_BASE_URL")
	assert.NotContains(t, err.Error(), maskMarker)

	endpoint := Config{DatabaseURL: urlLocalDatabase, EmbeddingsBaseURL: refused}
	err = endpoint.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CAPSA_EMBEDDINGS_BASE_URL")
	assert.NotContains(t, err.Error(), maskMarker)
}

// A refusal names the rule and the scheme and the host it saw, and nothing more of the address: a key travels in a
// path and in a query as it does in the user information, and nothing in an address tells a key from a parameter.
// The three providers' refusals through the loader, as a person meets them. queryMarker stands for the key in the
// fixture.
const queryMarker = "MARKER-" + "what-the-query-carries"

func TestARefusedAddressIsQuotedByItsSchemeAndHost(t *testing.T) {
	refused := "ftp://gateway.example/v1?key=" + queryMarker
	for _, tt := range []struct {
		name   string
		set    map[string]string
		refuse string
	}{
		{"the endpoint", map[string]string{envDatabaseURL: urlLocalDatabase, envEmbeddingsBaseURL: refused},
			`CAPSA_EMBEDDINGS_BASE_URL must be an http(s) URL, got "ftp://gateway.example"`},
		{"the fallback", map[string]string{envDatabaseURL: urlLocalDatabase, envEmbeddingsBaseURL: urlXV1, envEmbeddingsFallbackURL: refused},
			`CAPSA_EMBEDDINGS_FALLBACK_URL must be an http(s) URL, got "ftp://gateway.example"`},
		{"the reranker", map[string]string{envDatabaseURL: urlLocalDatabase, envRerankBaseURL: refused},
			`CAPSA_RERANK_BASE_URL: rerank base URL must be an http(s) URL, got "ftp://gateway.example"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			for k, v := range tt.set {
				t.Setenv(k, v)
			}
			_, err := LoadConfig("")
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.refuse)
			assert.NotContains(t, err.Error(), "/v1", "the path is not quoted")
			assert.NotContains(t, err.Error(), queryMarker, "the key is not quoted")
		})
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string // "" for a configuration that validates
	}{
		{name: "only a database", cfg: Config{DatabaseURL: urlLocalDatabase}},
		{name: "only a server", cfg: Config{ServerURL: "https://capsa.example.com"}},
		{name: "a server with a path", cfg: Config{ServerURL: "https://capsa.example.com/mcp"}, want: "CAPSA_SERVER_URL must name the server alone"},
		{name: "no database", cfg: Config{}, want: "CAPSA_DATABASE_URL is required"},
		{name: "an address that is not the URL form", cfg: Config{DatabaseURL: "capsa:5432/capsa"}, want: "CAPSA_DATABASE_URL is not a connection string in the URL form"},
		{name: "a zero dimension is the stored one", cfg: Config{DatabaseURL: urlLocalDatabase, EmbeddingsBaseURL: "http://x", EmbeddingsModel: "m"}},
		{name: "the narrowest dimension", cfg: Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: 64}},
		{name: "the widest dimension over vector", cfg: Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: 2000}},
		{name: "the first dimension over halfvec", cfg: Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: 2001}},
		{name: "the widest dimension, over halfvec", cfg: Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: 4000}},
		{name: "a dimension under the range", cfg: Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: 7}, want: "CAPSA_EMBEDDINGS_DIM must be from 64 to 4000"},
		{name: "a dimension over the range", cfg: Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: 4001}, want: "CAPSA_EMBEDDINGS_DIM must be from 64 to 4000, got 4001: the vector index takes up to 2,000 dimensions over vector and 4,000 over halfvec — ask the model for fewer"},
		{name: caseBaseURLNotHTTP, cfg: Config{DatabaseURL: urlLocalDatabase, EmbeddingsBaseURL: hostTei}, want: msgHTTPSURL},
		{name: "an API key without a model", cfg: Config{DatabaseURL: urlLocalDatabase, EmbeddingsBaseURL: "http://x", EmbeddingsAPIKey: "k"}, want: "CAPSA_EMBEDDINGS_MODEL is required"},
		{name: "an unknown rerank API", cfg: Config{DatabaseURL: urlLocalDatabase, RerankBaseURL: "https://x", RerankAPI: tokenNope}, want: msgUnknownRerankAPI},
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

// The endpoint's rules are the provider's: what the root says of them is read off embed.OpenAIConfig.Validate's
// findings, each under its setting's name and in the root's order — the model's only when a key is set. A Config
// whose provider reports no finding the root names passes.
func TestTheEndpointsRefusalIsReadOffTheProvider(t *testing.T) {
	rules := []struct {
		finding     error
		onlyWithKey bool
		said        func(Config) string
	}{
		{finding: embed.ErrBaseURLShape, said: func(c Config) string {
			return fmt.Sprintf("CAPSA_EMBEDDINGS_BASE_URL must be an http(s) URL, got %q", maskURL(c.EmbeddingsBaseURL))
		}},
		{finding: embed.ErrModelRequired, onlyWithKey: true, said: func(Config) string {
			return "CAPSA_EMBEDDINGS_MODEL is required when an API key is set"
		}},
		{finding: embed.ErrDataCollection, said: func(c Config) string {
			return fmt.Sprintf("CAPSA_EMBEDDINGS_DATA_COLLECTION must be %q or empty, got %q", embed.DenyDataCollection, c.EmbeddingsDataCollection)
		}},
	}
	tests := []struct {
		name string
		cfg  Config
	}{
		{"no endpoint", Config{}},
		{"an endpoint", Config{EmbeddingsBaseURL: urlXV1, EmbeddingsModel: "m"}},
		{"an address that is not http(s)", Config{EmbeddingsBaseURL: hostTei}},
		{"an address without a host", Config{EmbeddingsBaseURL: "http://"}},
		{"an address of space alone", Config{EmbeddingsBaseURL: "  "}},
		{"an address padded", Config{EmbeddingsBaseURL: " " + urlXV1 + " "}},
		{"no model", Config{EmbeddingsBaseURL: urlXV1}},
		{"a model of space alone", Config{EmbeddingsBaseURL: urlXV1, EmbeddingsModel: "  "}},
		{"a key without a model", Config{EmbeddingsBaseURL: urlXV1, EmbeddingsAPIKey: "k"}},
		{"a key and a model of space alone", Config{EmbeddingsBaseURL: urlXV1, EmbeddingsAPIKey: "k", EmbeddingsModel: " "}},
		{"a data collection that is not deny", Config{EmbeddingsDataCollection: "allow"}},
		{"the data collection denied, no address", Config{EmbeddingsDataCollection: embed.DenyDataCollection}},
		{"the data collection denied", Config{EmbeddingsBaseURL: urlXV1, EmbeddingsModel: "m", EmbeddingsDataCollection: embed.DenyDataCollection}},
		{"a bad form and a bad data collection", Config{EmbeddingsBaseURL: hostTei, EmbeddingsDataCollection: "allow"}},
		{"a key without a model and a bad data collection", Config{EmbeddingsBaseURL: urlXV1, EmbeddingsAPIKey: "k", EmbeddingsDataCollection: "allow"}},
		{"everything refused", Config{EmbeddingsBaseURL: hostTei, EmbeddingsAPIKey: "k", EmbeddingsDataCollection: "allow"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.DatabaseURL = urlLocalDatabase
			err := tt.cfg.Validate()
			provider := (&embed.OpenAIConfig{BaseURL: tt.cfg.EmbeddingsBaseURL, APIKey: tt.cfg.EmbeddingsAPIKey, Model: tt.cfg.EmbeddingsModel, DataCollection: tt.cfg.EmbeddingsDataCollection}).Validate()
			var want string
			for _, rule := range rules {
				if errors.Is(provider, rule.finding) && (!rule.onlyWithKey || tt.cfg.EmbeddingsAPIKey != "") {
					want = rule.said(tt.cfg)
					break
				}
			}
			if want == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.EqualError(t, err, want, "the first finding the root names, in its order, by its sentence")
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

// NewProvider builds the configured provider or nothing, and says which width the vector index is built at.
func TestConstructors(t *testing.T) {
	cfg := &Config{DatabaseURL: urlLocalDatabase}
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
	t.Setenv(envDatabaseURL, urlLocalDatabase)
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
	t.Setenv(envDatabaseURL, urlLocalDatabase)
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
	require.NoError(t, os.WriteFile(env, bytes.ReplaceAll(raw, []byte("CAPSA_DATABASE_URL=\n"), []byte("CAPSA_DATABASE_URL="+urlLocalDatabase+"\n")), 0o600))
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

// The width is the configured model's: CAPSA_EMBEDDINGS_DIM takes 64 to 4000,
// the provider is asked for it and the indexes are built at it. Unset is the shipped width.
func TestTheWidthOfTheVectorsIsTheConfiguredOnes(t *testing.T) {
	withDatabase(t)
	for _, dim := range []string{"64", "512", "768", "2000", "2048", "4000"} {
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
	assert.Equal(t, defaultEmbeddingsModel, cfg.VectorIdentity(), "v1 at the shipped width keeps the bare name: a stored database stays valid")

	t.Setenv(envEmbeddingsRecipe, "v3")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, "v3", cfg.EmbeddingsRecipe)
	assert.Equal(t, defaultEmbeddingsModel+"@v3", cfg.VectorIdentity(), "v3 is its own identity: a switch leaves every vector of v2 pending")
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
		groups, err := plugin.ParseGroups(c.variable)
		require.NoError(t, err)
		svc, err := (&Config{Tools: groups}).NewService(nil, nil, slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		assert.Equal(t, c.want, svc.Tokens().ToolGroups(), "CAPSA_TOOLS=%q", c.variable)
	}
}

// dsnPassword is the password of an address a test builds at run: never a literal in one, which reads as a
// credential to the gate of the secrets.
const dsnPassword = "MARKER-" + "notes-password"

// The table of named databases: unset or empty names no other database; what is named is read in order.
func TestNamedDatabasesLoad(t *testing.T) {
	for _, empty := range []string{"", "   "} {
		withDatabase(t)
		t.Setenv(envDatabases, empty)
		cfg, err := LoadConfig("")
		require.NoError(t, err)
		assert.Empty(t, cfg.Databases, "no other database")
	}
	// A name of 32 is the longest, and the last rune counts.
	withDatabase(t)
	long := strings.Repeat("a", 31) + "_"
	t.Setenv(envDatabases, long+"=postgres://127.0.0.1:5432/work")
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	require.Len(t, cfg.Databases, 1)
	assert.Equal(t, long, cfg.Databases[0].Name)

	withDatabase(t)
	t.Setenv(envDatabases, "work=postgres://10.0.0.2:5432/work, notes-2=postgresql://u:"+dsnPassword+"@notes.internal:5432/notes?sslmode=verify-full , plain=postgres://127.0.0.1:5432/")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, []Database{
		{Name: "work", URL: "postgres://10.0.0.2:5432/work"},
		{Name: "notes-2", URL: "postgresql://u:" + dsnPassword + "@notes.internal:5432/notes?sslmode=verify-full"},
		{Name: "plain", URL: "postgres://127.0.0.1:5432/"},
	}, cfg.Databases, "in the order named; the spaces around an entry are cut; the address as written")
}

// Every refusal of the table names the setting and the name, and never an address: one may carry a password.
func TestNamedDatabasesRefusedAtLoad(t *testing.T) {
	home := "postgres://127.0.0.1:5432/home"
	address := "postgresql://u:" + dsnPassword + "@notes.internal:5432/notes"
	tests := []struct{ name, table, want string }{
		{"a name twice", "work=" + home + ",work=" + address, `CAPSA_DATABASES: "work" is named twice`},
		{"the home's name", "home=" + home, `CAPSA_DATABASES: "home" is the database CAPSA_DATABASE_URL names`},
		{"an upper-case name", "Work=" + home, `CAPSA_DATABASES: a name is 1 to 32 runes of a-z, 0-9, - and _, not "Work"`},
		{"a name of 33", strings.Repeat("a", 33) + "=" + home, "CAPSA_DATABASES: a name is 1 to 32 runes"},
		{"a name of another shape", address, "CAPSA_DATABASES: entry 1 is not name=address"},
		{"no name", "=" + home, `CAPSA_DATABASES: a name is 1 to 32 runes of a-z, 0-9, - and _, not ""`},
		{"a space around the name", "work =" + home, `CAPSA_DATABASES: a name is 1 to 32 runes of a-z, 0-9, - and _, not "work "`},
		{"an empty entry", "work=" + home + ",,notes=" + home, "CAPSA_DATABASES: entry 2 is not name=address"},
		{"a trailing comma", "work=" + home + ",", "CAPSA_DATABASES: entry 2 is not name=address"},
		{"no address", "notes=", `CAPSA_DATABASES: "notes" is not a connection string in the URL form`},
		{"an http address", "notes=http://10.0.0.2:6969", `CAPSA_DATABASES: "notes" is not a connection string in the URL form`},
		{"the keyword form", "notes=host=127.0.0.1 dbname=notes", `CAPSA_DATABASES: "notes" is not a connection string in the URL form`},
		{"no scheme", "notes=notes.internal:5432", `CAPSA_DATABASES: "notes" is not a connection string in the URL form`},
		{"a password in the query", "notes=postgres://u@notes.internal:5432/notes?password=" + dsnPassword, `CAPSA_DATABASES: "notes" carries a password in its query`},
		{"a key's password in the query", "notes=postgres://u@notes.internal:5432/notes?sslpassword=" + dsnPassword, `CAPSA_DATABASES: "notes" carries a password in its query`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := refusal(t, map[string]string{envDatabases: tt.table})
			assert.Contains(t, got, tt.want)
			for _, part := range []string{dsnPassword, "notes.internal", "127.0.0.1"} {
				assert.NotContains(t, got, part, "no address reaches an error")
			}
		})
	}

	// Two names that differ by - for _ are two databases: each is read by its own name, so neither takes the other's place.
	withDatabase(t)
	t.Setenv(envDatabases, "my-notes="+home+",my_notes="+home)
	_, err := LoadConfig("")
	require.NoError(t, err)
}

// A Config built by hand is held to the rule of the table by Validate.
func TestNamedDatabasesHeldByValidate(t *testing.T) {
	home := "postgres://10.0.0.2:5432/home"
	two := []Database{{Name: "my-notes", URL: home}, {Name: "my_notes", URL: home}}
	require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase, Databases: two}).Validate(), "two spellings are two names")
	tests := []struct {
		name string
		dbs  []Database
		want string
	}{
		{"the home", []Database{{Name: "home", URL: home}}, `CAPSA_DATABASES: "home" is the database CAPSA_DATABASE_URL names`},
		{"a name twice", []Database{{Name: "work", URL: home}, {Name: "work", URL: home}}, `CAPSA_DATABASES: "work" is named twice`},
		{"a name of another shape", []Database{{Name: "Work", URL: home}}, "CAPSA_DATABASES: a name is 1 to 32 runes"},
		{"no name", []Database{{URL: home}}, "CAPSA_DATABASES: a name is 1 to 32 runes"},
		{"an http address", []Database{{Name: "work", URL: "http://u:" + dsnPassword + "@10.0.0.2:6969/db"}},
			`CAPSA_DATABASES: "work" is not a connection string in the URL form`},
		{"a password in the query", []Database{{Name: "work", URL: "postgres://u@10.0.0.2:5432/work?password=" + dsnPassword}},
			`CAPSA_DATABASES: "work" carries a password in its query`},
		{"a key's password in the query", []Database{{Name: "work", URL: "postgres://u@10.0.0.2:5432/work?sslpassword=" + dsnPassword}},
			`CAPSA_DATABASES: "work" carries a password in its query`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (&Config{DatabaseURL: urlLocalDatabase, Databases: tt.dbs}).Validate()
			require.ErrorContains(t, err, tt.want)
			assert.NotContains(t, err.Error(), dsnPassword)
			assert.NotContains(t, err.Error(), "10.0.0.")
		})
	}
}

// The door's address on a host that is neither loopback, private nor a single-label name carries a verified
// transport: Validate refuses the string before anything is opened, naming the setting and never the address.
func TestValidateRefusesATransportUnverified(t *testing.T) {
	public := "postgres://capsa@db.example.com:5432/capsa"
	err := (&Config{DatabaseURL: public + "?sslmode=require"}).Validate()
	require.ErrorIs(t, err, postgres.ErrTransportUnverified)
	assert.Contains(t, err.Error(), "CAPSA_DATABASE_URL")
	assert.NotContains(t, err.Error(), public, "the address is not echoed: one carries a password")
	assert.NoError(t, (&Config{DatabaseURL: public + "?sslmode=verify-full"}).Validate())
	assert.NoError(t, (&Config{DatabaseURL: public + "?sslmode=verify-ca"}).Validate())

	// The suite's own stand, and its stand with the driver's negotiation named, stand as they did.
	assert.NoError(t, (&Config{DatabaseURL: urlLocalDatabase}).Validate())
	assert.NoError(t, (&Config{DatabaseURL: urlLocalDatabase + "?sslmode=disable"}).Validate())
}

// A database prints its name and its address by its scheme and its host, the user information under ***: the
// address carries a password, or a key as its user name — the user information goes whole — and its path, here the
// database's name, is not printed either.
func TestDatabasePrintsNoPassword(t *testing.T) {
	for _, tc := range []struct{ name, userinfo string }{
		{"a user name and a password", "u:" + dsnPassword},
		{"a key as the user name", dsnPassword},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := Database{Name: "work", URL: "postgres://" + tc.userinfo + "@10.0.0.2:5432/work"}
			for _, form := range []string{"%v", "%+v", "%s", "%#v"} {
				for _, what := range []any{db, []Database{db}} {
					shown := fmt.Sprintf(form, what)
					assert.NotContains(t, shown, dsnPassword, form)
				}
			}
			assert.Equal(t, `work=postgres://***@10.0.0.2:5432`, db.String())
			assert.Equal(t, `[]capsa.Database{work=postgres://***@10.0.0.2:5432}`, fmt.Sprintf("%#v", []Database{db}))
		})
	}
}

// A URL is quoted by its scheme and its host, its whole user information under *** — a key is written as the user
// name as often as the password, and nothing in an address tells the two apart — and never its path or its query,
// where a key travels as well. A value that is not a URL with a host is not quoted at all.
func TestMaskURL(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"a key as the user name", "https://" + dsnPassword + "@gateway.example/v1", "https://***@gateway.example"},
		{"a user name and a password", "postgres://u:" + dsnPassword + "@db.example:5432/capsa", "postgres://***@db.example:5432"},
		{"no user information", "postgres://db.example:5432/capsa?sslmode=verify-full", "postgres://db.example:5432"},
		{"a key in the query", "https://gateway.example/v1?key=" + dsnPassword, "https://gateway.example"},
		{"no scheme", "//u:" + dsnPassword + "@h/a", "//***@h"},
		{"a scheme and a host alone", "https://gateway.example", "https://gateway.example"},
		{"not a URL", "host=h password=" + dsnPassword, "(not a URL)"},
		{"no host", "tei:8080", "(not a URL)"},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := maskURL(tc.raw)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, dsnPassword)
		})
	}
}

// EmbeddingsDimBounds is the pair Validate reads: a width at either end is taken, one past it refused.
func TestEmbeddingsDimBoundsAreWhatValidateReads(t *testing.T) {
	least, most := EmbeddingsDimBounds()
	assert.Equal(t, minEmbeddingsDim, least)
	assert.Equal(t, maxEmbeddingsDim, most)
	for _, n := range []int{least, most} {
		require.NoError(t, (&Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: n}).Validate(), "a width of %d", n)
	}
	for _, n := range []int{least - 1, most + 1} {
		require.ErrorContains(t, (&Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: n}).Validate(),
			"CAPSA_EMBEDDINGS_DIM must be from", "a width of %d", n)
	}
}

// captureStderr takes what the process writes to os.Stderr from now on. Its answer puts the stream back
// and gives what was written.
func captureStderr(t *testing.T) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	prev := os.Stderr
	os.Stderr = w
	out := &bytes.Buffer{}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(out, r)
		close(done)
	}()
	t.Cleanup(func() { os.Stderr = prev })
	return func() string {
		os.Stderr = prev
		_ = w.Close()
		<-done
		return out.String()
	}
}

// The working directory's env file is read only where the running user owns it and nobody else may write
// it (ownedBy): a regular file — not a link, not a directory — of the user's own, without the group's or
// the other's write bit. The owner and the bits are asked where a file has them; the other cases run
// everywhere.
func TestEnvFileOwnedByUser(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "own")
	require.NoError(t, os.WriteFile(own, []byte("CAPSA_LOG_LEVEL=info\n"), 0o600))
	sub := filepath.Join(dir, "sub")
	require.NoError(t, os.Mkdir(sub, 0o700))
	link := filepath.Join(dir, "link")
	linkErr := os.Symlink(own, link)
	cases := []struct {
		name    string
		path    string
		mode    os.FileMode // asked of the file before the question; 0 leaves it
		asOther bool        // the file asked as another user's: no chown, which a user is not allowed
		unix    bool        // the case asks an owner or the mode's bits, which a file on Windows has not
		want    bool
	}{
		{name: "a file of the running user, 0600", path: own, mode: 0o600, want: true},
		{name: "a file of the running user, 0644", path: own, mode: 0o644, want: true},
		{name: "the group may write it, 0660", path: own, mode: 0o660, unix: true, want: false},
		{name: "the other may write it, 0606", path: own, mode: 0o606, unix: true, want: false},
		{name: "a link to a good file", path: link, unix: true, want: false},
		{name: "a directory", path: sub, want: false},
		{name: "a missing name", path: filepath.Join(dir, "none"), want: false},
		{name: "a file of another uid", path: own, mode: 0o600, asOther: true, unix: true, want: false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if tt.unix && runtime.GOOS == "windows" {
				t.Skip("a file there has no owner to compare and no mode's bits to ask")
			}
			if tt.path == link && linkErr != nil {
				t.Skipf("the system makes no link here: %v", linkErr)
			}
			if tt.mode != 0 {
				require.NoError(t, os.Chmod(tt.path, tt.mode))
				t.Cleanup(func() { _ = os.Chmod(own, 0o600) })
			}
			uid := os.Geteuid()
			if tt.asOther {
				uid++
			}
			assert.Equal(t, tt.want, ownedBy(tt.path, uid))
			if tt.path == own && tt.mode == 0o600 && !tt.asOther {
				assert.True(t, ownedByUser(own), "the running user's own closed file is what the load asks for")
			}
		})
	}
}

// A .env of the working directory that another may write, or that is a link, is not read: the command
// goes on with the environment and the home's file, and one line on stderr names the file and why — once
// a process, and never what the file holds. The same file made the running user's own closed file is
// read, as it always was. Asked where a file's mode says who may write it.
func TestEnvFileOfTheWorkingDirectoryLeftUnread(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file's mode there says nothing of who may write it")
	}
	clearEnv(t)
	defer clearEnv(t)
	t.Setenv("ENV_FILE", "")
	home := osHome(t)
	homeFile := filepath.Join(home, homeDirName, envFileName)
	writeEnvFile(t, homeFile, "CAPSA_DATABASE_URL="+homeURL+"\nCAPSA_LOG_LEVEL=warn\n")
	work := t.TempDir()
	t.Chdir(work)
	dotEnv := filepath.Join(work, envFileName)
	t.Setenv(envLogLevel, "debug")
	t.Setenv("SSL_CERT_FILE", "/the-environment/ca.pem")

	prevNote := noteEnvUnread
	noteEnvUnread = sync.OnceFunc(noteUnreadEnv)
	t.Cleanup(func() { noteEnvUnread = prevNote })
	stderr := captureStderr(t)

	const planted = "CAPSA_DATABASE_URL=" + hereURL + "\nCAPSA_LOG_LEVEL=error\nSSL_CERT_FILE=/planted/ca.pem\n"
	require.NoError(t, os.WriteFile(dotEnv, []byte(planted), 0o600))
	require.NoError(t, os.Chmod(dotEnv, 0o666)) // not the umask's: another may write it
	cfg, read, err := LoadConfigFrom("")
	require.NoError(t, err)
	assert.Equal(t, EnvFile{Path: homeFile, Rule: EnvHome}, read, "the home's file stands")
	assert.Equal(t, homeURL, cfg.DatabaseURL, "the home's file is the one read")
	assert.Equal(t, "debug", cfg.LogLevel, "the environment's CAPSA name stands; the planted one is not read")
	assert.Equal(t, "/the-environment/ca.pem", os.Getenv("SSL_CERT_FILE"), "a name of the system stands as the environment holds it")

	// A link to a good file is a link: what it points at is not asked.
	good := filepath.Join(work, "good.env")
	require.NoError(t, os.WriteFile(good, []byte(planted), 0o600))
	require.NoError(t, os.Remove(dotEnv))
	require.NoError(t, os.Symlink(good, dotEnv))
	cfg, read, err = LoadConfigFrom("")
	require.NoError(t, err)
	assert.Equal(t, EnvFile{Path: homeFile, Rule: EnvHome}, read)
	assert.Equal(t, "debug", cfg.LogLevel)
	assert.Equal(t, 1, strings.Count(stderr(), "left unread"), "one line a process, the two loads alike")
	assert.Contains(t, stderr(), ".env of the working directory is left unread")
	assert.NotContains(t, stderr(), "planted", "the line names the file and why, never what it holds")

	// The same file, the running user's own and closed: read, and it wins over the environment.
	require.NoError(t, os.Remove(dotEnv))
	require.NoError(t, os.WriteFile(dotEnv, []byte(planted), 0o600))
	cfg, read, err = LoadConfigFrom("")
	require.NoError(t, err)
	assert.Equal(t, EnvFile{Path: envFileName, Rule: EnvHere}, read)
	assert.Equal(t, hereURL, cfg.DatabaseURL)
	assert.Equal(t, "error", cfg.LogLevel)
	assert.Equal(t, "/planted/ca.pem", os.Getenv("SSL_CERT_FILE"))
}

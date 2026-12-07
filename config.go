// Package capsa wires the server together: its configuration, the HTTP
// routes (the MCP endpoint, the admin API, health) and the indexing worker.
//
// capsa is a memory and knowledge base for AI agents: OKF v0.3 bundles in
// HelixDB, search by meaning and by words over MCP, bearer tokens with
// scopes, and an audit and query log. Nothing is hosted but the database:
// the binary carries its schema — the indexes it builds at every start — and
// talks to one HelixDB server. It stores plaintext; the database's
// protection is the operator's (SECURITY.md).
//
// Settings come from the environment with the CAPSA_ prefix, or from an env
// file that wins over it. A local embeddings endpoint needs no API key.
package capsa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Defaults. The embeddings model is pplx-embed-v2 at its own width — the
// owner's decision of 2026-12-06 (docs/journal/040), against the rule of a
// default: open weights under MIT, the same vectors from a host of one's own
// and from the hosted service, the fastest of the line-up, about a cent a
// million tokens, for four questions of 70 under the former default,
// qwen/qwen3-embedding-8b, which stays a setting away. A local endpoint sets
// its own.
const (
	defaultEmbeddingsModel       = "perplexity/pplx-embed-v2-context-0.6b"
	defaultEmbeddingsInputType   = true
	defaultHTTPAddr              = "127.0.0.1:8116"
	defaultIndexInterval         = 2 * time.Minute
	defaultTaskLease             = 900 * time.Second
	defaultQueryLogRetentionDays = 30
	maxQueryLogRetentionDays     = 3650
	qwenQueryInstruction         = "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery: "
	// qwenFamily spells the Qwen3 embedding models as their names do, on any
	// provider: qwen/qwen3-embedding-8b, Qwen/Qwen3-Embedding-4B, and the
	// Ollama tag qwen3-embedding:0.6b.
	qwenFamily = "qwen3-embedding"
	// maxTimeoutSeconds is the longest a request's time can be and still be
	// a Duration: past it the seconds would wrap around, into a negative
	// time the provider would read as the default.
	maxTimeoutSeconds = math.MaxInt64 / int64(time.Second)
	// What CAPSA_EMBEDDINGS_DIM takes: the width of the model's vectors, from
	// minEmbeddingsDim to maxEmbeddingsDim.
	minEmbeddingsDim = 64
	maxEmbeddingsDim = 4096
)

// VectorDim is the shipped width of an embedding vector: 1024, the default
// model's own, what the provider is asked for when CAPSA_EMBEDDINGS_DIM is
// unset. The width of a graph is the configured model's — the two vector
// indexes are built at it — and a change of it is a change of model: every
// vector is made again by `capsa index`, at another width than the shipped one.
const VectorDim = store.VectorDim

// queryInstructionOf is the instruction the queries sent to a model need
// when the setting is left to capsa: the Qwen3 embedding instruction for a
// model of that family (by its name), none for any other model. capsa knows
// of no other model that takes one, and a wrong instruction in front of a
// query is worse than none: it used to be Qwen's, for every model, unless
// the user knew to set CAPSA_EMBEDDINGS_QUERY_INSTRUCTION to nothing.
func queryInstructionOf(model string) string {
	if strings.Contains(strings.ToLower(model), qwenFamily) {
		return qwenQueryInstruction
	}
	return ""
}

// Config is every setting of the server.
type Config struct {
	// HelixURL is the HelixDB server capsa talks to (CAPSA_HELIX_URL):
	// http(s)://host[:port]. HelixAPIKey is the bearer key of an
	// authenticating proxy in front of it (CAPSA_HELIX_API_KEY); empty for a
	// server reached directly — a self-hosted HelixDB has no authentication.
	HelixURL    string
	HelixAPIKey string
	// HTTPAddr is where the server listens (CAPSA_HTTP_ADDR). Loopback by
	// default: expose it deliberately, behind TLS.
	HTTPAddr string
	// LogLevel is debug, info, warn or error; LogFormat is text or json.
	LogLevel  string
	LogFormat string
	// EmbeddingsBaseURL is an OpenAI-compatible /embeddings base: a hosted
	// provider or a local one (TEI, Ollama's OpenAI-compatible endpoint).
	// Empty disables vector search: the server searches by words only.
	// EmbeddingsAPIKey is empty for a local endpoint.
	EmbeddingsBaseURL string
	EmbeddingsAPIKey  string
	EmbeddingsModel   string
	// EmbeddingsDim is the width of the model's vectors
	// (CAPSA_EMBEDDINGS_DIM): the width the provider is asked for, the two
	// vector indexes are built at and every stored vector has. Zero, or
	// unset: the shipped VectorDim. From 64 to 4096.
	EmbeddingsDim              int
	EmbeddingsQueryInstruction string
	EmbeddingsDocPrefix        string
	// EmbeddingsInputType sends input_type query/document (Perplexity needs it).
	EmbeddingsInputType bool
	// EmbeddingsFallbackURL is a second OpenAI-compatible /embeddings base
	// that is asked when the first fails in a way that can change — a
	// connection error, a timeout, a rate limit, a server error — once per
	// call. It serves the same model, with its own key
	// (CAPSA_EMBEDDINGS_FALLBACK_API_KEY). Empty: no failover.
	EmbeddingsFallbackURL string
	// EmbeddingsFallbackAPIKey is the second endpoint's key; empty for a
	// local one.
	EmbeddingsFallbackAPIKey string
	// EmbeddingsDataCollection is "deny" to send OpenRouter's
	// provider.data_collection "deny" with every embeddings call — the text
	// goes only to providers that do not collect user data — or empty to
	// send nothing. Opt-in by setting, not by host: another endpoint may
	// refuse a field it does not know. A request to the providers, not a
	// guarantee.
	EmbeddingsDataCollection string
	// EmbeddingsTimeout is how long one embeddings request gets, the whole
	// exchange from the call to the last byte of the answer
	// (CAPSA_EMBEDDINGS_TIMEOUT_SECONDS; 0: the default of 30 s). Both
	// endpoints get it. A request that runs out of it has its batch split in
	// halves down to one text, so a slow model still embeds a few chunks
	// where it cannot embed sixty-four; and a request that goes nowhere
	// holds a write this long. Journal 022 is the record.
	EmbeddingsTimeout time.Duration
	// EmbeddingsRecipe is what text a chunk is embedded as: service.RecipeV2
	// (the default, also when empty) the concept's title before the chunk's
	// text; service.RecipeV1 the breadcrumb and the text. A vector's identity
	// is the model and the recipe: a switch makes every vector again.
	EmbeddingsRecipe string
	// FTSNorm is the word search's opt-in normalisation (CAPSA_FTS_NORM=1):
	// a chunk's heading and text are normalised at the write into
	// `text_norm`, under an index of its own, and the word search reads that
	// property. Off, the word search reads a chunk's `text` as the engine
	// tokenises it.
	FTSNorm bool
	// IndexInterval is how often the worker embeds chunks left pending and
	// releases the task leases that ran out.
	IndexInterval time.Duration
	// TaskLease is how long a claim holds a task (CAPSA_TASK_LEASE_SECONDS;
	// 0: the default of 15 minutes).
	TaskLease time.Duration
	// QueryLogRetentionDays is how many days the query log keeps a logged
	// search (CAPSA_QUERYLOG_RETENTION_DAYS; defaultQueryLogRetentionDays by
	// default): the worker folds the log's rows into the statistics' counters
	// and deletes the folded rows older than this. 0 keeps every row — the
	// fold still runs, for the statistics need it — and a Config built by
	// hand at zero keeps every row too.
	QueryLogRetentionDays int
	// RerankBaseURL is the base of a rerank endpoint: OpenRouter
	// (https://openrouter.ai/api/v1, model qwen/qwen3-reranker or
	// voyage/rerank-3-lite), Voyage, Cohere, Jina, or a local vLLM / Text
	// Embeddings Inference. Empty: no reranker, the search order stands.
	// RerankModel is the provider's model name; RerankAPI selects the
	// request shape (generic, voyage, cohere) and is inferred from the host
	// when empty.
	RerankBaseURL string
	RerankAPIKey  string
	RerankModel   string
	RerankAPI     string
	// RerankCandidates is how many concepts the reranker sees — the best
	// chunk of each (0 = 20).
	RerankCandidates int
	// RerankMinScore drops reranked hits below this relevance (0: keep all).
	RerankMinScore float32
	// InstructionsFile names a file whose text replaces the MCP server's
	// default instructions (CAPSA_INSTRUCTIONS_FILE): what capsa is and how
	// to pick a tool, read by every client. Empty: the built-in text.
	InstructionsFile string
	// MaxResultBytes bounds every MCP tool answer, as JSON
	// (CAPSA_MCP_MAX_RESULT_BYTES; 0: mcp.DefaultMaxResultBytes). A longer
	// answer is cut and says so, with the way to fetch the rest.
	MaxResultBytes int
	// Tools is the MCP tool groups the server exposes (CAPSA_TOOLS): a
	// subset of mcp.AllGroups. Empty: all of them. memory is always on.
	Tools []string
}

// Limits of the MCP settings. Instructions go into every client's context,
// so a file is bounded; a budget under a kibibyte leaves no room for an
// answer's own fields.
const (
	maxInstructionsBytes = 16 << 10
	minMaxResultBytes    = 1024
)

// LoadConfig reads the settings from the environment and, when it exists,
// from the env file (which wins).
func LoadConfig(envFile string) (Config, error) {
	if envFile == "" {
		envFile = ".env"
	}
	if _, err := os.Stat(envFile); err == nil {
		if err := godotenv.Overload(envFile); err != nil {
			return Config{}, fmt.Errorf("env file %s: %w", envFile, err)
		}
	}
	cfg := defaultConfig()
	// The reads keep the settings' order: with two settings invalid at once,
	// the first is the one the error names, as it always has.
	for _, read := range []func(*Config) error{
		(*Config).readMCP,
		(*Config).readEmbeddings,
		(*Config).readSearch,
		(*Config).readWorker,
		(*Config).readRerank,
	} {
		if err := read(&cfg); err != nil {
			return cfg, err
		}
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// defaultConfig is the configuration before the per-setting reads: every
// default the environment may override, with the ones it names read into it.
func defaultConfig() Config {
	model := envOr("CAPSA_EMBEDDINGS_MODEL", defaultEmbeddingsModel)
	return Config{
		HelixURL:                   strings.TrimSpace(os.Getenv("CAPSA_HELIX_URL")),
		HelixAPIKey:                strings.TrimSpace(os.Getenv("CAPSA_HELIX_API_KEY")),
		HTTPAddr:                   envOr("CAPSA_HTTP_ADDR", defaultHTTPAddr),
		LogLevel:                   envOr("CAPSA_LOG_LEVEL", "info"),
		LogFormat:                  envOr("CAPSA_LOG_FORMAT", "text"),
		EmbeddingsBaseURL:          strings.TrimSpace(os.Getenv("CAPSA_EMBEDDINGS_BASE_URL")),
		EmbeddingsAPIKey:           os.Getenv("CAPSA_EMBEDDINGS_API_KEY"),
		EmbeddingsModel:            model,
		EmbeddingsQueryInstruction: envInstruction("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", queryInstructionOf(model)),
		EmbeddingsDocPrefix:        os.Getenv("CAPSA_EMBEDDINGS_DOC_PREFIX"),
		EmbeddingsInputType:        defaultEmbeddingsInputType,
		EmbeddingsDataCollection:   strings.TrimSpace(os.Getenv("CAPSA_EMBEDDINGS_DATA_COLLECTION")),
		EmbeddingsFallbackURL:      strings.TrimSpace(os.Getenv("CAPSA_EMBEDDINGS_FALLBACK_URL")),
		EmbeddingsFallbackAPIKey:   os.Getenv("CAPSA_EMBEDDINGS_FALLBACK_API_KEY"),
		EmbeddingsTimeout:          embed.DefaultTimeout,
		EmbeddingsRecipe:           envOr("CAPSA_EMBEDDINGS_RECIPE", service.RecipeV2),
		IndexInterval:              defaultIndexInterval,
		TaskLease:                  defaultTaskLease,
		QueryLogRetentionDays:      defaultQueryLogRetentionDays,
		RerankBaseURL:              strings.TrimSpace(os.Getenv("CAPSA_RERANK_BASE_URL")),
		RerankAPIKey:               os.Getenv("CAPSA_RERANK_API_KEY"),
		RerankModel:                strings.TrimSpace(os.Getenv("CAPSA_RERANK_MODEL")),
		RerankAPI:                  strings.TrimSpace(os.Getenv("CAPSA_RERANK_API")),
		RerankCandidates:           defaultRerankCandidates,
		InstructionsFile:           strings.TrimSpace(os.Getenv("CAPSA_INSTRUCTIONS_FILE")),
		MaxResultBytes:             mcp.DefaultMaxResultBytes,
	}
}

// readMCP reads the MCP answers' settings: the byte budget and the tool
// groups.
func (c *Config) readMCP() error {
	var err error
	if c.MaxResultBytes, err = intEnv("CAPSA_MCP_MAX_RESULT_BYTES", mcp.DefaultMaxResultBytes); err != nil {
		return err
	}
	if c.Tools, err = mcp.ParseGroups(os.Getenv("CAPSA_TOOLS")); err != nil {
		return fmt.Errorf("CAPSA_TOOLS: %w", err)
	}
	return nil
}

// readEmbeddings reads the provider's settings: the vectors' width, how long
// one request gets, and the input_type flag.
func (c *Config) readEmbeddings() error {
	var err error
	if c.EmbeddingsDim, err = intEnv("CAPSA_EMBEDDINGS_DIM", VectorDim); err != nil {
		return err
	}
	// A request's time is a length, like the task lease: zero or a negative
	// one is not a default but a mistake, and is refused as such. A Config
	// built by hand may leave it at zero (Validate); the provider takes the
	// default then.
	timeout, err := intEnv("CAPSA_EMBEDDINGS_TIMEOUT_SECONDS", int(embed.DefaultTimeout.Seconds()))
	if err != nil {
		return err
	}
	switch {
	case timeout < 1:
		return fmt.Errorf("CAPSA_EMBEDDINGS_TIMEOUT_SECONDS must be at least 1, got %d", timeout)
	case int64(timeout) > maxTimeoutSeconds:
		return fmt.Errorf("CAPSA_EMBEDDINGS_TIMEOUT_SECONDS must be at most %d, got %d", maxTimeoutSeconds, timeout)
	}
	c.EmbeddingsTimeout = time.Duration(timeout) * time.Second
	if v := os.Getenv("CAPSA_EMBEDDINGS_INPUT_TYPE"); v != "" {
		if c.EmbeddingsInputType, err = strconv.ParseBool(v); err != nil {
			return fmt.Errorf("CAPSA_EMBEDDINGS_INPUT_TYPE must be a boolean, got %q", v)
		}
	}
	return nil
}

// readSearch reads the word search's opt-in normalisation.
func (c *Config) readSearch() error {
	if v := os.Getenv("CAPSA_FTS_NORM"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("CAPSA_FTS_NORM must be a boolean, got %q", v)
		}
		c.FTSNorm = b
	}
	return nil
}

// readWorker reads the settings of the worker's passes: the interval, the
// task lease — like the request time, a length or a mistake — and the query
// log's retention in days.
func (c *Config) readWorker() error {
	var err error
	if c.IndexInterval, err = durationEnv("CAPSA_INDEX_INTERVAL_SECONDS", defaultIndexInterval); err != nil {
		return err
	}
	// A lease is a length: zero or a negative one is not a default but a
	// mistake, and it is refused as such (unlike the interval's).
	lease, err := intEnv("CAPSA_TASK_LEASE_SECONDS", int(defaultTaskLease.Seconds()))
	if err != nil {
		return err
	}
	if lease <= 0 {
		return fmt.Errorf("CAPSA_TASK_LEASE_SECONDS must be greater than 0, got %d", lease)
	}
	c.TaskLease = time.Duration(lease) * time.Second
	// The retention is a number of days, 0 among them: every row is kept.
	days, err := intEnv("CAPSA_QUERYLOG_RETENTION_DAYS", defaultQueryLogRetentionDays)
	if err != nil {
		return err
	}
	c.QueryLogRetentionDays = days
	return c.validateRetention()
}

// readRerank reads the reranker's settings: the candidates it sees and the
// floor under which a reranked hit is dropped.
func (c *Config) readRerank() error {
	candidates, err := intEnv("CAPSA_RERANK_CANDIDATES", defaultRerankCandidates)
	if err != nil {
		return err
	}
	if candidates > 0 {
		c.RerankCandidates = candidates
	}
	if v := strings.TrimSpace(os.Getenv("CAPSA_RERANK_MIN_SCORE")); v != "" {
		f, err := strconv.ParseFloat(v, 32)
		if err != nil || f < 0 || f > 1 {
			return fmt.Errorf("CAPSA_RERANK_MIN_SCORE must be a number from 0 to 1, got %q", v)
		}
		c.RerankMinScore = float32(f)
	}
	return nil
}

// durationEnv reads a setting in seconds: zero or a negative value keeps
// the default, a value that is not an integer is refused.
func durationEnv(name string, fallback time.Duration) (time.Duration, error) {
	n, err := intEnv(name, int(fallback.Seconds()))
	if err != nil {
		return 0, err
	}
	if n <= 0 {
		return fallback, nil
	}
	return time.Duration(n) * time.Second, nil
}

// Validate refuses a configuration the server cannot run with.
func (c *Config) Validate() error {
	if err := c.validateDatabase(); err != nil {
		return err
	}
	if err := c.validateEmbeddings(); err != nil {
		return err
	}
	if err := c.validateLogLevel(); err != nil {
		return err
	}
	if err := c.validateLogFormat(); err != nil {
		return err
	}
	if err := c.validateLease(); err != nil {
		return err
	}
	if err := c.validateRetention(); err != nil {
		return err
	}
	if err := c.validateMCP(); err != nil {
		return err
	}
	_, err := c.NewReranker()
	return err
}

// validateDatabase: the graph's address is required and must be an http(s)
// URL with a host, and the vectors' width is in the range a provider takes.
func (c *Config) validateDatabase() error {
	if c.HelixURL == "" {
		return errors.New("CAPSA_HELIX_URL is required (http://host:6969, the HelixDB server)")
	}
	if err := httpURL(c.HelixURL); err != nil {
		return fmt.Errorf("CAPSA_HELIX_URL must be an http(s) URL with a host, got %q", maskURL(c.HelixURL))
	}
	if c.EmbeddingsDim != 0 && (c.EmbeddingsDim < minEmbeddingsDim || c.EmbeddingsDim > maxEmbeddingsDim) {
		return fmt.Errorf("CAPSA_EMBEDDINGS_DIM must be from %d to %d, got %d", minEmbeddingsDim, maxEmbeddingsDim, c.EmbeddingsDim)
	}
	return nil
}

// validateEmbeddings: the first endpoint and its fallback, and the recipe a
// chunk's vector is made by.
func (c *Config) validateEmbeddings() error {
	if err := c.validateEmbeddingsEndpoint(); err != nil {
		return err
	}
	if err := c.validateRecipe(); err != nil {
		return err
	}
	return c.validateFallback()
}

// validateEmbeddingsEndpoint: the endpoint is an http(s) URL, a key asks for
// a model, data_collection is deny or nothing, and a request's time is a
// length.
func (c *Config) validateEmbeddingsEndpoint() error {
	if c.EmbeddingsBaseURL != "" {
		if err := httpURL(c.EmbeddingsBaseURL); err != nil {
			return fmt.Errorf("CAPSA_EMBEDDINGS_BASE_URL must be an http(s) URL, got %q", c.EmbeddingsBaseURL)
		}
		if c.EmbeddingsAPIKey != "" && strings.TrimSpace(c.EmbeddingsModel) == "" {
			return errors.New("CAPSA_EMBEDDINGS_MODEL is required when an API key is set")
		}
	}
	if c.EmbeddingsDataCollection != "" && c.EmbeddingsDataCollection != embed.DenyDataCollection {
		return fmt.Errorf("CAPSA_EMBEDDINGS_DATA_COLLECTION must be %q or empty, got %q", embed.DenyDataCollection, c.EmbeddingsDataCollection)
	}
	// Zero is the default: a Config built by hand needs no timeout.
	if c.EmbeddingsTimeout < 0 {
		return fmt.Errorf("CAPSA_EMBEDDINGS_TIMEOUT_SECONDS must be at least 1, got %d", int(c.EmbeddingsTimeout.Seconds()))
	}
	return nil
}

// validateRecipe: the recipe a chunk is embedded as is one of the two.
func (c *Config) validateRecipe() error {
	if c.EmbeddingsRecipe != "" && c.EmbeddingsRecipe != service.RecipeV1 && c.EmbeddingsRecipe != service.RecipeV2 {
		return fmt.Errorf("CAPSA_EMBEDDINGS_RECIPE must be %q or %q, got %q", service.RecipeV1, service.RecipeV2, c.EmbeddingsRecipe)
	}
	return nil
}

// validateFallback: a fallback needs a first endpoint, its own address and
// that address as an http(s) URL.
func (c *Config) validateFallback() error {
	if c.EmbeddingsFallbackURL == "" && c.EmbeddingsFallbackAPIKey == "" {
		return nil
	}
	if c.EmbeddingsBaseURL == "" {
		return errors.New("CAPSA_EMBEDDINGS_FALLBACK_URL is set but CAPSA_EMBEDDINGS_BASE_URL is not: a fallback needs a first endpoint")
	}
	if c.EmbeddingsFallbackURL == "" {
		return errors.New("CAPSA_EMBEDDINGS_FALLBACK_API_KEY is set but CAPSA_EMBEDDINGS_FALLBACK_URL is not")
	}
	if err := httpURL(c.EmbeddingsFallbackURL); err != nil {
		return fmt.Errorf("CAPSA_EMBEDDINGS_FALLBACK_URL must be an http(s) URL, got %q", c.EmbeddingsFallbackURL)
	}
	return nil
}

// validateLogLevel: empty is the default.
func (c *Config) validateLogLevel() error {
	switch c.LogLevel {
	case "", "debug", "info", "warn", "error":
		return nil
	default:
		return fmt.Errorf("CAPSA_LOG_LEVEL must be debug, info, warn or error, got %q", c.LogLevel)
	}
}

// validateLogFormat: empty is the default.
func (c *Config) validateLogFormat() error {
	switch c.LogFormat {
	case "", "text", "json":
		return nil
	default:
		return fmt.Errorf("CAPSA_LOG_FORMAT must be text or json, got %q", c.LogFormat)
	}
}

// validateLease: a lease is a length; empty or zero is the default a Config
// built by hand needs.
func (c *Config) validateLease() error {
	if c.TaskLease < 0 {
		return fmt.Errorf("CAPSA_TASK_LEASE_SECONDS must be greater than 0, got %d", int(c.TaskLease.Seconds()))
	}
	return nil
}

// validateRetention: the query log's retention is a number of days from 0 —
// every row is kept — to ten years; outside is a mistake, loaded or built
// by hand, and is refused as the lease's is.
func (c *Config) validateRetention() error {
	if c.QueryLogRetentionDays < 0 || c.QueryLogRetentionDays > maxQueryLogRetentionDays {
		return fmt.Errorf("CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to %d, got %d", maxQueryLogRetentionDays, c.QueryLogRetentionDays)
	}
	return nil
}

// validateMCP: the answers' byte budget, the instructions file, and the tool
// groups a Config built by hand names too.
func (c *Config) validateMCP() error {
	// Empty or zero is the default: a Config built by hand needs neither.
	if c.MaxResultBytes != 0 && c.MaxResultBytes < minMaxResultBytes {
		return fmt.Errorf("CAPSA_MCP_MAX_RESULT_BYTES must be at least %d, got %d", minMaxResultBytes, c.MaxResultBytes)
	}
	if _, err := c.InstructionsText(); err != nil {
		return err
	}
	if _, err := mcp.ParseGroups(strings.Join(c.Tools, ",")); err != nil {
		return fmt.Errorf("CAPSA_TOOLS: %w", err)
	}
	return nil
}

// InstructionsText is the MCP server's instructions: the file named by
// CAPSA_INSTRUCTIONS_FILE, or "" when none is set (the server then uses its
// built-in text). An empty file is a mistake, not a way to say nothing: the
// instructions are how a client learns to pick a tool.
func (c *Config) InstructionsText() (string, error) {
	if c.InstructionsFile == "" {
		return "", nil
	}
	raw, err := os.ReadFile(c.InstructionsFile) // #nosec G703 -- the operator's file, read-only
	if err != nil {
		return "", fmt.Errorf("CAPSA_INSTRUCTIONS_FILE: %w", err)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "", fmt.Errorf("CAPSA_INSTRUCTIONS_FILE: %s is empty", c.InstructionsFile)
	}
	if len(text) > maxInstructionsBytes {
		return "", fmt.Errorf("CAPSA_INSTRUCTIONS_FILE: %s is %d bytes, at most %d", c.InstructionsFile, len(text), maxInstructionsBytes)
	}
	return text, nil
}

// defaultRerankCandidates is what the benchmark settled on: the reranker
// sees the best chunk of each of the first 20 concepts.
const defaultRerankCandidates = 20

// NewReranker builds the reranker of the configuration; nil (and no error)
// when no endpoint is set.
func (c *Config) NewReranker() (rerank.Provider, error) {
	p, err := rerank.New(&rerank.Config{BaseURL: c.RerankBaseURL, APIKey: c.RerankAPIKey, Model: c.RerankModel, API: rerank.API(c.RerankAPI)})
	if err != nil {
		return nil, fmt.Errorf("CAPSA_RERANK_BASE_URL: %w", err)
	}
	return p, nil
}

// NewClient opens the connection to the configured HelixDB server. Nothing
// is sent: Reach and Ensure are the first calls (NewRepo, the doctor).
func (c *Config) NewClient() (*helixdb.Client, error) {
	var opts []helixdb.Option
	if c.HelixAPIKey != "" {
		opts = append(opts, helixdb.WithAPIKey(c.HelixAPIKey))
	}
	client, err := helixdb.New(c.HelixURL, opts...)
	if err != nil {
		// The client's error quotes the address as it was given, and the
		// address may carry a password: capsa's word is the masked one.
		return nil, fmt.Errorf("CAPSA_HELIX_URL: %w (%s)", helixdb.ErrInvalidURL, maskURL(c.HelixURL))
	}
	return client, nil
}

// NewRepo returns the repository over the client, once the graph has its
// indexes: the check every process makes at its start — serve, mcp, import,
// index — rather than at the first request, where it would surface as an
// error in a handler. A missing index is built here; one that exists with
// another definition, or a build the server blocks, is refused with the
// doctor's own words (a *helixdb.DefinitionConflictError, an
// *helixdb.IndexBuildError). The indexes and the repository take the
// configured width (VectorWidth). A nil client keeps today's meaning: a
// Config built by hand in a test, whose repository is built over the
// harness's client by the test.
func (c *Config) NewRepo(ctx context.Context, client *helixdb.Client) (*store.Repo, error) {
	return c.NewRepoAt(ctx, client, c.VectorWidth())
}

// NewRepoAt is NewRepo at a width of the caller's: the provider's, where a
// caller has resolved one — the server, whose provider may be the one a
// test injected. The repository stores, searches and ranks vectors of that
// width alone; width 0 is no provider's.
func (c *Config) NewRepoAt(ctx context.Context, client *helixdb.Client, width uint) (*store.Repo, error) {
	repo := store.NewDim(client, width)
	if client != nil {
		var optIn []helixdb.Index
		if c.FTSNorm {
			optIn = append(optIn, helixdb.NormalisedIndex())
		}
		if _, err := client.EnsureWith(ctx, width, optIn...); err != nil {
			return nil, err //nolint:wrapcheck // the error is the doctor's own ("index …: …": what is missing and the fix); a prefix here hid it
		}
	}
	// The word search's normalisation is read by a write and by a search
	// alike: it is set here, before the first request.
	repo.SetNormalisedWords(c.FTSNorm)
	return repo, nil
}

// VectorWidth is the width the vector indexes are built at: the configured
// provider's (width), and none without a provider — the two indexes exist
// only once a width is known.
func (c *Config) VectorWidth() uint {
	if c.EmbeddingsBaseURL == "" {
		return 0
	}
	return uint(c.width())
}

// VectorIdentity is what a vector the configured provider makes is recorded
// with and ranked by (service.VectorIdentity): the model's name, the recipe
// under v2 and the width at any other width than 1024 and the shipped one.
// "" without a
// provider. It is the doctor's word for the vectors that wait.
func (c *Config) VectorIdentity() string {
	return service.VectorIdentity(c.EmbeddingsModel, c.EmbeddingsRecipe == service.RecipeV2, c.width())
}

// width is the width of the configured provider's vectors:
// CAPSA_EMBEDDINGS_DIM, or the shipped VectorDim when it is unset — the
// request asks for it and the answer must be that wide.
func (c *Config) width() int {
	if c.EmbeddingsDim <= 0 {
		return VectorDim
	}
	return c.EmbeddingsDim
}

// maskURL is a URL with its password replaced by ***, for an error, a log
// line or a report: the address may carry one. The rest of the address is
// written as it was given; a URL that does not parse is not echoed at all.
func maskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(not a URL)"
	}
	if _, ok := u.User.Password(); !ok {
		return raw
	}
	if i := strings.Index(raw, u.User.String()); i >= 0 {
		return raw[:i] + url.User(u.User.Username()).String() + ":***" + raw[i+len(u.User.String()):]
	}
	// The password was percent-encoded in the address: the masked form is
	// written as a URL encodes it, and still says nothing of the password.
	u.User = url.UserPassword(u.User.Username(), "***")
	return u.String()
}

// NewLogger builds the process logger from the configured level and format.
func (c *Config) NewLogger() *slog.Logger {
	var level slog.Level
	if err := level.UnmarshalText([]byte(c.LogLevel)); err != nil {
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}
	if c.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

// httpURL says whether a string is an http or https URL with a host.
func httpURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("not an http(s) URL")
	}
	return nil
}

// NewService builds the service every door shares — the server's and the
// CLI's (`capsa mcp`, `capsa index`, `capsa lint --slug` …) — from the
// loaded settings: the reranker with its candidates and floor, and the task
// lease. One construction, so that a search or a claim over stdio is what
// it is over HTTP: the CLI's service used to be built with an empty
// service.Config, and `capsa mcp` searched without the configured reranker
// and claimed with the default lease.
func (c *Config) NewService(repo *store.Repo, provider embed.Provider, logger *slog.Logger) (*service.Service, error) {
	reranker, err := c.NewReranker()
	if err != nil {
		return nil, err
	}
	return service.New(repo, provider, logger, service.Config{
		Reranker: reranker, RerankCandidates: c.RerankCandidates, RerankMinScore: c.RerankMinScore, TaskLease: c.TaskLease,
		EmbeddingsTitleFirst: c.EmbeddingsRecipe == service.RecipeV2,
		NormalisedWords:      c.FTSNorm,
	}), nil
}

// NewProvider builds the embeddings provider: nil (no vector search) when no
// base URL is configured. Its vectors are the configured width (width): the
// request asks for it and the answer must be that wide; an unset dimension
// is the shipped VectorDim.
func (c *Config) NewProvider() (embed.Provider, error) {
	if c.EmbeddingsBaseURL == "" {
		return nil, nil
	}
	cfg := &embed.OpenAIConfig{
		BaseURL:     c.EmbeddingsBaseURL,
		APIKey:      c.EmbeddingsAPIKey,
		Model:       c.EmbeddingsModel,
		Dim:         c.width(),
		QueryPrefix: c.EmbeddingsQueryInstruction,
		DocPrefix:   c.EmbeddingsDocPrefix,
		InputType:   c.EmbeddingsInputType,
		// Set only when asked for: the field is not sent at all otherwise.
		DataCollection: c.EmbeddingsDataCollection,
		// Zero is the client's default (embed.DefaultTimeout).
		Timeout: c.EmbeddingsTimeout,
	}
	openai, err := embed.NewOpenAI(cfg)
	if err != nil {
		return nil, fmt.Errorf("embeddings provider: %w", err)
	}
	var p embed.Provider = openai
	if c.EmbeddingsFallbackURL != "" {
		// The same model, dimensions, prefixes and flags from this one
		// configuration — only the endpoint and its key differ — and one
		// attempt: the fallback is the one more try, not a second client
		// with its own retries.
		second := *cfg
		second.BaseURL, second.APIKey, second.Attempts = c.EmbeddingsFallbackURL, c.EmbeddingsFallbackAPIKey, 1
		backup, err := embed.NewOpenAI(&second)
		if err != nil {
			return nil, fmt.Errorf("embeddings fallback: %w", err)
		}
		host := c.EmbeddingsFallbackURL
		if u, err := url.Parse(c.EmbeddingsFallbackURL); err == nil {
			host = u.Host
		}
		p = embed.NewFailover(p, backup, host)
	}
	// Queries are cached (a repeated search skips the provider's round
	// trip); documents pass through, their vectors being reused where they
	// are stored. The cache holds vectors, never answers, and names the
	// wrapped provider's model.
	return embed.NewCached(p, embed.DefaultQueryCacheEntries), nil
}

func envOr(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

// envInstruction is envOr that keeps an explicitly empty value — a model
// that expects no query instruction gets none — and keeps the value as
// written, cutting only line breaks at its ends. An instruction is a prefix
// put before every query, and its last space is part of it: Qwen3's is
// `Query: ` and the query follows directly, as the built-in default spells
// it. The value used to be trimmed like the others, so an instruction copied
// from the README lost that space — `Query:` then the query, where the
// default gives `Query: ` then the query — and no test read the value back.
func envInstruction(name, fallback string) string {
	v, set := os.LookupEnv(name)
	if !set {
		return fallback
	}
	return strings.Trim(v, "\r\n")
}

func intEnv(name string, fallback int) (int, error) {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback, fmt.Errorf("%s must be an integer, got %q", name, v)
	}
	return n, nil
}

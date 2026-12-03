// Package capsa wires the server together: its configuration, the HTTP
// routes (the MCP endpoint, the admin API, health) and the indexing worker.
//
// capsa is an encrypted memory and knowledge base for AI agents: OKF v0.3
// bundles in PostgreSQL + pgvector, semantic search over MCP, bearer tokens
// with scopes, and an audit and query log. Nothing is hosted but the
// database: the binary carries its schema and talks to any PostgreSQL with
// the pgvector extension.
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
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"github.com/svetlovtech/capsa/internal/database"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Defaults. The embeddings model is the one that won the retrieval benchmark
// of docs/eval, 1024 dimensions through MRL; a local endpoint sets its own.
const (
	defaultEmbeddingsModel     = "qwen/qwen3-embedding-8b"
	defaultEmbeddingsDim       = store.VectorDim
	defaultEmbeddingsInputType = true
	defaultHTTPAddr            = "127.0.0.1:8116"
	defaultIndexInterval       = 2 * time.Minute
	defaultTaskLease           = 900 * time.Second
	qwenQueryInstruction       = "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery: "
	// qwenFamily spells the Qwen3 embedding models as their names do, on any
	// provider: qwen/qwen3-embedding-8b, Qwen/Qwen3-Embedding-4B, and the
	// Ollama tag qwen3-embedding:0.6b.
	qwenFamily = "qwen3-embedding"
	// maxTimeoutSeconds is the longest a request's time can be and still be
	// a Duration: past it the seconds would wrap around, into a negative
	// time the provider would read as the default.
	maxTimeoutSeconds = math.MaxInt64 / int64(time.Second)
)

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
	// DatabaseURL is the PostgreSQL connection string of the capsa database
	// (CAPSA_DATABASE_URL). The database needs the pgvector extension.
	DatabaseURL string
	// HTTPAddr is where the server listens (CAPSA_HTTP_ADDR). Loopback by
	// default: expose it deliberately, behind TLS.
	HTTPAddr string
	// LogLevel is debug, info, warn or error; LogFormat is text or json.
	LogLevel  string
	LogFormat string
	// EmbeddingsBaseURL is an OpenAI-compatible /embeddings base: a hosted
	// provider or a local one (TEI, Ollama's OpenAI-compatible endpoint).
	// Empty disables vector search: the server searches full-text only.
	// EmbeddingsAPIKey is empty for a local endpoint.
	EmbeddingsBaseURL          string
	EmbeddingsAPIKey           string
	EmbeddingsModel            string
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
	// holds a write this long.
	EmbeddingsTimeout time.Duration
	// VectorEFSearch is hnsw.ef_search on every pooled connection: how many
	// candidates the vector index walks per search (CAPSA_VECTOR_EF_SEARCH;
	// default 100, minimum 1). More is a better recall at a slower search.
	// It matters once the index exists — database.VectorIndexMinRows chunks
	// or more; below that every search is an exact scan. Zero in a Config
	// built by hand is the default (Validate); the setting itself refuses a
	// zero (LoadConfig).
	VectorEFSearch int
	// FTSConfig is the PostgreSQL text-search configuration the full-text
	// fallback builds its stored words with and matches a query's words
	// against (CAPSA_FTS_CONFIG): one of the database's, `\\dF` lists them.
	// The default, simple, is the one without a dictionary — a word is kept
	// whole for every language alike and matched by its first five characters
	// as a prefix — so that no language is singled out; an installation in
	// one language can name a configuration that stems it. It is checked
	// against the database at the first connection (NewRepo); a stored
	// vector built under another one is rebuilt by the backfill.
	FTSConfig string
	// IndexInterval is how often the worker embeds chunks left pending and
	// releases the task leases that ran out.
	IndexInterval time.Duration
	// TaskLease is how long a claim holds a task (CAPSA_TASK_LEASE_SECONDS;
	// 0: the default of 15 minutes).
	TaskLease time.Duration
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
	// RerankCandidates is how many of the best hits the reranker sees.
	RerankCandidates int
	// RerankMinScore drops reranked hits below this relevance (0: keep all).
	RerankMinScore float32
	// ContentKey seals the stored content: 32 bytes in base64, from
	// CAPSA_CONTENT_KEY or from the file named by CAPSA_CONTENT_KEY_FILE
	// (which wins). Empty stores plaintext. With a key the full-text search
	// is off: the embedding provider still sees plaintext, the database
	// does not.
	ContentKey string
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
	model := envOr("CAPSA_EMBEDDINGS_MODEL", defaultEmbeddingsModel)
	cfg := Config{
		DatabaseURL:                strings.TrimSpace(os.Getenv("CAPSA_DATABASE_URL")),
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
		VectorEFSearch:             database.DefaultVectorEFSearch,
		IndexInterval:              defaultIndexInterval,
		TaskLease:                  defaultTaskLease,
		RerankBaseURL:              strings.TrimSpace(os.Getenv("CAPSA_RERANK_BASE_URL")),
		RerankAPIKey:               os.Getenv("CAPSA_RERANK_API_KEY"),
		RerankModel:                strings.TrimSpace(os.Getenv("CAPSA_RERANK_MODEL")),
		RerankAPI:                  strings.TrimSpace(os.Getenv("CAPSA_RERANK_API")),
		RerankCandidates:           defaultRerankCandidates,
		InstructionsFile:           strings.TrimSpace(os.Getenv("CAPSA_INSTRUCTIONS_FILE")),
		MaxResultBytes:             mcp.DefaultMaxResultBytes,
	}
	var err error
	if cfg.ContentKey, err = contentKey(); err != nil {
		return cfg, err
	}
	if cfg.MaxResultBytes, err = intEnv("CAPSA_MCP_MAX_RESULT_BYTES", mcp.DefaultMaxResultBytes); err != nil {
		return cfg, err
	}
	if cfg.Tools, err = mcp.ParseGroups(os.Getenv("CAPSA_TOOLS")); err != nil {
		return cfg, fmt.Errorf("CAPSA_TOOLS: %w", err)
	}
	if cfg.EmbeddingsDim, err = intEnv("CAPSA_EMBEDDINGS_DIM", defaultEmbeddingsDim); err != nil {
		return cfg, err
	}
	// A request's time is a length, like the task lease: zero or a negative
	// one is not a default but a mistake, and is refused as such. A Config
	// built by hand may leave it at zero (Validate); the provider takes the
	// default then.
	timeout, err := intEnv("CAPSA_EMBEDDINGS_TIMEOUT_SECONDS", int(embed.DefaultTimeout.Seconds()))
	if err != nil {
		return cfg, err
	}
	switch {
	case timeout < 1:
		return cfg, fmt.Errorf("CAPSA_EMBEDDINGS_TIMEOUT_SECONDS must be at least 1, got %d", timeout)
	case int64(timeout) > maxTimeoutSeconds:
		return cfg, fmt.Errorf("CAPSA_EMBEDDINGS_TIMEOUT_SECONDS must be at most %d, got %d", maxTimeoutSeconds, timeout)
	}
	cfg.EmbeddingsTimeout = time.Duration(timeout) * time.Second
	if v := os.Getenv("CAPSA_EMBEDDINGS_INPUT_TYPE"); v != "" {
		if cfg.EmbeddingsInputType, err = strconv.ParseBool(v); err != nil {
			return cfg, fmt.Errorf("CAPSA_EMBEDDINGS_INPUT_TYPE must be a boolean, got %q", v)
		}
	}
	// A width of zero candidates is not a default but a mistake, and is
	// refused as such; empty is the default.
	if cfg.VectorEFSearch, err = intEnv("CAPSA_VECTOR_EF_SEARCH", database.DefaultVectorEFSearch); err != nil {
		return cfg, err
	}
	if cfg.VectorEFSearch < 1 {
		return cfg, fmt.Errorf("CAPSA_VECTOR_EF_SEARCH must be 1 or more, got %d", cfg.VectorEFSearch)
	}
	if cfg.FTSConfig = envOr("CAPSA_FTS_CONFIG", store.DefaultFTSConfig); !store.ValidFTSConfig(cfg.FTSConfig) {
		return cfg, fmt.Errorf("CAPSA_FTS_CONFIG must be a text-search configuration's name (lowercase letters, digits, underscores), got %q", cfg.FTSConfig)
	}
	if cfg.IndexInterval, err = durationEnv("CAPSA_INDEX_INTERVAL_SECONDS", defaultIndexInterval); err != nil {
		return cfg, err
	}
	// A lease is a length: zero or a negative one is not a default but a
	// mistake, and it is refused as such (unlike the interval's).
	lease, err := intEnv("CAPSA_TASK_LEASE_SECONDS", int(defaultTaskLease.Seconds()))
	if err != nil {
		return cfg, err
	}
	if lease <= 0 {
		return cfg, fmt.Errorf("CAPSA_TASK_LEASE_SECONDS must be greater than 0, got %d", lease)
	}
	cfg.TaskLease = time.Duration(lease) * time.Second
	candidates, err := intEnv("CAPSA_RERANK_CANDIDATES", defaultRerankCandidates)
	if err != nil {
		return cfg, err
	}
	if candidates > 0 {
		cfg.RerankCandidates = candidates
	}
	if v := strings.TrimSpace(os.Getenv("CAPSA_RERANK_MIN_SCORE")); v != "" {
		f, err := strconv.ParseFloat(v, 32)
		if err != nil || f < 0 || f > 1 {
			return cfg, fmt.Errorf("CAPSA_RERANK_MIN_SCORE must be a number from 0 to 1, got %q", v)
		}
		cfg.RerankMinScore = float32(f)
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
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
	if c.DatabaseURL == "" {
		return errors.New("CAPSA_DATABASE_URL is required (postgres://user:password@host:5432/capsa?sslmode=...)")
	}
	if c.EmbeddingsDim != 0 && c.EmbeddingsDim != store.VectorDim {
		return fmt.Errorf("CAPSA_EMBEDDINGS_DIM must be %d (the stored vector size); %d needs a migration first", store.VectorDim, c.EmbeddingsDim)
	}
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
	if c.EmbeddingsFallbackURL != "" || c.EmbeddingsFallbackAPIKey != "" {
		if c.EmbeddingsBaseURL == "" {
			return errors.New("CAPSA_EMBEDDINGS_FALLBACK_URL is set but CAPSA_EMBEDDINGS_BASE_URL is not: a fallback needs a first endpoint")
		}
		if c.EmbeddingsFallbackURL == "" {
			return errors.New("CAPSA_EMBEDDINGS_FALLBACK_API_KEY is set but CAPSA_EMBEDDINGS_FALLBACK_URL is not")
		}
		if err := httpURL(c.EmbeddingsFallbackURL); err != nil {
			return fmt.Errorf("CAPSA_EMBEDDINGS_FALLBACK_URL must be an http(s) URL, got %q", c.EmbeddingsFallbackURL)
		}
	}
	if c.VectorEFSearch < 0 {
		return fmt.Errorf("CAPSA_VECTOR_EF_SEARCH must be 1 or more, got %d", c.VectorEFSearch)
	}
	// Empty is the default: a Config built by hand needs neither.
	if c.FTSConfig == "" {
		c.FTSConfig = store.DefaultFTSConfig
	}
	if !store.ValidFTSConfig(c.FTSConfig) {
		return fmt.Errorf("CAPSA_FTS_CONFIG must be a text-search configuration's name (lowercase letters, digits, underscores), got %q", c.FTSConfig)
	}
	// Empty means the default: a Config built by hand needs neither.
	switch c.LogLevel {
	case "", "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("CAPSA_LOG_LEVEL must be debug, info, warn or error, got %q", c.LogLevel)
	}
	switch c.LogFormat {
	case "", "text", "json":
	default:
		return fmt.Errorf("CAPSA_LOG_FORMAT must be text or json, got %q", c.LogFormat)
	}
	// Empty means the default: a Config built by hand needs neither.
	if c.TaskLease < 0 {
		return fmt.Errorf("CAPSA_TASK_LEASE_SECONDS must be greater than 0, got %d", int(c.TaskLease.Seconds()))
	}
	if _, err := c.NewContentBox(); err != nil {
		return err
	}
	// Empty or zero is the default: a Config built by hand needs neither.
	if c.MaxResultBytes != 0 && c.MaxResultBytes < minMaxResultBytes {
		return fmt.Errorf("CAPSA_MCP_MAX_RESULT_BYTES must be at least %d, got %d", minMaxResultBytes, c.MaxResultBytes)
	}
	if _, err := c.InstructionsText(); err != nil {
		return err
	}
	// A Config built by hand names groups too; nothing means all of them.
	if _, err := mcp.ParseGroups(strings.Join(c.Tools, ",")); err != nil {
		return fmt.Errorf("CAPSA_TOOLS: %w", err)
	}
	_, err := c.NewReranker()
	return err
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
// sees the top 20.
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

// contentKey reads the content key from CAPSA_CONTENT_KEY, or from the file
// named by CAPSA_CONTENT_KEY_FILE when that is set. The file wins: an
// environment variable is spread into every child process a host launches
// (every stdio server an agent starts), while a path is not, and a file
// carries permissions an environment cannot. The file must be readable by its
// owner alone and must not be empty — an empty key would silently turn
// sealing off.
func contentKey() (string, error) {
	path := strings.TrimSpace(os.Getenv("CAPSA_CONTENT_KEY_FILE"))
	if path == "" {
		return strings.TrimSpace(os.Getenv("CAPSA_CONTENT_KEY")), nil
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 { // #nosec G703 -- the key file is the operator's choice, read-only
			return "", fmt.Errorf("CAPSA_CONTENT_KEY_FILE: %s is readable by group or others; chmod 600 it", path)
		}
	}
	raw, err := os.ReadFile(path) // #nosec G703 -- the key file is the operator's choice, read-only
	if err != nil {
		return "", fmt.Errorf("CAPSA_CONTENT_KEY_FILE: %w", err)
	}
	key := strings.TrimSpace(string(raw))
	if key == "" {
		return "", fmt.Errorf("CAPSA_CONTENT_KEY_FILE: %s is empty", path)
	}
	return key, nil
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

// NewContentBox builds the content-sealing box from the configured key; nil
// (and no error) when no key is set.
func (c *Config) NewContentBox() (*store.Box, error) {
	key, err := store.ParseKey(c.ContentKey)
	if err != nil {
		return nil, fmt.Errorf("CAPSA_CONTENT_KEY: %w", err)
	}
	box, err := store.NewBox(key)
	if err != nil {
		return nil, fmt.Errorf("CAPSA_CONTENT_KEY: %w", err)
	}
	return box, nil
}

// NewRepo returns the repository with content sealing configured.
func (c *Config) NewRepo(ctx context.Context, db *pgxpool.Pool) (*store.Repo, error) {
	box, err := c.NewContentBox()
	if err != nil {
		return nil, err
	}
	repo := store.New(db)
	repo.SetBox(box)
	// The text-search configuration is the database's: a name the catalogue
	// does not know is refused here, at the first connection every process
	// makes — serve, mcp, import, index — rather than at the first write,
	// where it would surface as a text-search error in a handler. The default
	// is in every database's pg_catalog and is not asked for; empty, in a
	// Config built by hand, is the default.
	if name := c.FTSConfig; name != "" && name != store.DefaultFTSConfig {
		if err := repo.SetFTSConfig(ctx, name); err != nil {
			return nil, fmt.Errorf("text-search configuration: %w", err)
		}
	}
	return repo, nil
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
	}), nil
}

// NewProvider builds the embeddings provider: nil (no vector search) when no
// base URL is configured. A zero dimension means the stored vector size.
func (c *Config) NewProvider() (embed.Provider, error) {
	if c.EmbeddingsBaseURL == "" {
		return nil, nil
	}
	dim := c.EmbeddingsDim
	if dim == 0 {
		dim = store.VectorDim
	}
	cfg := &embed.OpenAIConfig{
		BaseURL:     c.EmbeddingsBaseURL,
		APIKey:      c.EmbeddingsAPIKey,
		Model:       c.EmbeddingsModel,
		Dim:         dim,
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

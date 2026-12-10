// Package capsa wires the server together: its configuration, the HTTP routes
// and the worker of a memory and knowledge base for AI agents, OKF bundles in
// HelixDB reached over MCP. Nothing is hosted but the database; the data's
// protection is the host's (docs/hardening.md). Settings are CAPSA_* variables.
package capsa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/joho/godotenv"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/usage"
)

// Defaults. The embeddings model is pplx-embed-v2 at its own width; a local
// endpoint sets its own.
const (
	defaultEmbeddingsModel       = "perplexity/pplx-embed-v2-context-0.6b"
	defaultEmbeddingsInputType   = true
	defaultHTTPAddr              = "127.0.0.1:8116"
	defaultIndexInterval         = 2 * time.Minute
	defaultTaskLease             = 900 * time.Second
	defaultQueryLogRetentionDays = 30
	maxQueryLogRetentionDays     = 3650
	qwenQueryInstruction         = "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery: "
	// qwenFamily spells the Qwen3 embedding models as their names do, on any provider.
	qwenFamily = "qwen3-embedding"
	// maxTimeoutSeconds: past it the seconds wrap around, into a negative time the provider reads as the default.
	maxTimeoutSeconds = math.MaxInt64 / int64(time.Second)
	// What CAPSA_EMBEDDINGS_DIM takes: the width of the model's vectors.
	minEmbeddingsDim = 64
	maxEmbeddingsDim = 4096
)

// VectorDim is the shipped width of an embedding vector: the default model's
// own, asked for when CAPSA_EMBEDDINGS_DIM is unset. A change of width makes
// every vector again by `capsa index`.
const VectorDim = store.VectorDim

// The table of named databases. CAPSA_HELIX_DATABASES names every HelixDB server but the home, the one
// CAPSA_HELIX_URL names, which holds the installation — its tokens, users and settings. A database of the
// table is meant for content; nothing is stored in or read from one yet — `capsa config check` alone asks it.
const (
	envHelixDatabases = "CAPSA_HELIX_DATABASES"
	// envDatabaseKeyPrefix: the key of a database behind an authenticating proxy is CAPSA_HELIX_API_KEY_<NAME> —
	// its name in upper case, - as _. CAPSA_HELIX_API_KEY stays the home's.
	envDatabaseKeyPrefix = "CAPSA_HELIX_API_KEY_"
	// homeName is what the database CAPSA_HELIX_URL names is called: the table gives every other one its own name.
	homeName        = "home"
	maxDatabaseName = 32
)

// envDatabaseURL names the home database: a PostgreSQL connection string in the URL form. It may carry a
// password, so it is masked wherever capsa quotes it.
const envDatabaseURL = "CAPSA_DATABASE_URL"

// Database is one HelixDB server of the table, meant for content. The home is not among them.
type Database struct {
	// Name is how a bundle's slug names it: 1 to 32 runes of a-z, 0-9, - and _, and never "home".
	Name string
	// URL is its address, http(s)://host[:port]: no path and no query.
	URL string
	// APIKey is the bearer key of an authenticating proxy in front of it (CAPSA_HELIX_API_KEY_<NAME>);
	// empty for a server reached directly.
	APIKey string
}

// String is a database as a log line or an error may show it: its name and its address masked — never its key,
// under %+v too. GoString keeps %#v to the same.
func (db Database) String() string { return db.Name + "=" + maskURL(db.URL) }

// GoString is String: %#v prints no key either.
func (db Database) GoString() string { return db.String() }

// queryInstructionOf is the instruction the queries need when the setting is
// left to capsa: the Qwen3 embedding instruction for a model of that family,
// none for any other. A wrong instruction in front of a query is worse than none.
func queryInstructionOf(model string) string {
	if strings.Contains(strings.ToLower(model), qwenFamily) {
		return qwenQueryInstruction
	}
	return ""
}

// Config is every setting of the server.
type Config struct {
	// HelixURL is the HelixDB server capsa talks to (CAPSA_HELIX_URL): http(s)://host[:port].
	// HelixAPIKey is the bearer key of an authenticating proxy in front of it; empty for a server reached directly.
	HelixURL    string
	HelixAPIKey string
	// DatabaseURL is the PostgreSQL database capsa opens (CAPSA_DATABASE_URL): a connection string in the URL
	// form, which may carry a password. One of it and HelixURL is named: a process passes one door.
	DatabaseURL string
	// Databases are the other HelixDB servers of the installation (CAPSA_HELIX_DATABASES), in the order named:
	// each meant for content — nothing is stored in or read from one yet — with its key when an
	// authenticating proxy stands in front of it. The home — the server CAPSA_HELIX_URL names, which holds
	// the installation — is not among them; nil when none is named.
	Databases []Database
	// HTTPAddr is where the server listens (CAPSA_HTTP_ADDR): loopback by default, exposed deliberately, behind TLS.
	HTTPAddr string
	// LogLevel is debug, info, warn or error; LogFormat is text or json.
	LogLevel  string
	LogFormat string
	// EmbeddingsBaseURL is an OpenAI-compatible /embeddings base, hosted or local.
	// Empty disables vector search: the server searches by words only. EmbeddingsAPIKey is empty for a local one.
	EmbeddingsBaseURL string
	EmbeddingsAPIKey  string
	EmbeddingsModel   string
	// EmbeddingsDim is the width of the model's vectors (CAPSA_EMBEDDINGS_DIM): the
	// width the provider is asked for and the indexes are built at. Zero, or unset: the shipped VectorDim. From 64 to 4096.
	EmbeddingsDim              int
	EmbeddingsQueryInstruction string
	EmbeddingsDocPrefix        string
	// EmbeddingsInputType sends input_type query/document (Perplexity needs it).
	EmbeddingsInputType bool
	// EmbeddingsFallbackURL is a second OpenAI-compatible /embeddings base, asked
	// once per call when the first fails in a way that can change. It serves the same model, under its own key.
	EmbeddingsFallbackURL string
	// EmbeddingsFallbackAPIKey is the second endpoint's key; empty for a local one.
	EmbeddingsFallbackAPIKey string
	// EmbeddingsDataCollection is "deny" to send OpenRouter's provider.data_collection
	// "deny" with every embeddings call; empty to send nothing. Opt-in by setting, not by host.
	EmbeddingsDataCollection string
	// EmbeddingsTimeout is how long one embeddings request gets, the whole exchange
	// (CAPSA_EMBEDDINGS_TIMEOUT_SECONDS; 0: the default of 30 s). A request that
	// runs out of it has its batch split in halves down to one text.
	EmbeddingsTimeout time.Duration
	// EmbeddingsRecipe is what text a chunk is embedded as: service.RecipeV2 (the
	// default) the concept's title before the text, service.RecipeV1 the breadcrumb
	// and the text. A switch makes every vector again.
	EmbeddingsRecipe string
	// FTSNorm is the word search's opt-in normalisation (CAPSA_FTS_NORM=1): a chunk's
	// words are normalised at the write into `text_norm`, under an index of their own.
	FTSNorm bool
	// UpdateCheck is whether `capsa serve` asks GitHub whether a newer release is
	// out (CAPSA_UPDATE_CHECK=off turns it off): the one call capsa makes on its
	// own to a third party — a GET that carries its version and nothing else.
	UpdateCheck bool
	// IndexInterval is how often the worker embeds chunks left pending and releases the leases that ran out.
	IndexInterval time.Duration
	// TaskLease is how long a claim holds a task (CAPSA_TASK_LEASE_SECONDS; 0: the default of 15 minutes).
	TaskLease time.Duration
	// QueryLogRetentionDays is how many days the query log keeps a logged search:
	// the worker deletes the folded rows older than this. 0 keeps every row.
	QueryLogRetentionDays int
	// RerankBaseURL is the base of a rerank endpoint: OpenRouter, Voyage, Cohere,
	// Jina, or a local vLLM or TEI. Empty: no reranker. RerankModel is the
	// provider's model name; RerankAPI selects the request shape, inferred from the host when empty.
	RerankBaseURL string
	RerankAPIKey  string
	RerankModel   string
	RerankAPI     string
	// RerankWords is whether a configured reranker orders the answer of the word search
	// (CAPSA_RERANK_WORDS: unset or on — on; off — off).
	RerankWords bool
	// RerankVector is whether a configured reranker orders the answer of the vector search
	// (CAPSA_RERANK_VECTOR: unset or off — off; on — on). The two switches are read while
	// RerankBaseURL is set: with no reranker they order nothing.
	RerankVector bool
	// RerankTimeout is how long one reranker call gets, the whole exchange
	// (CAPSA_RERANK_TIMEOUT_SECONDS; 0: the default of 30 s). A call that runs out
	// of it is a failing reranker: the search's own order stands.
	RerankTimeout time.Duration
	// RerankCandidates is how many concepts the reranker sees, the best chunk of each (0 = 20).
	RerankCandidates int
	// RerankMinScore drops reranked hits below this relevance (0: keep all).
	RerankMinScore float32
	// EmbeddingsUSDPerMTok is the price the embeddings' tokens are estimated at, in USD per million
	// (CAPSA_EMBEDDINGS_USD_PER_MTOK): nil when none is named, and then the tokens stand alone. capsa
	// knows no provider's price: the operator names the one to count with. Zero is a price.
	EmbeddingsUSDPerMTok *float64
	// RerankUSDPerMTok is the same for the reranker's tokens (CAPSA_RERANK_USD_PER_MTOK).
	RerankUSDPerMTok *float64
	// InstructionsFile names a file whose text is sent after the MCP server's built-in instructions, the
	// agreement; empty: the agreement alone.
	InstructionsFile string
	// MaxResultBytes bounds every MCP tool answer, as JSON (CAPSA_MCP_MAX_RESULT_BYTES; 0: mcp.DefaultMaxResultBytes).
	MaxResultBytes int
	// Tools is the MCP tool groups the server exposes (CAPSA_TOOLS); empty: all of them, and memory is always on.
	Tools []string
	// Meter counts the calls the provider clients make: made once per process, bound to the repository once it
	// stands, and flushed at the process's end. A Config without one counts nothing.
	Meter *usage.Meter
}

// Limits of the MCP settings: instructions go into every client's context, so a
// file is bounded; a budget under a kibibyte leaves no room for an answer's fields.
const (
	maxInstructionsBytes = 16 << 10
	minMaxResultBytes    = 1024
)

// LoadConfig reads the settings from the environment and, when it exists, from the env file, which wins.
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
	// The reads keep the settings' order: the first invalid one is the one the error names.
	for _, read := range []func(*Config) error{
		(*Config).readDatabases,
		(*Config).readMCP,
		(*Config).readEmbeddings,
		(*Config).readSearch,
		(*Config).readWorker,
		(*Config).readRerank,
		(*Config).readUpdateCheck,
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

// defaultConfig: every default, with the settings the environment names read into it.
func defaultConfig() Config {
	model := envOr("CAPSA_EMBEDDINGS_MODEL", defaultEmbeddingsModel)
	return Config{
		HelixURL:                   strings.TrimSpace(os.Getenv("CAPSA_HELIX_URL")),
		HelixAPIKey:                strings.TrimSpace(os.Getenv("CAPSA_HELIX_API_KEY")),
		DatabaseURL:                strings.TrimSpace(os.Getenv(envDatabaseURL)),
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
		RerankWords:                true,
		RerankTimeout:              rerank.DefaultTimeout,
		RerankCandidates:           defaultRerankCandidates,
		InstructionsFile:           strings.TrimSpace(os.Getenv("CAPSA_INSTRUCTIONS_FILE")),
		MaxResultBytes:             mcp.DefaultMaxResultBytes,
	}
}

// readMCP reads the MCP answers' settings: the byte budget and the tool groups.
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

func (c *Config) readEmbeddings() error {
	var err error
	if c.EmbeddingsDim, err = intEnv("CAPSA_EMBEDDINGS_DIM", VectorDim); err != nil {
		return err
	}
	// A request's time is a length: zero or a negative one is a mistake, and is
	// refused as such. A Config built by hand may leave it at zero; the provider takes the default.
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
	price, err := priceEnv("CAPSA_EMBEDDINGS_USD_PER_MTOK")
	if err != nil {
		return err
	}
	c.EmbeddingsUSDPerMTok = price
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

// readWorker reads the settings of the worker's passes: the interval, the task lease and the query log's retention.
func (c *Config) readWorker() error {
	var err error
	if c.IndexInterval, err = durationEnv("CAPSA_INDEX_INTERVAL_SECONDS", defaultIndexInterval); err != nil {
		return err
	}
	// A lease is a length: zero or a negative one is a mistake, refused as such, unlike the interval's.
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
	price, err := priceEnv("CAPSA_RERANK_USD_PER_MTOK")
	if err != nil {
		return err
	}
	c.RerankUSDPerMTok = price

	// A call's time is a length, read as the embeddings' is: zero or a negative one is a mistake.
	timeout, err := intEnv("CAPSA_RERANK_TIMEOUT_SECONDS", int(rerank.DefaultTimeout.Seconds()))
	if err != nil {
		return err
	}
	switch {
	case timeout < 1:
		return fmt.Errorf("CAPSA_RERANK_TIMEOUT_SECONDS must be at least 1, got %d", timeout)
	case int64(timeout) > maxTimeoutSeconds:
		return fmt.Errorf("CAPSA_RERANK_TIMEOUT_SECONDS must be at most %d, got %d", maxTimeoutSeconds, timeout)
	}
	c.RerankTimeout = time.Duration(timeout) * time.Second
	if c.RerankBaseURL == "" {
		// No reranker: the switches order nothing, so a value of theirs refuses no start.
		return nil
	}
	if c.RerankWords, err = switchEnv("CAPSA_RERANK_WORDS", true); err != nil {
		return err
	}
	c.RerankVector, err = switchEnv("CAPSA_RERANK_VECTOR", false)
	return err
}

// switchEnv reads on or off; unset — or empty, as a compose file passes an unset variable — is the default.
func switchEnv(name string, def bool) (bool, error) {
	v := strings.TrimSpace(os.Getenv(name))
	switch v {
	case "":
		return def, nil
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, fmt.Errorf("%s must be on or off, got %q", name, v)
}

// readUpdateCheck reads whether the server asks GitHub about a newer release: unset or on is on, off is off.
func (c *Config) readUpdateCheck() error {
	switch v := os.Getenv("CAPSA_UPDATE_CHECK"); v {
	case "", "on":
		c.UpdateCheck = true
	case "off":
		c.UpdateCheck = false
	default:
		return fmt.Errorf("CAPSA_UPDATE_CHECK must be on or off, got %q", v)
	}
	return nil
}

// readDatabases reads the table of named databases — name=address, apart by commas — and the key of each.
// Unset or empty: no other database, and a key of the setting's own form is still refused. A refusal names
// the setting and the name, never an address: one may carry a password.
func (c *Config) readDatabases() error {
	c.Databases = nil
	raw := strings.TrimSpace(os.Getenv(envHelixDatabases))
	if raw == "" {
		return c.unnamedDatabaseKeys()
	}
	for i, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		name, address, found := strings.Cut(entry, "=")
		if entry == "" || !found {
			return fmt.Errorf("%s: entry %d is not name=address", envHelixDatabases, i+1)
		}
		c.Databases = append(c.Databases, Database{Name: name, URL: address})
	}
	if err := c.validateDatabases(); err != nil {
		return err
	}
	for i := range c.Databases {
		c.Databases[i].APIKey = strings.TrimSpace(os.Getenv(c.Databases[i].KeySetting()))
	}
	return c.unnamedDatabaseKeys()
}

// validateDatabases: each name, each address and no name twice — by its key's setting, where - and _ are
// one — the rule a load holds, so a Config built by hand is held to it too.
func (c *Config) validateDatabases() error {
	seen := make(map[string]string, len(c.Databases))
	for _, db := range c.Databases {
		if err := databaseName(db.Name); err != nil {
			return fmt.Errorf("%s: %w", envHelixDatabases, err)
		}
		suffix := databaseKeySuffix(db.Name)
		if first, taken := seen[suffix]; taken {
			if first == db.Name {
				return fmt.Errorf("%s: %q is named twice", envHelixDatabases, db.Name)
			}
			// Two names that differ by - for _ would read one key: which of them it opens is not for a person to guess.
			return fmt.Errorf("%s: %q takes the key setting of %q, %s%s: - and _ are one in a key's setting, so one of the two needs another name",
				envHelixDatabases, db.Name, first, envDatabaseKeyPrefix, suffix)
		}
		seen[suffix] = db.Name
		if err := databaseAddress(db.URL); err != nil {
			return fmt.Errorf("%s: %q %w", envHelixDatabases, db.Name, err)
		}
	}
	return nil
}

// databaseName: a database is named by 1 to 32 runes of a-z, 0-9, - and _, and never as the home.
func databaseName(name string) error {
	switch {
	case name == homeName:
		return fmt.Errorf("%q is the database CAPSA_HELIX_URL names: another database takes another name", name)
	case name == "" || len(name) > maxDatabaseName || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "":
		return fmt.Errorf("a name is 1 to 32 runes of a-z, 0-9, - and _, not %s", quotedName(name))
	}
	return nil
}

// quotedName is a name in an error's words when it cannot be an address — letters, digits, spaces, - and _
// alone — and "one of another shape" when it holds anything else: a mistaken name may carry a password.
func quotedName(name string) string {
	other := func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != ' '
	}
	if strings.IndexFunc(name, other) < 0 {
		return strconv.Quote(name)
	}
	return "one of another shape"
}

// databaseAddress: a database's address is read as the home's is — an http(s) URL with a host — and holds
// no path and no query: one server is one graph.
func databaseAddress(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || httpURL(raw) != nil {
		return errors.New("needs an http(s) address with a host")
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("needs an address with no path and no query")
	}
	return nil
}

// databaseKeySuffix is a database's name as the suffix of its key's setting: upper case, - as _.
func databaseKeySuffix(name string) string {
	return strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// KeySetting is the setting that holds the key of the database behind an authenticating proxy:
// CAPSA_HELIX_API_KEY_<NAME>, the name in upper case, - as _.
func (db Database) KeySetting() string { return envDatabaseKeyPrefix + databaseKeySuffix(db.Name) }

// unnamedDatabaseKeys refuses a key that is set for a database the table does not name: a key capsa would
// never send is not left unnoticed. An empty one is no key — as an exported secret nobody set is none.
// The first one, in the order of the alphabet.
func (c *Config) unnamedDatabaseKeys() error {
	var keys []string
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		if suffix, found := strings.CutPrefix(name, envDatabaseKeyPrefix); found && strings.TrimSpace(value) != "" {
			keys = append(keys, suffix)
		}
	}
	slices.Sort(keys)
	for _, suffix := range keys {
		if slices.ContainsFunc(c.Databases, func(db Database) bool { return databaseKeySuffix(db.Name) == suffix }) {
			continue
		}
		return fmt.Errorf("%s%s names no database of %s: a database's key is read under its name, in upper case, - as _",
			envDatabaseKeyPrefix, suffix, envHelixDatabases)
	}
	return nil
}

// isPrice says whether a number is a price: finite and zero or more. NaN, an infinity and a negative are not.
func isPrice(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 }

// priceEnv reads a price in USD per million tokens: unset is nil, zero is a price, and anything that is not a
// finite number of at least zero is refused. capsa owns no price list: the operator names the price the tokens
// are estimated at, and an unset one leaves the tokens alone.
func priceEnv(name string) (*float64, error) {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return nil, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || !isPrice(f) {
		return nil, fmt.Errorf("%s must be a number of USD per million tokens, zero or more, got %q", name, v)
	}
	return &f, nil
}

// durationEnv reads a setting in seconds: zero or a negative value keeps the default.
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
	if err := c.validateDatabases(); err != nil {
		return err
	}
	if err := c.validateDoor(); err != nil {
		return err
	}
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
	// Zero is the default: a Config built by hand needs no timeout.
	if c.RerankTimeout < 0 {
		return fmt.Errorf("CAPSA_RERANK_TIMEOUT_SECONDS must be at least 1, got %d", int(c.RerankTimeout.Seconds()))
	}
	if err := c.validateMCP(); err != nil {
		return err
	}
	if err := c.validatePrices(); err != nil {
		return err
	}
	_, err := c.NewReranker()
	return err
}

// validatePrices: a price is a finite number of at least zero, as at load. A Config built by hand is held to it too.
func (c *Config) validatePrices() error {
	for _, p := range []struct {
		name  string
		price *float64
	}{{"CAPSA_EMBEDDINGS_USD_PER_MTOK", c.EmbeddingsUSDPerMTok}, {"CAPSA_RERANK_USD_PER_MTOK", c.RerankUSDPerMTok}} {
		if p.price != nil && !isPrice(*p.price) {
			return fmt.Errorf("%s must be a number of USD per million tokens, zero or more", p.name)
		}
	}
	return nil
}

// validateDoor: a database is named by one of the two settings, never by both, and a connection string is in the
// form the door opens. Its value is not echoed: one carries a password.
func (c *Config) validateDoor() error {
	if c.DatabaseURL == "" {
		return nil
	}
	if c.HelixURL != "" {
		return errors.New("CAPSA_DATABASE_URL and CAPSA_HELIX_URL are both set: capsa opens one database, so name the one it is to open")
	}
	if err := postgres.CheckURL(c.DatabaseURL); err != nil {
		return fmt.Errorf("CAPSA_DATABASE_URL %w", err)
	}
	return nil
}

// validateDatabase: the graph's address is required and an http(s) URL with a host; the width is in the range a provider takes.
func (c *Config) validateDatabase() error {
	if c.HelixURL == "" && c.DatabaseURL == "" {
		return errors.New("CAPSA_HELIX_URL is required (http://host:6969, the HelixDB server)")
	}
	if c.HelixURL != "" {
		if err := httpURL(c.HelixURL); err != nil {
			return fmt.Errorf("CAPSA_HELIX_URL must be an http(s) URL with a host, got %q", maskURL(c.HelixURL))
		}
	}
	if c.EmbeddingsDim != 0 && (c.EmbeddingsDim < minEmbeddingsDim || c.EmbeddingsDim > maxEmbeddingsDim) {
		return fmt.Errorf("CAPSA_EMBEDDINGS_DIM must be from %d to %d, got %d", minEmbeddingsDim, maxEmbeddingsDim, c.EmbeddingsDim)
	}
	return nil
}

// validateEmbeddings: the first endpoint, its fallback, and the recipe.
func (c *Config) validateEmbeddings() error {
	if err := c.validateEmbeddingsEndpoint(); err != nil {
		return err
	}
	if err := c.validateRecipe(); err != nil {
		return err
	}
	return c.validateFallback()
}

// validateEmbeddingsEndpoint: the endpoint is an http(s) URL, a key asks for a model, a request's time is a length.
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

// validateFallback: a fallback needs a first endpoint, and its own address as an http(s) URL.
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
		return fmt.Errorf("CAPSA_EMBEDDINGS_FALLBACK_URL must be an http(s) URL, got %q", maskURL(c.EmbeddingsFallbackURL))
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

// validateLease: a lease is a length; zero is the default a Config built by hand needs.
func (c *Config) validateLease() error {
	if c.TaskLease < 0 {
		return fmt.Errorf("CAPSA_TASK_LEASE_SECONDS must be greater than 0, got %d", int(c.TaskLease.Seconds()))
	}
	return nil
}

// validateRetention: the query log's retention is a number of days from 0, every row kept, to ten years.
func (c *Config) validateRetention() error {
	if c.QueryLogRetentionDays < 0 || c.QueryLogRetentionDays > maxQueryLogRetentionDays {
		return fmt.Errorf("CAPSA_QUERYLOG_RETENTION_DAYS must be from 0 to %d, got %d", maxQueryLogRetentionDays, c.QueryLogRetentionDays)
	}
	return nil
}

// validateMCP: the answers' byte budget, the instructions file and the tool groups.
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

// InstructionsText is the house's own text, sent after the MCP server's agreement: the file named
// by CAPSA_INSTRUCTIONS_FILE, or "" when it names none. An empty file changes nothing.
func (c *Config) InstructionsText() (string, error) {
	if c.InstructionsFile == "" {
		return "", nil
	}
	raw, err := os.ReadFile(c.InstructionsFile) // #nosec G703 -- the operator's file, read-only
	if err != nil {
		return "", fmt.Errorf("CAPSA_INSTRUCTIONS_FILE: %w", err)
	}
	text := strings.TrimSpace(string(raw))
	if len(text) > maxInstructionsBytes {
		return "", fmt.Errorf("CAPSA_INSTRUCTIONS_FILE: %s is %d bytes, at most %d", c.InstructionsFile, len(text), maxInstructionsBytes)
	}
	return text, nil
}

// defaultRerankCandidates is what the benchmark settled on.
const defaultRerankCandidates = 20

// reporter is what the provider clients report their calls to: the process's meter, nobody without one.
func (c *Config) reporter() usage.Reporter {
	if c.Meter == nil {
		return nil
	}
	return c.Meter
}

// NewReranker builds the reranker of the configuration; nil (and no error) when no endpoint is set.
func (c *Config) NewReranker() (rerank.Provider, error) {
	p, err := rerank.New(&rerank.Config{BaseURL: c.RerankBaseURL, APIKey: c.RerankAPIKey, Model: c.RerankModel, API: rerank.API(c.RerankAPI), Timeout: c.RerankTimeout, Report: c.reporter()})
	if err != nil {
		return nil, fmt.Errorf("CAPSA_RERANK_BASE_URL: %w", err)
	}
	return p, nil
}

// NewClient opens the connection to the configured HelixDB server; nothing is sent until Reach or Ensure.
func (c *Config) NewClient() (*helixdb.Client, error) {
	var opts []helixdb.Option
	if c.HelixAPIKey != "" {
		opts = append(opts, helixdb.WithAPIKey(c.HelixAPIKey))
	}
	client, err := helixdb.New(c.HelixURL, opts...)
	if err != nil {
		// The client's error quotes the address as it was given; capsa's word is the masked one.
		return nil, fmt.Errorf("CAPSA_HELIX_URL: %w (%s)", helixdb.ErrInvalidURL, maskURL(c.HelixURL))
	}
	return client, nil
}

// NewDatabaseClient opens the connection to the database the table names under name, as NewClient opens
// the home's: nothing is sent until Reach or Ensure. A name the table does not have is an error.
func (c *Config) NewDatabaseClient(name string) (*helixdb.Client, error) {
	for _, db := range c.Databases {
		if db.Name != name {
			continue
		}
		var opts []helixdb.Option
		if db.APIKey != "" {
			opts = append(opts, helixdb.WithAPIKey(db.APIKey))
		}
		client, err := helixdb.New(db.URL, opts...)
		if err != nil {
			// The client's error quotes the address as it was given; capsa's word is the masked one.
			return nil, fmt.Errorf("%s: %w (%s)", envHelixDatabases, helixdb.ErrInvalidURL, maskURL(db.URL))
		}
		return client, nil
	}
	return nil, fmt.Errorf("%s names no database %s", envHelixDatabases, quotedName(name))
}

// NewRepo returns the repository over the client once the graph has its indexes,
// the check every process makes at its start. A missing index is built here;
// one that exists with another definition is refused with the doctor's own words.
func (c *Config) NewRepo(ctx context.Context, client *helixdb.Client) (*store.Repo, error) {
	return c.NewRepoAt(ctx, client, c.VectorWidth())
}

// NewRepoAt is NewRepo at a width of the caller's, where a caller has resolved a
// provider. The repository stores, searches and ranks vectors of that width alone.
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
	// The normalisation is read by a write and by a search alike: set here, before the first request.
	repo.SetNormalisedWords(c.FTSNorm)
	return repo, nil
}

// reachTimeout is how long the door waits for the database to answer at a start.
const reachTimeout = 30 * time.Second

// NewStore is how every process reaches the database. It opens the one CAPSA_DATABASE_URL names, asks of it what
// a start needs — the two extensions and pg_textsearch's library, which capsa verifies and never installs —
// brings it to the schema this binary carries (the ledger) and answers the store on it, as a store.Store. The
// caller closes the store at its end. What is missing is capsa's own error under the setting's name, and no
// error carries the address: the server's message is left at the store, and its code alone stands in its place.
func (c *Config) NewStore(ctx context.Context) (store.Store, error) {
	db, err := postgres.Open(c.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("%s %w", envDatabaseURL, err)
	}
	st, err := openStore(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("%s: %w", envDatabaseURL, doorWord(err))
	}
	// The normalisation is read by a write and by a search alike: set here, before the first statement.
	st.SetNormalisedWords(c.FTSNorm)
	return st, nil
}

// openStore is NewStore on an open database: what a start asks of it, then the ledger.
func openStore(ctx context.Context, db *sql.DB) (store.Store, error) {
	reach, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	if err := postgres.Require(reach, db); err != nil {
		return nil, err //nolint:wrapcheck // capsa's own error; NewStore words it under the setting's name
	}
	st, err := postgres.New(ctx, db)
	if err != nil {
		return nil, err //nolint:wrapcheck // as Require's
	}
	return st, nil
}

// doorWord is the server's refusal in a person's words where a start meets the class: what to look at, never
// what the server said. The error is wrapped, so its class is still told apart.
func doorWord(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("the database did not answer in %s: check the address and that the server runs (%w)", reachTimeout, err)
	case errors.Is(err, context.Canceled):
		return err
	}
	refused, ok := errors.AsType[*postgres.Error](err)
	if !ok {
		return err
	}
	switch refused.SQLState {
	case "unknown":
		return fmt.Errorf("the database does not answer, or its address is wrong; the server sent no code (%w)", err)
	case "28P01", "28000":
		return fmt.Errorf("the server refused the role or its password (%w)", err)
	case "3D000":
		return fmt.Errorf("the database is not on this server (%w)", err)
	case "42501":
		return fmt.Errorf("the role may not make the schema's tables in this database: give it the right, or name the owner's (%w)", err)
	}
	return err
}

// VectorWidth is the width the vector indexes are built at: the configured provider's, none without a provider.
func (c *Config) VectorWidth() uint {
	if c.EmbeddingsBaseURL == "" {
		return 0
	}
	return uint(c.width())
}

// VectorIdentity is what a vector the configured provider makes is recorded
// with and ranked by (service.VectorIdentity); "" without a provider.
func (c *Config) VectorIdentity() string {
	return service.VectorIdentity(c.EmbeddingsModel, c.EmbeddingsRecipe == service.RecipeV2, c.width())
}

// width is the width of the configured provider's vectors: CAPSA_EMBEDDINGS_DIM, or the shipped VectorDim.
func (c *Config) width() int {
	if c.EmbeddingsDim <= 0 {
		return VectorDim
	}
	return c.EmbeddingsDim
}

// maskURL is a URL with its password replaced by ***, for an error, a log line
// or a report. A URL that does not parse is not echoed at all.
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
	// A percent-encoded password: the masked form is written as a URL encodes it.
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

// NewService builds the service the server and the CLI share, so that a search
// or a claim over stdio is what it is over HTTP. It holds the store as the interface: whatever door it came by.
func (c *Config) NewService(st store.Store, provider embed.Provider, logger *slog.Logger) (*service.Service, error) {
	reranker, err := c.NewReranker()
	if err != nil {
		return nil, err
	}
	return service.New(st, provider, logger, service.Config{
		Reranker: reranker, RerankCandidates: c.RerankCandidates, RerankMinScore: c.RerankMinScore, TaskLease: c.TaskLease,
		RerankWords: c.RerankWords, RerankVector: c.RerankVector,
		Tools:                c.Tools,
		EmbeddingsTitleFirst: c.EmbeddingsRecipe == service.RecipeV2,
		NormalisedWords:      c.FTSNorm,
		EmbeddingsUSDPerMTok: c.EmbeddingsUSDPerMTok, RerankUSDPerMTok: c.RerankUSDPerMTok,
	}), nil
}

// NewProvider builds the embeddings provider: nil (no vector search) when no
// base URL is configured. Its vectors are the configured width (width).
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
		Report:  c.reporter(),
	}
	openai, err := embed.NewOpenAI(cfg)
	if err != nil {
		return nil, fmt.Errorf("embeddings provider: %w", err)
	}
	var p embed.Provider = openai
	if c.EmbeddingsFallbackURL != "" {
		// The same model, dimensions and prefixes from this one configuration, only the
		// endpoint and its key differing, and one attempt: the fallback is the one more try.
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
	// Queries are cached, documents pass through: the cache holds vectors, never
	// answers, and names the wrapped provider's model.
	return embed.NewCached(p, embed.DefaultQueryCacheEntries), nil
}

func envOr(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

// envInstruction is envOr that keeps an explicitly empty value and the value as
// written, cutting only line breaks at its ends: an instruction's last space is
// part of it (Qwen3's is `Query: ` and the query follows directly).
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

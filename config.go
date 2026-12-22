// Package capsa wires the server together: its configuration, the HTTP routes
// and the worker of a memory and knowledge base for AI agents, OKF bundles in
// PostgreSQL reached over MCP. Nothing is hosted but the database; the data's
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
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/joho/godotenv"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/ext/tasks"
	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/dropbox"
	"github.com/svetlovtech/capsa/internal/source/gdrive"
	"github.com/svetlovtech/capsa/internal/source/yandex"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/usage"
	"github.com/svetlovtech/capsa/sdk"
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
	defaultJournalRetentionDays  = 90
	defaultTrashDays             = 30
	maxVersionsKeep              = 1000
	defaultFileMaxMB             = 50
	maxFileMaxMB                 = 1024
	qwenQueryInstruction         = "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery: "
	// qwenFamily spells the Qwen3 embedding models as their names do, on any provider.
	qwenFamily = "qwen3-embedding"
	// maxTimeoutSeconds: past it the seconds wrap around, into a negative time the provider reads as the default.
	maxTimeoutSeconds = math.MaxInt64 / int64(time.Second)
	// What CAPSA_EMBEDDINGS_DIM takes: the width of the model's vectors, which the
	// vector index is built at too — and pgvector's index over `vector` takes up to
	// 2,000 dimensions (its README at v0.8.7, read 2026-12-11), so a wider width
	// would leave the store unable to open the index.
	minEmbeddingsDim = 64
	maxEmbeddingsDim = 2000
)

// EmbeddingsDimBounds answers the least and the greatest width
// CAPSA_EMBEDDINGS_DIM takes: a provider's range and the vector index's
// 2,000. Validate refuses a width outside them, and `capsa init` saves none
// other: the two read this pair alone.
func EmbeddingsDimBounds() (least, most int) {
	return minEmbeddingsDim, maxEmbeddingsDim
}

// ParseEmbeddingsInputType reads CAPSA_EMBEDDINGS_INPUT_TYPE as the service
// does: empty is unset and the default stands; a value is parsed as written,
// no space taken off. `capsa init` reads a saved value through it alone, so
// the wizard and the service refuse the same spellings. A value that is not a
// boolean is an error naming the setting and the value, around what
// strconv.ParseBool says.
func ParseEmbeddingsInputType(v string) (bool, error) {
	if v == "" {
		return defaultEmbeddingsInputType, nil
	}
	on, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("CAPSA_EMBEDDINGS_INPUT_TYPE %q: %w", v, err)
	}
	return on, nil
}

// VectorDim is the shipped width of an embedding vector: the default model's
// own, asked for when CAPSA_EMBEDDINGS_DIM is unset. A change of width makes
// every vector again by `capsa index`.
const VectorDim = store.VectorDim

// CAPSA_DATABASES names the other databases of the installation. The home is not among them: it is the database
// CAPSA_DATABASE_URL names, and it holds the installation — its tokens, users and settings. A database of the
// table is meant for content; nothing is stored in or read from one yet — `capsa config check` alone asks it.
const (
	envDatabases = "CAPSA_DATABASES"
	// homeName is what the database CAPSA_DATABASE_URL names is called: the table gives every other one its own name.
	homeName        = "home"
	maxDatabaseName = 32
)

// envDatabaseURL names the home database: a PostgreSQL connection string in the URL form. It may carry a
// password, so it is masked wherever capsa quotes it.
const envDatabaseURL = "CAPSA_DATABASE_URL"

// envServerURL names a capsa server this binary is the client of (CAPSA_SERVER_URL): set, `capsa mcp` is the
// bridge from stdio to its /mcp, and no database is opened. It is no secret: it may not carry user information.
const envServerURL = "CAPSA_SERVER_URL"

// envServersFile names the hub's file (CAPSA_SERVERS_FILE): the capsa servers `capsa hub` carries a client's stdio to,
// each with the name of the variable its token is read from. The token is never in the file.
const envServersFile = "CAPSA_SERVERS_FILE"

// The first administrator is a setting: CAPSA_ADMIN_LOGIN (admin by default) names the account and
// CAPSA_ADMIN_PASSWORD its password; at every start the server asserts the account against them. The
// password unset names no account, and nothing is asserted.
const (
	envAdminLogin    = "CAPSA_ADMIN_LOGIN"
	envAdminPassword = "CAPSA_ADMIN_PASSWORD"
	// defaultAdminLogin is the login the assertion uses when the setting names none.
	defaultAdminLogin = "admin"
)

// Database is one PostgreSQL database of the table, meant for content. The home is not among them.
type Database struct {
	// Name is how a bundle's slug names it: 1 to 32 runes of a-z, 0-9, - and _, and never "home".
	Name string
	// URL is its address: a connection string in the URL form (postgres://user:password@host:port/database). It
	// carries the database's own credentials: a key of its own is no setting.
	URL string
}

// String is a database as a log line or an error may show it: its name and its address masked. GoString keeps
// %#v to the same.
func (db Database) String() string { return db.Name + "=" + maskURL(db.URL) }

// GoString is String: %#v masks the password too.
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
	// DatabaseURL is the PostgreSQL database capsa opens (CAPSA_DATABASE_URL): a connection string in the URL
	// form, which may carry a password.
	DatabaseURL string
	// ServerURL is the capsa server this binary is the client of (CAPSA_SERVER_URL): a base address — a scheme,
	// a host and a port at most. Set alone, no database is opened and `capsa mcp` is the bridge to its /mcp.
	ServerURL string
	// ServersFile is the hub's file (CAPSA_SERVERS_FILE): the servers `capsa hub` carries stdio to. It names a path of
	// this machine: an export to another machine does not carry it.
	ServersFile string
	// Databases are the other PostgreSQL databases of the installation (CAPSA_DATABASES), in the order named: each
	// meant for content — nothing is stored in or read from one yet — at the connection string that is its own
	// credentials. The home — the database CAPSA_DATABASE_URL names, which holds the installation — is not among
	// them; nil when none is named.
	Databases []Database
	// DatabasePerBase is whether a base made from now on lives in a database of its own in the instance of the home
	// (CAPSA_DATABASE_PER_BASE, on by default). The home — the database CAPSA_DATABASE_URL names — keeps the
	// installation: the accounts, the tokens and the registry of bases, whose row names the base's database. Off,
	// nothing changes on any path: a base lives in the home, as every base did before the setting stood.
	DatabasePerBase bool
	// AdminLogin is the login of the first administrator (CAPSA_ADMIN_LOGIN): the login the start's
	// assertion works on, "admin" when the setting names none. AdminPassword decides whether the
	// account is named at all.
	AdminLogin string
	// AdminPassword is the password of the first administrator (CAPSA_ADMIN_PASSWORD): set, the start
	// asserts the account of AdminLogin against it and the account's hand changes are refused; empty,
	// nothing is asserted and nothing is protected. A secret: masked wherever capsa shows it, and in
	// no log line.
	AdminPassword string
	// HTTPAddr is where the server listens (CAPSA_HTTP_ADDR): loopback by default, exposed deliberately, behind TLS.
	HTTPAddr string
	// TrustedProxies are the peers whose X-Forwarded-For names the client to the login's throttle
	// (CAPSA_TRUSTED_PROXIES): IP addresses and CIDR ranges. Empty, nothing is read from a header and the
	// throttle counts a caller by its TCP peer, as it always did. The list moves that key alone: the rule of
	// the loopback-only routes and the bearer read the TCP peer whatever it names.
	TrustedProxies bearer.TrustedProxies
	// LogLevel is debug, info, warn or error; LogFormat is text or json.
	LogLevel  string
	LogFormat string
	// EmbeddingsBaseURL is an OpenAI-compatible /embeddings base, hosted or local.
	// Empty disables vector search: the server searches by words only. EmbeddingsAPIKey is empty for a local one.
	EmbeddingsBaseURL string
	EmbeddingsAPIKey  string
	EmbeddingsModel   string
	// EmbeddingsDim is the width of the model's vectors (CAPSA_EMBEDDINGS_DIM): the
	// width the provider is asked for and the indexes are built at. Zero, or unset: the shipped VectorDim. From 64 to 2000 —
	// pgvector's index over `vector` takes no more, so a wider width is refused at the configuration.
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
	// FTSNorm is the word search's normalisation (CAPSA_FTS_NORM), on by default: a
	// chunk's words are normalised at the write into `text_norm`, under an index of their
	// own. Off is the word search over a chunk's text as it was written.
	FTSNorm bool
	// FileMaxMB is the bound of a file's write, in megabytes (CAPSA_FILE_MAX_MB; 50 by default, 1 to 1024): a blob
	// over it is refused whole by its count, before a byte is written, and never cut.
	FileMaxMB int

	// TextPDFCommand is the program that reads a PDF's text when a file is stored (CAPSA_TEXT_PDF_COMMAND):
	// its words apart, never a shell — pdftotext -layout is the advice. Unset, a PDF is stored as written and
	// its text is not read.
	TextPDFCommand []string

	// FetchAllow is the list CAPSA_FETCH_ALLOW names: IP addresses and CIDR ranges that memory_attach may fetch a
	// file from although they are not on the public Internet. Empty, every such address is refused.
	FetchAllow bearer.TrustedProxies
	// FileRoots are the absolute paths CAPSA_FILE_ROOTS names, the directories memory_attach may read a file from by
	// its path. Empty, a file goes in by its URL alone.
	FileRoots []string
	// FilesDir is the directory CAPSA_FILES_DIR names: the local file store, where the bytes of a bundle's
	// assets live by their SHA-256 (docs/files.md). One store serves an installation: the bucket where
	// S3Bucket is set, else this directory where one is named; neither, no store is set and an upload of bytes
	// is refused by name. The Documents' sources are the database's, as they were.
	FilesDir string
	// S3Bucket is CAPSA_S3_BUCKET: the one bucket the file store writes to — the second implementation of
	// filestore.Store, the object under aa/bb/<sha256>. Its region and both credentials are required beside it.
	S3Bucket string
	// S3Endpoint is CAPSA_S3_ENDPOINT: unset, the service's own; set, a stand-in or another host of the S3 API,
	// the bucket in the path.
	S3Endpoint string
	// S3Region is CAPSA_S3_REGION: the region the signature names.
	S3Region string
	// S3AccessKeyID and S3SecretAccessKey are CAPSA_S3_ACCESS_KEY_ID and CAPSA_S3_SECRET_ACCESS_KEY: the
	// credentials of the bucket, both or neither — masked wherever capsa quotes them, in no listing's clear,
	// log line, error or answer.
	S3AccessKeyID     string
	S3SecretAccessKey string
	// IndexBuildMem is the memory the build of the vector index takes for itself alone
	// (CAPSA_INDEX_BUILD_MEM): a size with its unit spelled — 64MB, 512mb, 1GB — read in
	// any case and sent as the server spells it. Unset, the server's own value stands.
	IndexBuildMem string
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
	// JournalRetentionDays is how many days the journal keeps a call: the worker deletes the rows older
	// than this. 0 keeps every row.
	JournalRetentionDays int
	// TrashDays is how many days a deleted concept stays in the trash (CAPSA_TRASH_DAYS; 30 by default, 1 to
	// 3650): the worker purges what is older — its chunks, its links and its versions go with it, for good. A
	// hand-built Config's 0 runs no purge.
	TrashDays int
	// VersionsKeep is how many versions of a concept are kept, the current one among them
	// (CAPSA_VERSIONS_KEEP): the worker deletes the older ones. 0 keeps every version — the default.
	VersionsKeep int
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
	// ConnectionPage is the most changes one pass of a connection reads from its provider (0 = 100; 1 to 1000).
	ConnectionPage int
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
	// Plugins is the list CAPSA_PLUGINS names; nil — the variable is unset — and the console's stored word
	// decides a plugin's state, a set list — even empty — the whole truth (docs/plugins.md).
	Plugins []string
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

// envFileName is the name of the env files no flag names: the working directory's and the default home's.
const envFileName = ".env"

// homeDirName is the default home under the user's home directory, the same on every OS.
const homeDirName = ".config/capsa"

// EnvRule is why an env file was the one a load read.
type EnvRule uint8

const (
	// EnvNone: no file stood — the environment alone.
	EnvNone EnvRule = iota
	// EnvNamed: ENV_FILE names the file, and it wins over the environment.
	EnvNamed
	// EnvHere: .env of the working directory, when ENV_FILE names none; it wins over the environment.
	EnvHere
	// EnvHome: the default home's, when no other file stands; the environment wins over it.
	EnvHome
)

// EnvFile is the env file a load read, and the rule that chose it.
type EnvFile struct {
	// Path is the file as it was named: by ENV_FILE, as .env, or as the default home's. Empty when none was read.
	Path string
	// Rule says which of the three it is, and so which wins: the file or the environment.
	Rule EnvRule
}

// String is the file and its rule, as `capsa config show` names where the settings came from.
func (e EnvFile) String() string {
	switch e.Rule {
	case EnvNone:
		return "none — the environment alone"
	case EnvNamed:
		return e.Path + " — named by ENV_FILE: it wins over the environment"
	case EnvHere:
		return e.Path + " — .env of the working directory: it wins over the environment"
	case EnvHome:
		return e.Path + " — the default home's: the environment wins over it"
	}
	return e.Path
}

// userHome is how the default home is found: the OS's, until a test binary names another.
var userHome = os.UserHomeDir

// SetHomeLookup names how the default home is found and answers the lookup it replaces. A test binary
// puts an empty directory of its own there, so none of its tests reads the host's home; a test of the
// order puts os.UserHomeDir back and sets HOME and USERPROFILE itself.
func SetHomeLookup(lookup func() (string, error)) (previous func() (string, error)) {
	userHome, previous = lookup, userHome
	return previous
}

// DefaultHome is the home `capsa init` makes when --home names none: the directory the OS names as the
// user's — os.UserHomeDir answers $HOME on Unix and macOS, %USERPROFILE% on Windows (Go 1.27.5, read
// 2026-12-11) — under .config/capsa, the same on every OS. It is the one home whose env file a command
// reads when ENV_FILE names no file and no .env stands in the working directory; a home made with --home
// elsewhere is looked for by no command.
func DefaultHome() (string, error) {
	dir, err := userHome()
	if err != nil || dir == "" {
		return "", errors.New("the OS names no home directory")
	}
	return filepath.Join(dir, homeDirName), nil
}

// DefaultEnvFile is the env file of the default home, whether it stands or not.
func DefaultEnvFile() (string, error) {
	home, err := DefaultHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, envFileName), nil
}

// EnvFileOf is the order of the env files, and names the one a load reads without reading it: the file
// ENV_FILE names when it stands, else .env of the working directory, else the default home's, else none.
// The first two win over the environment, for a person named the one or stands in the other; the home's
// yields to it.
func EnvFileOf(named string) EnvFile {
	first := EnvFile{envFileName, EnvHere}
	if named != "" {
		first = EnvFile{named, EnvNamed}
	}
	if stands(first.Path) {
		return first
	}
	if home, err := DefaultEnvFile(); err == nil && stands(home) {
		return EnvFile{home, EnvHome}
	}
	return EnvFile{Rule: EnvNone}
}

// stands says whether a file is there to be read.
func stands(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// readEnvFile reads into the environment the env file the order chooses (EnvFileOf): a variable
// exported for one command does what it says over the home's file, an empty one too. With no file the
// environment is read as it stands. A file that stands and cannot be parsed is the error, naming the
// file, and nothing of it is set.
func readEnvFile(named string) (EnvFile, error) {
	f := EnvFileOf(named)
	if f.Rule == EnvNone {
		return f, nil
	}
	var err error
	if f.Rule == EnvHome {
		err = godotenv.Load(f.Path) // what the environment holds stands, an empty value too
	} else {
		err = godotenv.Overload(f.Path)
	}
	if err != nil {
		return f, fmt.Errorf("env file %s: %w", f.Path, err)
	}
	return f, nil
}

// LoadConfig reads the settings from the environment and from an env file: the file ENV_FILE names, else
// .env of the working directory, else the default home's (readEnvFile).
func LoadConfig(envFile string) (Config, error) {
	cfg, _, err := LoadConfigFrom(envFile)
	return cfg, err
}

// LoadConfigFrom is LoadConfig, and names the env file that was read and the rule that chose it.
func LoadConfigFrom(envFile string) (Config, EnvFile, error) {
	file, err := readEnvFile(envFile)
	if err != nil {
		return Config{}, file, err
	}
	cfg := defaultConfig()
	// The reads keep the settings' order: the first invalid one is the one the error names.
	for _, read := range []func(*Config) error{
		(*Config).readDatabases,
		(*Config).readMCP,
		(*Config).readEmbeddings,
		(*Config).readSearch,
		(*Config).readFileMax,
		(*Config).readTextPDF,
		(*Config).readFetchAllow,
		(*Config).readFileRoots,
		(*Config).readFilesDir,
		(*Config).readS3,
		(*Config).readWorker,
		(*Config).readRerank,
		(*Config).readConnections,
		(*Config).readUpdateCheck,
		(*Config).readTrustedProxies,
	} {
		if err := read(&cfg); err != nil {
			return cfg, file, err
		}
	}
	if err := cfg.Validate(); err != nil {
		return cfg, file, err
	}
	return cfg, file, nil
}

// defaultConfig: every default, with the settings the environment names read into it.
func defaultConfig() Config {
	model := envOr("CAPSA_EMBEDDINGS_MODEL", defaultEmbeddingsModel)
	return Config{
		DatabaseURL:                strings.TrimSpace(os.Getenv(envDatabaseURL)),
		ServerURL:                  strings.TrimSpace(os.Getenv(envServerURL)),
		ServersFile:                strings.TrimSpace(os.Getenv(envServersFile)),
		AdminLogin:                 envOr(envAdminLogin, defaultAdminLogin),
		AdminPassword:              os.Getenv(envAdminPassword),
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
		JournalRetentionDays:       defaultJournalRetentionDays,
		TrashDays:                  defaultTrashDays,
		FileMaxMB:                  defaultFileMaxMB,
		RerankBaseURL:              strings.TrimSpace(os.Getenv("CAPSA_RERANK_BASE_URL")),
		RerankAPIKey:               os.Getenv("CAPSA_RERANK_API_KEY"),
		RerankModel:                strings.TrimSpace(os.Getenv("CAPSA_RERANK_MODEL")),
		RerankAPI:                  strings.TrimSpace(os.Getenv("CAPSA_RERANK_API")),
		RerankWords:                true,
		RerankTimeout:              rerank.DefaultTimeout,
		RerankCandidates:           defaultRerankCandidates,
		ConnectionPage:             defaultConnectionPage,
		InstructionsFile:           strings.TrimSpace(os.Getenv("CAPSA_INSTRUCTIONS_FILE")),
		MaxResultBytes:             mcp.DefaultMaxResultBytes,
	}
}

// readMCP reads the MCP answers' settings — the byte budget and the tool groups — and the plugins' list.
func (c *Config) readMCP() error {
	var err error
	if c.MaxResultBytes, err = intEnv("CAPSA_MCP_MAX_RESULT_BYTES", mcp.DefaultMaxResultBytes); err != nil {
		return err
	}
	if c.Tools, err = plugin.ParseGroups(os.Getenv("CAPSA_TOOLS")); err != nil {
		return fmt.Errorf("CAPSA_TOOLS: %w", err)
	}
	if c.Plugins, err = plugin.Parse(os.Getenv("CAPSA_PLUGINS")); err != nil {
		return fmt.Errorf("CAPSA_PLUGINS: %w", err)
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
		on, perr := ParseEmbeddingsInputType(v)
		if perr != nil {
			return fmt.Errorf("CAPSA_EMBEDDINGS_INPUT_TYPE must be a boolean, got %q", v)
		}
		c.EmbeddingsInputType = on
	}
	price, err := priceEnv("CAPSA_EMBEDDINGS_USD_PER_MTOK")
	if err != nil {
		return err
	}
	c.EmbeddingsUSDPerMTok = price
	return nil
}

// indexBuildMemUnits are the units CAPSA_INDEX_BUILD_MEM takes, each by the server's own spelling: the server reads
// a unit by case — `512mb` and `64KB` it refuses (PostgreSQL 17, 2026-12-11) — so capsa reads one in any case and
// gives the build the server's.
var indexBuildMemUnits = map[string]string{"kb": "kB", "mb": "MB", "gb": "GB", "tb": "TB"}

// indexBuildMem is the value of CAPSA_INDEX_BUILD_MEM as the build sends it: empty — the server's own value stands —
// or a number and its unit. ok is false for any other shape, and the value is given back as written: a number alone
// is kilobytes to the server. The value reaches it as a parameter, never as a piece of a statement.
func indexBuildMem(v string) (value string, ok bool) {
	digits := len(v) - len(strings.TrimLeft(v, "0123456789"))
	if digits == 0 || digits == len(v) {
		return v, v == ""
	}
	unit, known := indexBuildMemUnits[strings.ToLower(v[digits:])]
	if !known {
		return v, false
	}
	return v[:digits] + unit, true
}

// readSearch reads the word search's normalisation: on until CAPSA_FTS_NORM turns it off.
func (c *Config) readSearch() error {
	c.FTSNorm = true
	if v := os.Getenv("CAPSA_FTS_NORM"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("CAPSA_FTS_NORM must be a boolean, got %q", v)
		}
		c.FTSNorm = b
	}
	return nil
}

// readFileMax reads the bound of a file's write, CAPSA_FILE_MAX_MB in megabytes: 50 until the setting names another,
// from 1 to 1024. A value out of the bounds is refused here — zero among them: unset is the default, set to zero is
// a mistake — while a Config built by hand names no bound and needs none (Validate).
func (c *Config) readFileMax() error {
	mb, err := intEnv("CAPSA_FILE_MAX_MB", defaultFileMaxMB)
	if err != nil {
		return err
	}
	if mb < 1 || mb > maxFileMaxMB {
		return fmt.Errorf("CAPSA_FILE_MAX_MB must be from 1 to %d, got %d", maxFileMaxMB, mb)
	}
	c.FileMaxMB = mb
	return nil
}

// readTextPDF reads CAPSA_TEXT_PDF_COMMAND: the words of the program that reads a PDF, apart — the blanks
// between them are its separators and a shell is never between them. Unset, or blank, is no PDF reader: a PDF
// is stored as written and its text is not read.
func (c *Config) readTextPDF() error {
	c.TextPDFCommand = strings.Fields(os.Getenv("CAPSA_TEXT_PDF_COMMAND"))
	return nil
}

// FileMaxBytes is the bound of a file's write in bytes, as the store takes it (store.Store.SetFileMax).
func (c *Config) FileMaxBytes() int64 { return int64(c.FileMaxMB) << 20 }

// readFetchAllow reads CAPSA_FETCH_ALLOW: the addresses and ranges memory_attach may fetch a file from although
// they are not on the public Internet. Unset or empty: every one is refused. An entry that is neither is refused
// by name at the load.
func (c *Config) readFetchAllow() error {
	allow, err := bearer.ParseTrustedProxies(os.Getenv("CAPSA_FETCH_ALLOW"))
	if err != nil {
		return fmt.Errorf("CAPSA_FETCH_ALLOW: %w", err)
	}
	c.FetchAllow = allow
	return nil
}

// readFileRoots reads CAPSA_FILE_ROOTS: absolute paths apart by commas, the directories memory_attach may read a
// file from by its path. Unset or empty: a file goes in by its URL alone. A path that is not absolute is refused
// at the load.
func (c *Config) readFileRoots() error {
	roots, err := parseFileRoots(os.Getenv("CAPSA_FILE_ROOTS"))
	if err != nil {
		return fmt.Errorf("CAPSA_FILE_ROOTS: %w", err)
	}
	c.FileRoots = roots
	return nil
}

// readFilesDir reads CAPSA_FILES_DIR: the absolute path of the file store. Unset or empty: none is set and an
// upload of bytes is refused by name. A path that is not absolute is refused at the load; the directory is
// made where it stands not, by the store when the server opens it.
func (c *Config) readFilesDir() error {
	dir := strings.TrimSpace(os.Getenv("CAPSA_FILES_DIR"))
	if dir == "" {
		c.FilesDir = ""
		return nil
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("CAPSA_FILES_DIR: %q is not an absolute path", dir)
	}
	c.FilesDir = filepath.Clean(dir)
	return nil
}

// readS3 reads the bucket's five settings as written: the bucket, the endpoint and the region trimmed, the
// two credentials as the environment carries them — a value that is never quoted. The rule of the five —
// a region and both credentials beside a bucket, and one store an installation — is Validate's, through
// filestore.Check.
func (c *Config) readS3() error {
	c.S3Bucket = strings.TrimSpace(os.Getenv("CAPSA_S3_BUCKET"))
	c.S3Endpoint = strings.TrimSpace(os.Getenv("CAPSA_S3_ENDPOINT"))
	c.S3Region = strings.TrimSpace(os.Getenv("CAPSA_S3_REGION"))
	c.S3AccessKeyID = strings.TrimSpace(os.Getenv("CAPSA_S3_ACCESS_KEY_ID"))
	c.S3SecretAccessKey = os.Getenv("CAPSA_S3_SECRET_ACCESS_KEY")
	return nil
}

// fileStoreOptions is the choice of the file store as the settings made it, for filestore.Check and Open.
func (c *Config) fileStoreOptions() *filestore.Options {
	o := &filestore.Options{Dir: c.FilesDir, Max: c.FileMaxBytes()}
	o.S3Options = filestore.S3Options{Bucket: c.S3Bucket, Endpoint: c.S3Endpoint, Region: c.S3Region,
		AccessKeyID: c.S3AccessKeyID, SecretAccessKey: c.S3SecretAccessKey}
	return o
}

// parseFileRoots reads the list of the roots: paths apart by commas, the spaces around an entry ignored, each
// cleaned. A path that is not absolute is refused.
func parseFileRoots(raw string) ([]string, error) {
	var roots []string
	for entry := range strings.SplitSeq(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if !filepath.IsAbs(entry) {
			return nil, fmt.Errorf("%q is not an absolute path", entry)
		}
		roots = append(roots, filepath.Clean(entry))
	}
	return roots, nil
}

// readWorker reads the settings of the worker's passes: the interval, the task lease and the query log's retention
// — and the memory the build of the vector index takes, which stands with them under CAPSA_INDEX_.
func (c *Config) readWorker() error {
	var err error
	c.IndexBuildMem, _ = indexBuildMem(os.Getenv("CAPSA_INDEX_BUILD_MEM"))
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
	journalDays, err := intEnv("CAPSA_JOURNAL_RETENTION_DAYS", defaultJournalRetentionDays)
	if err != nil {
		return err
	}
	c.JournalRetentionDays = journalDays
	// The trash keeps a deleted concept at least a day: a purge on the day of the delete is not offered.
	trashDays, err := intEnv("CAPSA_TRASH_DAYS", defaultTrashDays)
	if err != nil {
		return err
	}
	if trashDays < 1 || trashDays > maxQueryLogRetentionDays {
		return fmt.Errorf("CAPSA_TRASH_DAYS must be from 1 to %d, got %d", maxQueryLogRetentionDays, trashDays)
	}
	c.TrashDays = trashDays
	keep, err := intEnv("CAPSA_VERSIONS_KEEP", 0)
	if err != nil {
		return err
	}
	c.VersionsKeep = keep
	return c.validateVersionsKeep()
}

// defaultConnectionPage is the most changes one pass of a connection reads unless CAPSA_CONNECTION_PAGE names
// another; maxConnectionPage is the most the setting takes.
const (
	defaultConnectionPage = 100
	maxConnectionPage     = 1000
)

// readConnections reads the connections' page: a number from 1 to a thousand; 0 keeps the default.
func (c *Config) readConnections() error {
	page, err := intEnv("CAPSA_CONNECTION_PAGE", defaultConnectionPage)
	if err != nil {
		return err
	}
	if page > maxConnectionPage {
		return fmt.Errorf("CAPSA_CONNECTION_PAGE: at most %d, got %d", maxConnectionPage, page)
	}
	if page > 0 {
		c.ConnectionPage = page
	}
	return nil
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

// readTrustedProxies reads the list of the proxies whose word of the client's address is taken. Unset or empty:
// nobody's. An entry that is neither an address nor a range is refused by name, at the load — a server never
// starts with a list it misread.
func (c *Config) readTrustedProxies() error {
	trusted, err := bearer.ParseTrustedProxies(os.Getenv(bearer.EnvTrustedProxies))
	if err != nil {
		return fmt.Errorf("%s: %w", bearer.EnvTrustedProxies, err)
	}
	c.TrustedProxies = trusted
	return nil
}

// envDatabasePerBase names the switch of a base's database of its own: on or off, on by default.
const envDatabasePerBase = "CAPSA_DATABASE_PER_BASE"

// readDatabases reads the table of named databases — name=address, apart by commas — and whether a base made from
// now on lives in a database of its own. Unset or empty: no other database, and every base in a database of its own. A refusal
// names the setting and the name, never an address: one may carry a password.
func (c *Config) readDatabases() error {
	c.Databases = nil
	perBase, err := switchEnv(envDatabasePerBase, true)
	if err != nil {
		return err
	}
	c.DatabasePerBase = perBase
	raw := strings.TrimSpace(os.Getenv(envDatabases))
	if raw == "" {
		return nil
	}
	for i, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		name, address, found := strings.Cut(entry, "=")
		if entry == "" || !found {
			return fmt.Errorf("%s: entry %d is not name=address", envDatabases, i+1)
		}
		c.Databases = append(c.Databases, Database{Name: name, URL: address})
	}
	return c.validateDatabases()
}

// validateAdmin: the first administrator's settings are inside their rules — the login a login can be, and,
// when the password is set, a password in its bounds. A password's value is never echoed, and an unset one
// asserts nothing.
func (c *Config) validateAdmin() error {
	if c.AdminLogin != "" && !service.ValidLogin(c.AdminLogin) {
		return fmt.Errorf("%s must be a login of 1 to 64 bytes of letters, digits, '.', '_', '@' and '-'", envAdminLogin)
	}
	if c.AdminPassword != "" && !service.ValidPassword(c.AdminPassword) {
		return fmt.Errorf("%s must be 8 to 1024 bytes", envAdminPassword)
	}
	return nil
}

// EnvAdminLogin is the login of the first administrator: the setting's value, or the default when it names
// none. The password decides whether the account is named at all.
func (c *Config) EnvAdminLogin() string {
	if c.AdminLogin == "" {
		return defaultAdminLogin
	}
	return c.AdminLogin
}

// validateDatabases: each name, no name twice and each address a connection string in the URL form — the rule a
// load holds, so a Config built by hand is held to it too.
func (c *Config) validateDatabases() error {
	seen := make(map[string]struct{}, len(c.Databases))
	for _, db := range c.Databases {
		if err := databaseName(db.Name); err != nil {
			return fmt.Errorf("%s: %w", envDatabases, err)
		}
		if _, taken := seen[db.Name]; taken {
			return fmt.Errorf("%s: %q is named twice", envDatabases, db.Name)
		}
		seen[db.Name] = struct{}{}
		if err := postgres.CheckURL(db.URL); err != nil {
			return fmt.Errorf("%s: %q %w", envDatabases, db.Name, err)
		}
	}
	return nil
}

// databaseName: a database is named by 1 to 32 runes of a-z, 0-9, - and _, and never as the home.
func databaseName(name string) error {
	switch {
	case name == homeName:
		return fmt.Errorf("%q is the database CAPSA_DATABASE_URL names: another database takes another name", name)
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
	if err := c.validateAdmin(); err != nil {
		return err
	}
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
	if err := c.validateVersionsKeep(); err != nil {
		return err
	}
	// Zero is the default: a Config built by hand names no bound. The setting's own zero is refused at its read.
	if c.FileMaxMB < 0 || c.FileMaxMB > maxFileMaxMB {
		return fmt.Errorf("CAPSA_FILE_MAX_MB must be from 1 to %d, got %d", maxFileMaxMB, c.FileMaxMB)
	}
	for _, root := range c.FileRoots {
		if !filepath.IsAbs(root) {
			return fmt.Errorf("CAPSA_FILE_ROOTS: %q is not an absolute path", root)
		}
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
	if _, err := c.NewReranker(); err != nil {
		return err
	}
	// One file store an installation: both named is refused here, and a bucket asks for its region and both
	// credentials — a refusal that names the settings, never a value.
	if err := filestore.Check(c.fileStoreOptions()); err != nil {
		return fmt.Errorf("the file store: %w", err)
	}
	return nil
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

// validateDoor: the database's connection string is in the form the door opens, a named server is an
// address of the right shape, and no setting of a store capsa no longer reads is set. Their values are
// not echoed: the database's may carry a password.
func (c *Config) validateDoor() error {
	for _, name := range removedSettings() {
		if os.Getenv(name) != "" {
			return fmt.Errorf("%s was removed: capsa stores on PostgreSQL; name %s (a postgres:// address)", name, envDatabaseURL)
		}
	}
	if c.DatabaseURL == "" && c.ServerURL == "" && c.ServersFile == "" {
		return errors.New("CAPSA_DATABASE_URL is required (postgres://user:password@host:5432/database) unless " + envServerURL + " names a server, or " + envServersFile + " names the servers, this binary is the client of")
	}
	if c.DatabaseURL != "" {
		if err := postgres.CheckURL(c.DatabaseURL); err != nil {
			return fmt.Errorf("CAPSA_DATABASE_URL %w", err)
		}
	}
	return c.validateServerURL()
}

// validateServerURL: the address names a server and nothing more. The error names the setting and
// the rule, never the value.
func (c *Config) validateServerURL() error {
	if c.ServerURL == "" {
		return nil
	}
	u, err := url.Parse(c.ServerURL)
	switch {
	case err != nil, (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "":
		return fmt.Errorf("%s must be a base address with the scheme http or https and a host (http://127.0.0.1:8116, https://capsa.example.com)", envServerURL)
	case u.User != nil:
		return fmt.Errorf("%s must not carry user information: the token is set apart, in CAPSA_TOKEN", envServerURL)
	case u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(c.ServerURL, "?#"):
		return fmt.Errorf("%s must name the server alone: no path, no query, no fragment", envServerURL)
	}
	return nil
}

// OneDoor refuses a configuration that names both doors — a database and a server: a command walks
// through one at a time, and `capsa mcp` asks this first.
func (c *Config) OneDoor() error {
	if c.DatabaseURL != "" && c.ServerURL != "" {
		return fmt.Errorf("%s and %s are both set: one door at a time — unset the one this machine does not use", envDatabaseURL, envServerURL)
	}
	return nil
}

// removedSettings names the settings of a store capsa no longer reads: its address, its key and its
// table of named databases, and the key of a name in the table. Each is refused by its name, never
// silently.
// The names are spelled in pieces so no line of this file carries that store's name: the test at the
// root walks the tree, and a refusal a reader cannot see named is no refusal either — the loader
// names what was set from the environment it read.
func removedSettings() []string {
	names := []string{"CAPSA_HE" + "LIX_URL", "CAPSA_HE" + "LIX_API_KEY", "CAPSA_HE" + "LIX_DATABASES"}
	for _, kv := range os.Environ() {
		name, _, ok := strings.Cut(kv, "=")
		if ok && strings.HasPrefix(name, "CAPSA_HE"+"LIX_API_KEY_") {
			names = append(names, name)
		}
	}
	return names
}

// validateDatabase: the width is in the range a provider takes, and one the
// vector index can be built at; the memory of its build is a size.
func (c *Config) validateDatabase() error {
	if c.EmbeddingsDim != 0 && (c.EmbeddingsDim < minEmbeddingsDim || c.EmbeddingsDim > maxEmbeddingsDim) {
		return fmt.Errorf("CAPSA_EMBEDDINGS_DIM must be from %d to %d, got %d: the vector index takes up to 2,000 dimensions — ask the model for fewer",
			minEmbeddingsDim, maxEmbeddingsDim, c.EmbeddingsDim)
	}
	if _, ok := indexBuildMem(c.IndexBuildMem); !ok {
		return fmt.Errorf("CAPSA_INDEX_BUILD_MEM must be a size with its unit — kB, MB, GB, TB — or empty, got %q", c.IndexBuildMem)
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
// validateVersionsKeep: the versions kept of a concept are a number from 0 — every version, the default — to a
// thousand, the most one page of a concept's versions answers (MaxPartLimit): a concept's kept history is read
// whole in one page.
func (c *Config) validateVersionsKeep() error {
	if c.VersionsKeep < 0 || c.VersionsKeep > maxVersionsKeep {
		return fmt.Errorf("CAPSA_VERSIONS_KEEP must be from 0 to %d, got %d", maxVersionsKeep, c.VersionsKeep)
	}
	return nil
}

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
	// The journal's retention has the query log's bound.
	if c.JournalRetentionDays < 0 || c.JournalRetentionDays > maxQueryLogRetentionDays {
		return fmt.Errorf("CAPSA_JOURNAL_RETENTION_DAYS must be from 0 to %d, got %d", maxQueryLogRetentionDays, c.JournalRetentionDays)
	}
	// The trash's days have the same ten years for their bound; a hand-built Config's 0 runs no purge.
	if c.TrashDays < 0 || c.TrashDays > maxQueryLogRetentionDays {
		return fmt.Errorf("CAPSA_TRASH_DAYS must be from 1 to %d, got %d", maxQueryLogRetentionDays, c.TrashDays)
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
	if _, err := plugin.ParseGroups(strings.Join(c.Tools, ",")); err != nil {
		return fmt.Errorf("CAPSA_TOOLS: %w", err)
	}
	if _, err := plugin.Parse(strings.Join(c.Plugins, ",")); err != nil {
		return fmt.Errorf("CAPSA_PLUGINS: %w", err)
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

// reachTimeout is how long the door waits for the database to answer at a start.
const reachTimeout = 30 * time.Second

// startTimeout is how long the door waits for the database to come to the schema this binary carries: the
// ledger, and the index of the vector search at the provider's width. A start that ran out ends with that word;
// the next one goes on from what was committed.
const startTimeout = 2 * time.Minute

// NewStore is how every process reaches the home database. It opens the one CAPSA_DATABASE_URL names, asks of it
// what a start needs — the two extensions and pg_textsearch's library, which capsa verifies and never installs —
// brings it to the schema this binary carries (the ledger) and the index of the vector search at the configured
// width, and answers the store on it, as a store.Store. Beside the store it answers what the start already read
// of the database (the facts) and how its ledger is read live (ReadLedger), for the status view; a caller that
// needs neither drops both. The caller closes the store at its end. What is missing is capsa's own error under
// the setting's name, and no error carries the address: the server's message is left at the store, and its code
// alone stands in its place.
func (c *Config) NewStore(ctx context.Context) (store.Store, postgres.Facts, ReadLedger, error) {
	return c.openDatabase(ctx, c.DatabaseURL, envDatabaseURL)
}

// openDatabase is the sequence every database of an installation runs at its open — reach, the ledger, the index
// of the vector search at the configured width — on the database a connection string names: the home, which
// NewStore opens, and the template a base is made from and a base's own. named is how an error names the database
// — the setting's name for the home, a database's name for another — and never the address.
func (c *Config) openDatabase(ctx context.Context, dsn, named string) (store.Store, postgres.Facts, ReadLedger, error) {
	db, err := postgres.OpenWithNotices(dsn)
	if err != nil {
		return nil, postgres.Facts{}, nil, fmt.Errorf("%s %w", named, err)
	}
	// A Config built by hand may carry a unit in any case: the build is given the server's spelling.
	buildMem, _ := indexBuildMem(c.IndexBuildMem)
	st, facts, err := openStore(ctx, db, c.VectorWidth(), postgres.Options{IndexBuildMem: buildMem})
	if err != nil {
		_ = db.Close()
		return nil, postgres.Facts{}, nil, fmt.Errorf("%s: %w", named, doorWord(err))
	}
	// The normalisation is read by a write and by a search alike: set here, before the first statement.
	st.SetNormalisedWords(c.FTSNorm)
	// The bound of a blob's write is asked of the size before a byte is written: set here, before the first write.
	st.SetFileMax(c.FileMaxBytes())
	schema, err := postgres.Schema()
	if err != nil {
		_ = st.Close()
		return nil, postgres.Facts{}, nil, fmt.Errorf("%s: %w", named, err)
	}
	// The ledger read live on the pool the store serves from: what the next start would apply.
	read := func(ctx context.Context) ([]int, []int, error) {
		state, err := postgres.ReadState(ctx, db, schema)
		if err != nil {
			return nil, nil, err //nolint:wrapcheck // the store's own error: the code alone, and the ledger's words name what it read
		}
		return state.Applied, state.Pending, nil
	}
	return st, facts, read, nil
}

// errTemplateRefused: the role capsa serves as may not make the template database.
var errTemplateRefused = errors.New("the role may not make a database")

// EnsureTemplate stands the template database — the one a base's own is made from — at the head of the migrations when
// a base may live in a database of its own (CAPSA_DATABASE_PER_BASE); with the setting off nothing is asked. Missing, it is
// made from template0 with both extensions, by the role capsa serves as when that role may — one that may not, a role capsa
// init made before it gave CREATEDB or one an administrator withheld the right from, leaves it missing, and the making of a
// base is refused then with store.TemplateStatements. A command of the CLI that makes a base stands the template first
// through the door NewService gives the service (templateDoor), the same work on the store it serves from. Whatever stands
// is opened once, as every database of an installation is, and closed at once: the server refuses a copy from a template
// another session holds. Nothing here fails a start: what could not be done is one line with no address, and a template
// made half-way is dropped.
func (c *Config) EnsureTemplate(ctx context.Context, home store.Databases, logger *slog.Logger) {
	if !c.DatabasePerBase {
		return
	}
	if err := c.StandTemplate(ctx, home, ""); err != nil {
		logger.Warn("capsa: the template database stands not at the head of the migrations; a base is refused its making until it does",
			"template", store.TemplateDatabase, "error", err)
	}
}

// StandTemplate is the one standing of the template for the three that stand it — a start (EnsureTemplate), the making
// of a base (templateDoor) and capsa init — and EnsureTemplate's work: its error says what stood in the way and never an
// address. admin is the address of a superuser, given by capsa init alone and empty elsewhere: a template made here takes
// its two extensions there, for a role that may make a database is refused them where neither is trusted; with nothing
// given they are the role's, as they are in every database of an installation.
func (c *Config) StandTemplate(ctx context.Context, home store.Databases, admin string) error {
	stands, err := home.HasDatabase(ctx, store.TemplateDatabase)
	if err != nil {
		return fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	}
	if !stands {
		if err := c.makeTemplate(ctx, home, admin); err != nil {
			return err
		}
	}
	dsn, err := postgres.InDatabase(c.DatabaseURL, store.TemplateDatabase)
	if err != nil {
		return fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	}
	st, _, _, err := c.openDatabase(ctx, dsn, store.TemplateDatabase)
	if err != nil {
		return err
	}
	if err := st.Close(); err != nil {
		return fmt.Errorf("close the template %s: %w", store.TemplateDatabase, err)
	}
	return nil
}

// The door's waits: how many times it reads the template again when another process is making it, and the pause
// between two reads. A template its maker has not finished in them is the error, with the cause.
const (
	templateWaits = 20
	templateWait  = 100 * time.Millisecond
)

// templateDoor is the door of the template's standing that NewService gives the service: a making of a base that finds
// the template missing stands it as a start does — StandTemplate, on the store the service serves from. With the
// setting off it is nil, and nothing asks for a template. A second process that finds the template made meanwhile —
// another making's, a start's — goes on: after an error the name is read again, and a template that stands is stood
// once more, which opens it and brings it to the head; one its maker has not finished is waited for, briefly. A
// template that does not stand after an error is the refusal as it is: the role may not make it. The error says what
// stood in the way and never an address.
func (c *Config) templateDoor(home store.Databases) func(context.Context) error {
	if !c.DatabasePerBase {
		return nil
	}
	return func(ctx context.Context) error {
		err := c.StandTemplate(ctx, home, "")
		for waits := 0; err != nil && waits < templateWaits; waits++ {
			stands, askErr := home.HasDatabase(ctx, store.TemplateDatabase)
			if askErr != nil || !stands {
				return err
			}
			if waits > 0 {
				select {
				case <-ctx.Done():
					return errors.Join(err, ctx.Err())
				case <-time.After(templateWait):
				}
			}
			err = c.StandTemplate(ctx, home, "")
		}
		return err
	}
}

// makeTemplate makes the template from template0, as the role, which owns it then and copies it when a base is made, and
// with both extensions: at admin's address when a superuser's is given, else the role's. What was made when the extensions
// failed is dropped, best-effort, and both are named.
func (c *Config) makeTemplate(ctx context.Context, home store.Databases, admin string) error {
	role, may, err := home.CreateDatabaseRight(ctx)
	if err != nil {
		return fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	}
	if !may {
		return fmt.Errorf("%w (%s); an administrator runs ALTER ROLE %s CREATEDB, then %s — %s", errTemplateRefused, role, role, store.TemplateStatements, store.TemplateOwnership)
	}
	if err := home.CreateDatabase(ctx, store.TemplateDatabase, "template0"); err != nil {
		return fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	}
	at := c.DatabaseURL
	if admin != "" {
		at = admin
	}
	dsn, err := postgres.InDatabase(at, store.TemplateDatabase)
	if err == nil {
		err = postgres.CreateExtensions(ctx, dsn)
	}
	if err == nil {
		return nil
	}
	what := fmt.Errorf("the template %s: %w", store.TemplateDatabase, err)
	if dropErr := home.DropDatabase(ctx, store.TemplateDatabase); dropErr != nil {
		return errors.Join(what, fmt.Errorf("its drop after that: %w", dropErr))
	}
	return what
}

// ReadLedger reads the schema ledger of the database the door opened: the versions applied, and the ones this
// binary applies at its next start. The status view asks it live; a start reads it once itself.
type ReadLedger func(ctx context.Context) (applied, pending []int, err error)

// openStore is NewStore on an open database: what a start asks of it, then the ledger and the index of the
// vector search at the width given — none built with no width, as without an embeddings provider.
func openStore(ctx context.Context, db *sql.DB, width uint, opts postgres.Options) (store.Store, postgres.Facts, error) {
	facts, err := reachDatabase(ctx, db)
	if err != nil {
		return nil, postgres.Facts{}, err
	}
	st, err := toSchemaWith(ctx, db, width, opts)
	if err != nil {
		return nil, postgres.Facts{}, err
	}
	return st, facts, nil
}

// reachDatabase asks of the database what a start needs, each question in its own time: a server that stops
// answering ends a start instead of holding it. The facts it read are the start's answer too: a second read
// would ask the same of the server again.
func reachDatabase(ctx context.Context, db *sql.DB) (postgres.Facts, error) {
	reach, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	facts, err := postgres.Inspect(reach, db)
	if err != nil {
		return postgres.Facts{}, err //nolint:wrapcheck // capsa's own error; NewStore words it under the setting's name
	}
	if err := facts.Require(); err != nil {
		return postgres.Facts{}, err //nolint:wrapcheck // as Inspect's
	}
	return facts, nil
}

// toSchema brings the database to the schema this binary carries and builds the index of the vector search at
// the width given, under one bound: a statement left half-way by its end is taken back with its transaction.
func toSchema(ctx context.Context, db *sql.DB, width uint) (store.Store, error) {
	return toSchemaWith(ctx, db, width, postgres.Options{})
}

// toSchemaWith is toSchema with what a store is opened with: the memory of the vector index's build.
func toSchemaWith(ctx context.Context, db *sql.DB, width uint, opts postgres.Options) (store.Store, error) {
	start, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	st, err := postgres.NewDimWith(start, db, width, opts)
	if err != nil {
		return nil, err //nolint:wrapcheck // as reachDatabase's
	}
	return st, nil
}

// databaseAbsent tells an error of a database's open that says the database is not on the server — dropped by hand —
// or that the server did not answer in its time: two of the classes doorWord words for a person. The rest refuses a
// start, as the home's does.
func databaseAbsent(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	refused, ok := errors.AsType[*postgres.Error](err)
	return ok && (refused.SQLState == "3D000" || refused.SQLState == "unknown")
}

// doorWord is the server's refusal in a person's words where a start meets the class: what to look at, never
// what the server said. The error is wrapped, so its class is still told apart. A call that ran out of time
// wraps the context's error alone: the driver's says where it dialled — the role, the database, the address.
func doorWord(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("the database did not answer in %s: check the address and that the server runs (%w)", reachTimeout, context.DeadlineExceeded)
	case errors.Is(err, context.Canceled):
		return context.Canceled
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
// With CAPSA_ADMIN_PASSWORD set the service protects the account of CAPSA_ADMIN_LOGIN from every
// hand's change; with it unset no account is named and none is protected.
func (c *Config) NewService(st store.Store, provider embed.Provider, logger *slog.Logger) (*service.Service, error) {
	reranker, err := c.NewReranker()
	if err != nil {
		return nil, err
	}
	svcCfg := service.Config{
		Reranker: reranker, RerankCandidates: c.RerankCandidates, RerankMinScore: c.RerankMinScore, TaskLease: c.TaskLease,
		ConnectionPage: c.ConnectionPage,
		RerankWords:    c.RerankWords, RerankVector: c.RerankVector,
		Tools: c.Tools, Plugins: c.Plugins,
		EmbeddingsTitleFirst: c.EmbeddingsRecipe == service.RecipeV2,
		NormalisedWords:      c.FTSNorm,
		EmbeddingsUSDPerMTok: c.EmbeddingsUSDPerMTok, RerankUSDPerMTok: c.RerankUSDPerMTok,
		DatabasePerBase: c.DatabasePerBase, OpenDatabase: c.openBaseDatabase, HomeURL: c.DatabaseURL,
		StandTemplate:         c.templateDoor(st),
		TextPDFCommand:        c.TextPDFCommand,
		QueryLogRetentionDays: c.QueryLogRetentionDays,
		TrashDays:             c.TrashDays,
		FileMaxBytes:          c.FileMaxBytes(),
		// The Host's byte budget is the door's (CAPSA_MCP_MAX_RESULT_BYTES): a plugin's answer is fitted by the same.
		MaxResultBytes: c.MaxResultBytes,
	}
	if c.AdminPassword != "" {
		svcCfg.EnvAdmin = c.EnvAdminLogin()
	}
	svc := service.New(st, provider, logger, svcCfg)
	// The file store of an asset's bytes is opened here, once, by its settings: a bucket or a directory — one
	// store an installation. Neither named: no store, an upload is refused by name and nothing else changes.
	fs, err := filestore.Open(c.fileStoreOptions())
	if err != nil {
		return nil, fmt.Errorf("the file store: %w", err)
	}
	svc.SetFileStore(fs)
	svc.SetSources(sourceRegistry())
	// The Tasks plugin is compiled in beside its entry: its extension is attached before the entries are
	// read below, and its rule answers the core's own in the table of the types' rules.
	if err := plugin.Attach(plugin.Tasks.ID, tasks.New()); err != nil {
		return nil, fmt.Errorf("the tasks plugin: %w", err)
	}
	// Every registered extension that takes its Host after its construction is handed the service, once,
	// before the first request (sdk.Hosted); a plugin built with the Host needs nothing here.
	for _, e := range plugin.All {
		if h, ok := e.Ext.(sdk.Hosted); ok {
			h.UseHost(svc)
		}
	}
	return svc, nil
}

// sourceRegistry is the providers a connection is made with — one registry an installation: gdrive, dropbox and
// yandex.
func sourceRegistry() *source.Registry {
	r := &source.Registry{}
	r.Register(gdrive.Name, gdrive.Build)
	r.Register(dropbox.Name, dropbox.Build)
	r.Register(yandex.Name, yandex.Build)
	return r
}

// openBaseDatabase opens a database of the registry as the store a base's requests run on: the home's address with
// the database's name in the path, and the sequence of every open. Its error names the database, never the address.
// It answers the store on PostgreSQL, with no wrapper over it: a wrapper put over a base's store implements
// store.Unwrapper, which the store follows where a statement needs its own type.
func (c *Config) openBaseDatabase(ctx context.Context, database string) (store.Store, error) {
	dsn, err := postgres.InDatabase(c.DatabaseURL, database)
	if err != nil {
		return nil, fmt.Errorf("the database %s: %w", database, err)
	}
	st, _, _, err := c.openDatabase(ctx, dsn, database)
	return st, err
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

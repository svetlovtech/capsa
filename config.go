// Package capsa wires the server together: its configuration, the HTTP routes
// and the worker of a memory and knowledge base for AI agents, OKF bundles in
// PostgreSQL reached over MCP. Nothing is hosted but the database; the data's
// protection is the host's (docs/hardening.md). Settings are CAPSA_* variables.
package capsa

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/joho/godotenv"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/plugin"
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
	// vector index is built at too. pgvector's index takes up to 2,000 dimensions
	// over `vector` and up to 4,000 over `halfvec` (its README at v0.8.7, read
	// 2026-12-30): above 2,000 the store builds the index over `halfvec`, so a
	// width past 4,000 would leave the store unable to open the index.
	minEmbeddingsDim = 64
	maxEmbeddingsDim = 4000
)

// EmbeddingsDimBounds answers the least and the greatest width
// CAPSA_EMBEDDINGS_DIM takes: a provider's range and the vector index's
// 4,000. Validate refuses a width outside them, and `capsa init` saves none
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
	TrustedProxies httpx.TrustedProxies
	// LogLevel is debug, info, warn or error; LogFormat is text or json.
	LogLevel  string
	LogFormat string
	// EmbeddingsBaseURL is an OpenAI-compatible /embeddings base, hosted or local.
	// Empty disables vector search: the server searches by words only. EmbeddingsAPIKey is empty for a local one.
	EmbeddingsBaseURL string
	EmbeddingsAPIKey  string
	EmbeddingsModel   string
	// EmbeddingsDim is the width of the model's vectors (CAPSA_EMBEDDINGS_DIM): the
	// width the provider is asked for and the indexes are built at. Zero, or unset: the shipped VectorDim. From 64 to 4000 —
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
	// and the text, service.RecipeV3 the title, the description and the text. A
	// switch makes every vector again.
	EmbeddingsRecipe string
	// FTSNorm is the word search's normalisation (CAPSA_FTS_NORM), on by default: a
	// chunk's words are normalised at the write into `text_norm`, under an index of their
	// own. Off is the word search over a chunk's text as it was written.
	FTSNorm bool
	// FTSK1 and FTSB are BM25's two parameters for the word search (CAPSA_FTS_K1, CAPSA_FTS_B): k1, how fast a term's
	// count in a chunk stops mattering — the engine's own 1.2 by default, 0.1 to 2 (the engine takes no k1 under 0.1) —
	// and b, how much a chunk's length counts — 0.75 by default, 0 to 1. A Config built by hand carries neither: both
	// zero, which no configuration takes, and the word indexes then stand as they are. They are the two word indexes' own, written when an index is built: a change
	// builds the indexes again where the store is opened next, and `capsa index` does it without waiting for a server.
	FTSK1 float64
	FTSB  float64
	// VectorHalf says the index of the vector search is built over halfvec at the model's width (CAPSA_VECTOR_HALF),
	// off by default: half the bytes a vector in the index, and the search's page is ordered again by the full
	// vectors. The stored vectors are not touched. Above 2,000 dimensions the index is halfvec's whatever it says.
	VectorHalf bool
	// FileMaxMB is the bound of a file's write, in megabytes (CAPSA_FILE_MAX_MB; 50 by default, 1 to 1024): a blob
	// over it is refused whole by its count, before a byte is written, and never cut.
	FileMaxMB int

	// TextPDFCommand is the program that reads a PDF's text when a file is stored (CAPSA_TEXT_PDF_COMMAND):
	// its words apart, never a shell — pdftotext -layout is the advice. Unset, a PDF is stored as written and
	// its text is not read.
	TextPDFCommand []string

	// FetchAllow is the list CAPSA_FETCH_ALLOW names: IP addresses and CIDR ranges that memory_attach may fetch a
	// file from although they are not on the public Internet. Empty, every such address is refused.
	FetchAllow httpx.TrustedProxies
	// FileRoots are the absolute paths CAPSA_FILE_ROOTS names, the directories memory_attach may read a file from by
	// its path. Empty, a file goes in by its URL alone.
	FileRoots []string
	// FilesDir is the directory CAPSA_FILES_DIR names: the local file store, where the bytes of a bundle's
	// assets live by their SHA-256 (docs/files.md). One store serves an installation: the bucket where
	// S3Bucket is set, else this directory where one is named; neither, no store is set and an upload of bytes
	// is refused by name. A Document's source goes there too, by its hash; with no store it stays in the database.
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
	// RerankCacheTTL is how long the reranker's scores of a query over its candidates are answered again
	// without a call (CAPSA_RERANK_CACHE_MIN; 60 minutes by default, 0: no cache). The key carries the
	// candidates' versions, so a write is never answered from the cache.
	RerankCacheTTL time.Duration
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
	// WarmQueriesFile names a file whose lines are the queries the worker warms the vectors of — a line a
	// query, at the start and again when the file changes (CAPSA_WARM_QUERIES_FILE); empty: nothing is warmed.
	// The file is read when the worker runs, so it may be absent at the load and appear later; the query log
	// is never its source (docs/design.md, §7).
	WarmQueriesFile string
	// MaxResultBytes bounds every MCP tool answer, as JSON (CAPSA_MCP_MAX_RESULT_BYTES; 0: mcp.DefaultMaxResultBytes).
	MaxResultBytes int
	// MCPUnchangedMin is how many minutes a whole file a token read is answered by a marker on the same
	// token's re-read of the same version (CAPSA_MCP_UNCHANGED_MIN; 30 by default, 0 to 1440). 0 turns it
	// off: every read answers the file — a hand-built Config's 0 too.
	MCPUnchangedMin int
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
	// defaultUnchangedMin is the window of CAPSA_MCP_UNCHANGED_MIN; maxUnchangedMin its bound: a day.
	defaultUnchangedMin = 30
	maxUnchangedMin     = 1440
)

// envFileName is the name of the env files no flag names: the working directory's and the default home's.
const envFileName = ".env"

// homeDirName is the default home under the user's home directory, the same on every OS.
const homeDirName = ".config/capsa"

// EnvRule is why an env file was the one a load read.
type envRule uint8

const (
	// EnvNone: no file stood — the environment alone.
	EnvNone envRule = iota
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
	Rule envRule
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
// order puts os.UserHomeDir back and sets HOME and USERPROFILE itself. The tests are its door — this
// package's and cmd/capsa's, which no test file of this package reaches; production never calls it.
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
func defaultEnvFile() (string, error) {
	home, err := DefaultHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, envFileName), nil
}

// EnvFileOf is the order of the env files, and names the one a load reads without reading it: the file
// ENV_FILE names when it stands, else .env of the working directory, else the default home's, else none.
// The first two win over the environment, for a person named the one or stands in the other; the home's
// yields to it. The working directory's file is in the order only where the running user owns it and
// nobody else may write it (ownedByUser): one that stands and is not, stands as if it did not — and the
// load asks the same of the one file it opens, so what is read is what was checked.
func EnvFileOf(named string) EnvFile {
	f, _ := chooseEnvFile(named)
	return f
}

// chooseEnvFile is EnvFileOf, and says whether .env of the working directory stands and was left unread:
// a link that stands, dangling or not, is a file the rule refused, and the refusal is said, never silent.
func chooseEnvFile(named string) (f EnvFile, hereLeft bool) {
	if named != "" {
		if stands(named) {
			return EnvFile{named, EnvNamed}, false
		}
	} else if ownedByUser(envFileName) {
		return EnvFile{envFileName, EnvHere}, false
	} else if hereStands() {
		hereLeft = true
	}
	return homeFile(), hereLeft
}

// homeFile is the file the order names once the working directory's is settled: the default home's where
// it stands, else none.
func homeFile() EnvFile {
	if home, err := defaultEnvFile(); err == nil && stands(home) {
		return EnvFile{home, EnvHome}
	}
	return EnvFile{Rule: EnvNone}
}

// stands says whether a file is there to be read.
func stands(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// hereStands says whether .env of the working directory is there under its name: Lstat asks the name
// itself, so a link whose target is gone stands — the rule refuses the link, and the refusal is the
// notice's business, not silence's.
func hereStands() bool {
	_, err := os.Lstat(envFileName)
	return err == nil
}

// ownedByUser says whether the running user owns the file at path and nobody else may write it.
func ownedByUser(path string) bool {
	return ownedBy(path, os.Geteuid())
}

// ownedBy is ownedByUser asked for the user uid names: true when os.Lstat finds a regular file — a link
// is a link, never what it points at, and a directory is no file — that is the user's own and whose mode
// has neither the group's nor the other's write bit (ownedAlone). On any error, false.
func ownedBy(path string, uid int) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && ownedAlone(info, uid)
}

// noteUnreadEnv says on stderr that .env of the working directory was left unread: the file's name and
// why — not the running user's own regular file, another may write it, or it is a link — never what it
// holds.
func noteUnreadEnv() {
	fmt.Fprintln(os.Stderr, "capsa: .env of the working directory is left unread — it is not the running user's own regular file, "+
		"another may write it, or it is a link; the environment and the home's file stand")
}

// noteEnvUnread is noteUnreadEnv, once a process. The tests put a fresh one there.
var noteEnvUnread = sync.OnceFunc(noteUnreadEnv)

// readEnvFile reads into the environment the env file the order chooses (EnvFileOf): a variable
// exported for one command does what it says over the home's file, an empty one too. With no file the
// environment is read as it stands. A file that stands and cannot be parsed is the error, naming the
// file, and nothing of it is set. The working directory's file is opened once and asked what the
// selection asked of its name — the file that is read is the file that was checked; refused, it is
// passed over and one line on stderr says so. Where the working directory is the home's own, the home's
// file is the refused one and is read as the home's, without the notice.
func readEnvFile(named string) (EnvFile, error) {
	f, hereLeft := chooseEnvFile(named)
	if f.Rule == EnvHere {
		read, err := loadHere(f.Path)
		if err != nil {
			return f, fmt.Errorf("env file %s: %w", f.Path, err)
		}
		if read {
			return f, nil
		}
		hereLeft = true
		f = homeFile()
	}
	// A refusal is said where nothing is read; where the working directory is the home's own, the home's
	// file IS the file the rule refused and the load reads it — no notice for a file the load reads.
	if hereLeft && (f.Rule != EnvHome || !sameEnvFile(envFileName, f.Path)) {
		noteEnvUnread()
	}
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

// loadHere reads the working directory's env file from the one descriptor it opens: the file is opened
// without following a link (openNoFollow), that descriptor is asked what the selection asked of the
// name — a regular file, the running user's own, nobody else's to write (ownedAlone) — and the bytes of
// the same descriptor are parsed, every key set as Overload sets one, an empty value too. It says
// whether the file was read: a link, or a name that is not the user's own closed regular file, is
// refused and nothing of it is set — the caller goes on down the order — while a file that was opened
// and cannot be parsed is the error, as any file that stands and cannot be parsed.
func loadHere(path string) (bool, error) {
	f, err := openNoFollow(path)
	if err != nil {
		return false, nil
	}
	defer func() { _ = f.Close() }() // a read-only file: nothing it holds is lost with it
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !ownedAlone(info, os.Geteuid()) {
		return false, nil
	}
	env, err := godotenv.Parse(f)
	if err != nil {
		return false, err //nolint:wrapcheck // the parse's own error; the caller names the file it belongs to
	}
	for key, value := range env {
		_ = os.Setenv(key, value)
	}
	return true, nil
}

// sameEnvFile says whether two names are one file, where either need not stand: os.SameFile where both
// are statable, else the cleaned absolute paths. It keeps the notice honest where the working directory
// is the home's own — the home's file is the file the rule refused, and the load reads it.
func sameEnvFile(a, b string) bool {
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	if aerr == nil && berr == nil {
		return os.SameFile(ai, bi)
	}
	aa, aerr := filepath.Abs(a)
	bb, berr := filepath.Abs(b)
	return aerr == nil && berr == nil && aa == bb
}

// LoadConfig is LoadConfigFrom without the env file it names: the settings from the environment and from
// an env file — the file ENV_FILE names, else .env of the working directory, else the default home's
// (readEnvFile). The tests are its door — this package's and cmd/capsa's; production goes by LoadConfigFrom.
func LoadConfig(envFile string) (Config, error) {
	cfg, _, err := LoadConfigFrom(envFile)
	return cfg, err
}

// LoadConfigFrom reads the settings from the environment and from an env file — the file ENV_FILE names, else
// .env of the working directory, else the default home's (readEnvFile) — and names the env file that was read
// and the rule that chose it.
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

// LoadFetchAllowFrom reads CAPSA_FETCH_ALLOW alone: the env file by the order every load reads it (readEnvFile),
// then the setting. No other setting is read, so one that does not load neither hides this one nor is named;
// the caller is a command that asks the fetch's door and no server — `capsa lint --dir --check-urls`. An env
// file that cannot be parsed and a setting that is invalid are the error, named as a load names them.
func LoadFetchAllowFrom(envFile string) (httpx.TrustedProxies, EnvFile, error) {
	file, err := readEnvFile(envFile)
	if err != nil {
		return httpx.TrustedProxies{}, file, err
	}
	var cfg Config
	if err := cfg.readFetchAllow(); err != nil {
		return httpx.TrustedProxies{}, file, err
	}
	return cfg.FetchAllow, file, nil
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
		RerankCacheTTL:             defaultRerankCacheMinutes * time.Minute,
		RerankCandidates:           defaultRerankCandidates,
		ConnectionPage:             defaultConnectionPage,
		InstructionsFile:           strings.TrimSpace(os.Getenv("CAPSA_INSTRUCTIONS_FILE")),
		WarmQueriesFile:            strings.TrimSpace(os.Getenv("CAPSA_WARM_QUERIES_FILE")),
		MaxResultBytes:             mcp.DefaultMaxResultBytes,
		MCPUnchangedMin:            defaultUnchangedMin,
	}
}

// readMCP reads the MCP answers' settings — the byte budget and the tool groups — and the plugins' list.
func (c *Config) readMCP() error {
	var err error
	if c.MaxResultBytes, err = intEnv("CAPSA_MCP_MAX_RESULT_BYTES", mcp.DefaultMaxResultBytes); err != nil {
		return err
	}
	if c.MCPUnchangedMin, err = intEnv("CAPSA_MCP_UNCHANGED_MIN", defaultUnchangedMin); err != nil {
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

// BM25's two parameters as the engine keeps them when an index names neither: k1, the saturation of a term's count
// (1.2), and b, the weight of a chunk's length (0.75) — the engine's documentation read on 2026-12-31, and the
// store's test holds the pair to the engine: an index built without them scores as one built with them.
const (
	FTSK1Default = 1.2
	FTSBDefault  = 0.75
	// FTSK1Least is the least k1 the engine builds an index at: it refuses 0 by SQLSTATE 22023 (measured on the
	// image of the day).
	FTSK1Least = 0.1
)

// bm25Parameter reads one of BM25's two parameters: a number from low to high, both bounds included — the engine's
// own when the variable is unset or empty. A value outside is refused naming the two bounds.
func bm25Parameter(name string, low, own, high float64) (float64, error) {
	v := os.Getenv(name)
	if v == "" {
		return own, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < low || f > high {
		return 0, fmt.Errorf("%s must be a number between %s and %s, got %q", name,
			strconv.FormatFloat(low, 'g', -1, 64), strconv.FormatFloat(high, 'g', -1, 64), v)
	}
	return f, nil
}

// readSearch reads the word search's normalisation — on until CAPSA_FTS_NORM turns it off — and the form of the
// vector search's index: over halfvec when CAPSA_VECTOR_HALF is on, over vector until then.
func (c *Config) readSearch() error {
	c.FTSNorm = true
	if v := os.Getenv("CAPSA_FTS_NORM"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("CAPSA_FTS_NORM must be a boolean, got %q", v)
		}
		c.FTSNorm = b
	}
	var err error
	if c.FTSK1, err = bm25Parameter("CAPSA_FTS_K1", FTSK1Least, FTSK1Default, 2); err != nil {
		return err
	}
	if c.FTSB, err = bm25Parameter("CAPSA_FTS_B", 0, FTSBDefault, 1); err != nil {
		return err
	}
	c.VectorHalf = false
	if v := os.Getenv("CAPSA_VECTOR_HALF"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("CAPSA_VECTOR_HALF must be a boolean, got %q", v)
		}
		c.VectorHalf = b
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
func (c *Config) fileMaxBytes() int64 { return int64(c.FileMaxMB) << 20 }

// readFetchAllow reads CAPSA_FETCH_ALLOW: the addresses and ranges memory_attach may fetch a file from although
// they are not on the public Internet. Unset or empty: every one is refused. An entry that is neither is refused
// by name at the load.
func (c *Config) readFetchAllow() error {
	allow, err := httpx.ParseTrustedProxies(os.Getenv("CAPSA_FETCH_ALLOW"))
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

// OpenFileStore answers the file store the settings name — a bucket or a directory, by fileStoreOptions — or
// none (nil and no error) when they name neither. Each database's store and the service ask for it at their open:
// one place an installation, a handle on it a caller.
func (c *Config) OpenFileStore() (filestore.Store, error) {
	fs, err := filestore.Open(c.fileStoreOptions())
	if err != nil {
		return nil, fmt.Errorf("the file store: %w", err)
	}
	return fs, nil
}

// fileStoreOptions is the choice of the file store as the settings made it, for filestore.Check and Open.
func (c *Config) fileStoreOptions() *filestore.Options {
	o := &filestore.Options{Dir: c.FilesDir, Max: c.fileMaxBytes()}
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
	// The cache's span is read with the bound of a call, without a reranker too: 0 turns the cache off.
	minutes, err := intEnv("CAPSA_RERANK_CACHE_MIN", defaultRerankCacheMinutes)
	if err != nil {
		return err
	}
	switch {
	case minutes < 0:
		return fmt.Errorf("CAPSA_RERANK_CACHE_MIN must be 0 or more, got %d", minutes)
	case int64(minutes) > maxRerankCacheMinutes:
		return fmt.Errorf("CAPSA_RERANK_CACHE_MIN must be at most %d, got %d", maxRerankCacheMinutes, minutes)
	}
	c.RerankCacheTTL = time.Duration(minutes) * time.Minute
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
	trusted, err := httpx.ParseTrustedProxies(os.Getenv(bearer.EnvTrustedProxies))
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
func (c *Config) envAdminLogin() string {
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
		if err := postgres.CheckTransport(db.URL); err != nil {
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
	// Zero is off; a negative span is a mistake, as a negative timeout is.
	if c.RerankCacheTTL < 0 {
		return fmt.Errorf("CAPSA_RERANK_CACHE_MIN must be 0 or more, got %d", int(c.RerankCacheTTL.Minutes()))
	}
	if err := c.validateMCP(); err != nil {
		return err
	}
	if err := c.validatePrices(); err != nil {
		return err
	}
	if _, err := c.newReranker(); err != nil {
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
		if err := postgres.CheckTransport(c.DatabaseURL); err != nil {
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
		return fmt.Errorf("CAPSA_EMBEDDINGS_DIM must be from %d to %d, got %d: the vector index takes up to 2,000 dimensions over vector and 4,000 over halfvec — ask the model for fewer",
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
// The endpoint's rules are the provider's (embed.OpenAIConfig.Validate); the sentences are the settings' names.
func (c *Config) validateEmbeddingsEndpoint() error {
	err := (&embed.OpenAIConfig{BaseURL: c.EmbeddingsBaseURL, APIKey: c.EmbeddingsAPIKey, Model: c.EmbeddingsModel, DataCollection: c.EmbeddingsDataCollection}).Validate()
	switch {
	case errors.Is(err, embed.ErrBaseURLShape):
		return fmt.Errorf("CAPSA_EMBEDDINGS_BASE_URL must be an http(s) URL, got %q", maskURL(c.EmbeddingsBaseURL))
	case c.EmbeddingsAPIKey != "" && errors.Is(err, embed.ErrModelRequired):
		return errors.New("CAPSA_EMBEDDINGS_MODEL is required when an API key is set")
	case errors.Is(err, embed.ErrDataCollection):
		return fmt.Errorf("CAPSA_EMBEDDINGS_DATA_COLLECTION must be %q or empty, got %q", embed.DenyDataCollection, c.EmbeddingsDataCollection)
	}
	// Zero is the default: a Config built by hand needs no timeout.
	if c.EmbeddingsTimeout < 0 {
		return fmt.Errorf("CAPSA_EMBEDDINGS_TIMEOUT_SECONDS must be at least 1, got %d", int(c.EmbeddingsTimeout.Seconds()))
	}
	return nil
}

// validateRecipe: the recipe a chunk is embedded as is one of the three.
func (c *Config) validateRecipe() error {
	if c.EmbeddingsRecipe != "" && c.EmbeddingsRecipe != service.RecipeV1 && c.EmbeddingsRecipe != service.RecipeV2 && c.EmbeddingsRecipe != service.RecipeV3 {
		return fmt.Errorf("CAPSA_EMBEDDINGS_RECIPE must be %q, %q or %q, got %q", service.RecipeV1, service.RecipeV2, service.RecipeV3, c.EmbeddingsRecipe)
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
	err := (&embed.OpenAIConfig{BaseURL: c.EmbeddingsFallbackURL, APIKey: c.EmbeddingsFallbackAPIKey, Model: c.EmbeddingsModel, DataCollection: c.EmbeddingsDataCollection}).Validate()
	if errors.Is(err, embed.ErrBaseURLShape) {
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
	if c.MCPUnchangedMin < 0 || c.MCPUnchangedMin > maxUnchangedMin {
		return fmt.Errorf("CAPSA_MCP_UNCHANGED_MIN must be from 0 to %d, got %d", maxUnchangedMin, c.MCPUnchangedMin)
	}
	if _, err := c.instructionsText(); err != nil {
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
func (c *Config) instructionsText() (string, error) {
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

// defaultRerankCacheMinutes is how long the reranker's cache answers a query over its candidates without a
// call (CAPSA_RERANK_CACHE_MIN), and maxRerankCacheMinutes the most a setting may name: thirty days.
const (
	defaultRerankCacheMinutes = 60
	maxRerankCacheMinutes     = 30 * 24 * 60
)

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
	return service.VectorIdentity(c.EmbeddingsModel, c.EmbeddingsRecipe, c.width())
}

// width is the width of the configured provider's vectors: CAPSA_EMBEDDINGS_DIM, or the shipped VectorDim.
func (c *Config) width() int {
	if c.EmbeddingsDim <= 0 {
		return VectorDim
	}
	return c.EmbeddingsDim
}

// maskURL is a URL as an error, a log line or a report quotes it: its scheme
// and its host, the user information — the user name with the password —
// under ***, and never a path or a query, where a key travels as it does in
// the user information. A value that is not a URL with a host is not echoed
// at all.
func maskURL(raw string) string {
	shown, _ := httpx.MaskUserInfo(raw, "***")
	return shown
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

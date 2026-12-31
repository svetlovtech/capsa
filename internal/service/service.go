// Package service is capsa's domain logic: OKF bundles in and out, concepts
// with their chunks and edges, tasks with their lease, search, agent tokens, and the audit trail behind every write.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/filetext"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/sdk"
)

var (
	ErrNoBundle  = errors.New("capsa: bundle not found")
	ErrForbidden = errors.New("capsa: token may not access this bundle")
	// ErrInvalidConcept marks a file that is not an OKF concept (no `type`).
	ErrInvalidConcept = errors.New("capsa: not a concept")
	ErrInvalidScope   = errors.New("capsa: unknown scope")
	ErrInvalidPath    = errors.New("capsa: invalid concept path")
	// ErrNoEmbeddings is returned by IndexPending when no provider is configured.
	errNoEmbeddings = errors.New("capsa: no embedding provider configured")
)

// Config tunes a Service.
type Config struct {
	// MaxLimit caps how many results one search may return (0 = 50).
	MaxLimit int
	// DefaultLimit is what a search without a limit returns (0 = 8).
	DefaultLimit int
	// MaxResultBytes is the byte budget of a door's answer, as the Host's Fit measures it (CAPSA_MCP_MAX_RESULT_BYTES;
	// 0: sdk.BudgetBytes, the doors' default).
	MaxResultBytes int
	// Reranker scores the best vector hits with a cross-encoder before the answer is cut to the limit (nil: the vector order stands).
	Reranker rerank.Provider
	// RerankCandidates is how many concepts the reranker sees — the best chunk of each (0 = 20).
	RerankCandidates int
	// ConnectionPage is the most changes one pass of a connection reads (0 = 100).
	ConnectionPage int
	// RerankMinScore drops reranked hits below this relevance (0: keep all).
	RerankMinScore float32
	// RerankWords is whether the configured reranker orders the answer of the word search and RerankVector
	// of the vector search (CAPSA_RERANK_WORDS, CAPSA_RERANK_VECTOR). A request's own choice stands over
	// both: Query.SkipRerank leaves the reranker out, Query.RerankOn asks for it.
	RerankWords  bool
	RerankVector bool
	// RerankCacheTTL is how long the reranker's scores of a query over its candidates are answered again
	// without a call (CAPSA_RERANK_CACHE_MIN; 0: no cache, and a Config built by hand has none).
	RerankCacheTTL time.Duration
	// Tools is the installation's tool groups as CAPSA_TOOLS leaves them (mcp.ParseGroups); empty: the
	// three on by default. A token's own groups narrow its catalog and are not among them (ToolGroups).
	Tools []string
	// Plugins is the list CAPSA_PLUGINS names, as LoadConfig read it: nil — unset — and the console's rows
	// decide each plugin's state; set, and a plugin is on if and only if the list names it (plugins.go).
	Plugins []string
	// TaskLease is how long a claim holds a task (0: DefaultTaskLease).
	TaskLease time.Duration
	// EmbeddingsBaseURL is CAPSA_EMBEDDINGS_BASE_URL as configured: where the provider is asked for a vector.
	// An answer names it as ShowEndpoint does — the scheme and the host — and never as written.
	EmbeddingsBaseURL string
	// EmbeddingsRecipe is what text a chunk is embedded as — RecipeV1, RecipeV2 (the default) or
	// RecipeV3 (CAPSA_EMBEDDINGS_RECIPE names it; "" is v1). It is part of a vector's identity
	// (Service.chunkIdentity).
	EmbeddingsRecipe string
	// NormalisedWords is the word search's opt-in normalisation (CAPSA_FTS_NORM=1): `capsa index`
	// makes the `text_norm` of the chunks a write left without it (NormalisedWordsPass). Off, nothing of
	// it is on any path.
	NormalisedWords bool
	// EmbeddingsUSDPerMTok and RerankUSDPerMTok are the prices the usage's tokens are estimated at, in USD per
	// million (CAPSA_EMBEDDINGS_USD_PER_MTOK, CAPSA_RERANK_USD_PER_MTOK): nil names none, and the tokens stand alone.
	EmbeddingsUSDPerMTok *float64
	RerankUSDPerMTok     *float64
	// QueryLogRetentionDays is how many days the query log keeps a logged search (CAPSA_QUERYLOG_RETENTION_DAYS; 0:
	// every row). The trends read it: the pair of the misses is answered only when both its windows lie whole inside it.
	QueryLogRetentionDays int
	// TrashDays is how many days a deleted concept stays in the trash (CAPSA_TRASH_DAYS): the listing of the
	// trash answers the days left to the purge from it.
	TrashDays int
	// DatabasePerBase is whether a base lives in a database of its own in the instance of the home
	// (CAPSA_DATABASE_PER_BASE), named by the registry's row. Off, every base is the home's and no path changes.
	DatabasePerBase bool
	// TextPDFCommand is the program that reads a PDF's text when a file is stored (CAPSA_TEXT_PDF_COMMAND), its
	// words apart; empty: no PDF is read, whatever stands on the path.
	TextPDFCommand []string
	// FileMaxBytes is the bound of a file's write in bytes, CAPSA_FILE_MAX_MB (0: defaultFileMaxBytes) — the
	// door's refusal by the declared length and its count of a stream.
	FileMaxBytes int64
	// PDFTimeout is how long the PDF's reader may run (0: the reader's own bound).
	PDFTimeout time.Duration
	// OpenDatabase opens a database of the registry as a store. It is set beside DatabasePerBase; without either a
	// base is the home's. A wrapper put over the store implements store.Unwrapper.
	OpenDatabase openDatabase
	// HomeURL is the home's connection string. MigrateBases hands it to the store's move of a base, which reads it
	// when a missing template is stood and keeps it nowhere else; empty, a template that does not stand is not stood.
	HomeURL string
	// StandTemplate stands the template database a base's own is made from when a making finds it missing: the root
	// package sets it where it builds the service, and it is the work of a start — made from template0 with both
	// extensions, brought to the head. Nil — a service built by hand — a missing template is refused, as it always
	// was. The service reads no connection string of its own for it: the error of the door is the refusal's cause.
	StandTemplate func(ctx context.Context) error
	// EnvAdmin is the login of the administrator the environment names, while CAPSA_ADMIN_PASSWORD is
	// set: every hand's change to that account is refused with ErrEnvAdmin. Empty — the password
	// unset — no account is named, and none is protected. The protection is read from this field at
	// the call; no mark of it is stored anywhere.
	EnvAdmin string
}

// The embedding recipes — what text a chunk is embedded as. RecipeV1 is the chunk's breadcrumb and
// its text (okf.Chunk.Input); RecipeV2 puts the concept's title before the chunk's text; RecipeV3
// puts the concept's description between them where the concept has one — an opt-in, not a default
// moved. RecipeV2 is the default.
const (
	RecipeV1 = "v1"
	RecipeV2 = "v2"
	RecipeV3 = "v3"
)

// defaultRerankCandidates is how many concepts the reranker sees when Config.RerankCandidates is 0.
const defaultRerankCandidates = 20

// RerankerName is the reranker's name for the answer, "" when there is none.
func (c Config) RerankerName() string { //nolint:gocritic // a value receiver: the Config is read, and 272 bytes are no pointer to keep
	if c.Reranker == nil {
		return ""
	}
	return c.Reranker.Name()
}

// Service wires a store, the embedding provider and the audit log.
type Service struct {
	repo   store.Store
	embed  embed.Provider // nil: full-text search only
	logger *slog.Logger
	cfg    Config
	// console is the console's login: users, sessions and the throttle — users.go.
	console *console
	// tokens is the agent tokens — tokens.go.
	tokens *tokens
	// search is the search — search.go: *Service keeps Search as its one forwarder.
	search *search
	// now is the clock a stamp outside the tokens is read against — a connection's due, a plugin's reload, a
	// read's week, a review's mark, a webhook's retry, and the drop of a token whose life ended in BundleTokens
	// (members.go): time.Now, and a test's own. The tokens' own reads of a token's life take their clock.
	now func() time.Time
	// webhookLookup resolves a webhook's host for the rule of its address: nil is the system's resolver, and a
	// test's own names a private address for a public name. Asked at each check and never cached.
	webhookLookup webhookResolver
	// webhookClient is the one client the posts of a webhook go through (webhook_pass.go): the production's
	// refuses loopback and private at the dial, and a test's own stands in its place — the service's seam, never
	// an exception in the rule. Set before a pass runs.
	webhookClient *http.Client
	// providerFailure is the class of the last indexing pass's first failure ("" when the pass refused
	// nothing): read by the status from under any request, written by the worker.
	providerFailure atomic.Value
	// fallbackAsked counts the calls handed to the fallback endpoint since the process started, answered or refused:
	// the texts of each left for the second address, as the import's line names it (FallbackAsked). A count, never
	// a text.
	fallbackAsked atomic.Int64
	// fallbackAnswered counts the calls the fallback endpoint answered since the process started (FallbackAnswered).
	fallbackAnswered atomic.Int64
	// baseStores are the stores of the bases in a database of their own (storeOf); nil when every base is the home's.
	baseStores *baseStores
	// journal is the journal — journal.go: a call's row and a token's last use; *Service keeps the journal's six
	// names as one-statement forwarders.
	journal *journal
	// queryLog is the query log — querylog.go: folded, pruned and read by page; *Service keeps the query log's six
	// names as one-statement forwarders.
	queryLog *queryLog
	// lints are the bundles' lints between two of their writes (lintcache.go).
	lints lintCache
	// pluginSet is the plugins' state as it was last read (plugins.go); nil until the first ask.
	pluginSet atomic.Pointer[pluginSet]
	// files reads a stored file's text (PutFile); nil: one of the configuration's, made at the first read.
	files *filetext.Reader
	// fileDir is CAPSA_FILES_DIR as the configuration named it, and fileStore the store it opens — made at
	// the first upload of an asset (asset.go). Both empty: no store is set, and an upload is refused by name.
	fileDir   string
	fileStore filestore.Store
	// sources is the registry of the providers a connection's Source is built by (connections.go): nil, no
	// provider is known and no connection is made. sourceClient is the one they talk by — a test's own; nil, each
	// provider's default, to the provider's hosts alone.
	sources      *source.Registry
	sourceClient *http.Client
	// wake is the change feed's signal (SetWake): a write pings it through the store, and the Host's Wake
	// pings it for a plugin. Nil until the server sets it: a Service built by hand wakes nobody.
	wake *feedsignal.Signal
}

// New creates the service over a store. provider may be nil: the service then searches through the word index
// only.
func New(repo store.Store, provider embed.Provider, logger *slog.Logger, cfg Config) *Service { //nolint:gocritic // the shape every caller writes; a pointer here would change them all
	if cfg.MaxLimit <= 0 {
		cfg.MaxLimit = 50
	}
	if cfg.DefaultLimit <= 0 {
		cfg.DefaultLimit = 8
	}
	if cfg.MaxResultBytes <= 0 {
		cfg.MaxResultBytes = sdk.BudgetBytes
	}
	if cfg.RerankCandidates <= 0 {
		cfg.RerankCandidates = defaultRerankCandidates
	}
	if cfg.ConnectionPage <= 0 {
		cfg.ConnectionPage = defaultConnectionPage
	}
	// The protected login is compared as it is stored: in lowercase, without the space around it.
	if cfg.EnvAdmin != "" {
		cfg.EnvAdmin = normalizeLogin(cfg.EnvAdmin)
	}
	if logger == nil {
		logger = slog.Default()
	}
	svc := &Service{repo: repo, embed: provider, logger: logger, cfg: cfg, now: time.Now,
		webhookClient: newWebhookClient()}
	// A failover endpoint says as it is asked — the count the import's line stands by, naming the second address
	// once a text was handed to it — and when it answered: by host, an identifier, at debug.
	if fo := failoverOf(provider); fo != nil {
		fo.OnAsk = func(string) { svc.fallbackAsked.Add(1) }
		fo.OnFallback = func(host string) {
			svc.fallbackAnswered.Add(1)
			logger.Debug("capsa: embeddings answered by the fallback endpoint", "host", host)
		}
	}
	svc.journal = newJournal(repo, logger)
	svc.queryLog = newQueryLog(repo, logger, svc)
	svc.console = newConsole(repo, repo, logger, cfg.EnvAdmin, svc)
	svc.tokens = newTokens(repo, svc.console, svc, svc, cfg.Tools)
	// The one field set after a construction: the console reads the tokens for the groups, and the tokens
	// read the console for an account — a cycle, closed here. HoldsGroup runs at a request, never at a build.
	svc.console.groups = svc.tokens
	svc.search = newSearch(repo, logger, cfg.MaxLimit, cfg.DefaultLimit, cfg.RerankCandidates, cfg.RerankMinScore, cfg.RerankWords, cfg.RerankVector,
		cfg.Reranker, cfg.RerankCacheTTL, cfg.DatabasePerBase && cfg.OpenDatabase != nil, svc, svc, svc, svc, svc, svc, svc, svc)
	if cfg.DatabasePerBase && cfg.OpenDatabase != nil {
		svc.baseStores = newBaseStores()
		svc.baseStores.stands = repo.HasDatabase
	}
	return svc
}

// Console is the console's login as a door reaches it (users.go). A nil service answers nil: a door
// mounted for its table alone is given no service.
func (s *Service) Console() *console {
	if s == nil {
		return nil
	}
	return s.console
}

// Tokens is the agent tokens as a door reaches them (tokens.go). A nil service answers nil, as Console does.
func (s *Service) Tokens() *tokens {
	if s == nil {
		return nil
	}
	return s.tokens
}

// embedProvider is the embeddings provider as the search reads it at the call (providerSource, search_legs.go).
func (s *Service) embedProvider() embed.Provider { return s.embed }

// storeOf is the store a request about a base runs on: the home's when the setting is off or the base lives there — its
// row in the registry names no database — and else the store of the base's database. The row is the home's: the row of a
// base in its own database names no database. A base whose database cannot be opened answers ErrBaseDatabase.
func (s *Service) storeOf(ctx context.Context, b *store.Bundle) (store.Store, error) {
	if s.baseStores == nil || b.Database == "" {
		return s.repo, nil
	}
	return s.baseStores.get(ctx, b, s.cfg.OpenDatabase)
}

// storeOfView is the store a view's concept was read from: its own, or the home's for a view made without one.
func (s *Service) storeOfView(v *ConceptView) store.Store {
	if v.base != nil {
		return v.base
	}
	return s.repo
}

// storeOfSlug is the store of the base a slug names: the registry's row in the home, then storeOf.
func (s *Service) storeOfSlug(ctx context.Context, slug string) (store.Store, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	return s.storeOf(ctx, b)
}

// holdStore is storeOf for a request that runs long — an import, an export that streams its files: the store stays
// open until the function answered is called, whatever the idle pass and the seventeenth store would do. A base of
// the home answers its store and a release that does nothing.
func (s *Service) holdStore(ctx context.Context, b *store.Bundle) (store.Store, func(), error) {
	if s.baseStores == nil || b.Database == "" {
		return s.repo, func() {}, nil
	}
	return s.baseStores.hold(ctx, b, s.cfg.OpenDatabase)
}

// holdStoreOfSlug is holdStore for the base a slug names. A slug no base answers is the home's: its reads name
// nothing, as they do without the store of a base.
func (s *Service) holdStoreOfSlug(ctx context.Context, slug string) (store.Store, func(), error) {
	b, err := s.bundle(ctx, slug)
	if errors.Is(err, ErrNoBundle) {
		return s.repo, func() {}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return s.holdStore(ctx, b)
}

// CloseIdleBaseStores closes the stores of the bases not asked for in the last ten minutes: the worker's pass, so a
// database no request names holds no connection. It answers how many it closed.
func (s *Service) CloseIdleBaseStores() int { return s.CloseIdleBaseStoresAt(time.Now()) }

// CloseIdleBaseStoresAt is CloseIdleBaseStores at an instant given.
func (s *Service) CloseIdleBaseStoresAt(now time.Time) int {
	if s.baseStores == nil {
		return 0
	}
	return s.baseStores.closeIdle(now.Add(-baseStoreIdle))
}

// CloseBaseStores closes every store of a base: the server's end. The home is the caller's that opened it.
func (s *Service) CloseBaseStores() error {
	if s.baseStores == nil {
		return nil
	}
	return s.baseStores.closeAll()
}

// FallbackAsked says whether the fallback endpoint was asked since this process started: the texts of that call
// left for the second address — answered or refused — where the first one did not answer in a way that can
// change. False without a fallback, and until it is asked.
func (s *Service) FallbackAsked() bool { return s.fallbackAsked.Load() > 0 }

// FallbackAnswered says whether the fallback endpoint answered a call since this process started. False without
// a fallback, and until it answers: a call it refused is asked and not answered.
func (s *Service) FallbackAnswered() bool { return s.fallbackAnswered.Load() > 0 }

// failoverOf is the failover under a provider, if there is one: the provider itself, or the one its query cache wraps.
func failoverOf(p embed.Provider) *embed.Failover {
	switch v := p.(type) {
	case *embed.Failover:
		return v
	case *embed.Cached:
		fo, _ := v.Inner().(*embed.Failover)
		return fo
	}
	return nil
}

// Config is the service's configuration as it was built, the defaults applied. A copy.
func (s *Service) Config() Config { return s.cfg }

// RerankerName is the reranker's name, "" when none is configured.
func (s *Service) RerankerName() string { return s.cfg.RerankerName() }

// RerankSwitches is whether a configured reranker orders the answer of the word search and of the
// vector search when a request leaves the choice to the server.
func (s *Service) RerankSwitches() (words, vector bool) { return s.cfg.RerankWords, s.cfg.RerankVector }

// HasEmbeddings reports whether vector search is available.
func (s *Service) HasEmbeddings() bool { return s.embed != nil }

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

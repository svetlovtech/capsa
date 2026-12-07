// Package service is capsa's domain logic: OKF bundles in and out, concepts
// with their chunks and edges, tasks with their lease, search with its
// full-text fallback, agent tokens, and the audit trail behind every write.
package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
)

// Errors the API and MCP layers map to responses.
var (
	ErrNoBundle  = errors.New("capsa: bundle not found")
	ErrForbidden = errors.New("capsa: token may not access this bundle")
	// ErrInvalidConcept marks a file that is not an OKF concept (no `type`).
	ErrInvalidConcept = errors.New("capsa: not a concept")
	ErrInvalidScope   = errors.New("capsa: unknown scope")
	ErrInvalidPath    = errors.New("capsa: invalid concept path")
	// ErrExists marks a thing another already holds — a bundle's slug, a concept
	// at a task's path, or a token's name. errors.Is is what the admin API and
	// the tools match on; the maker's tail says which of the three it was.
	ErrExists = errors.New("capsa: already exists")
	// ErrNoEmbeddings is returned by IndexPending when no provider is configured.
	ErrNoEmbeddings = errors.New("capsa: no embedding provider configured")
)

// Config tunes a Service.
type Config struct {
	// MaxLimit caps how many results one search may return (0 = 50).
	MaxLimit int
	// DefaultLimit is what a search without a limit returns (0 = 8).
	DefaultLimit int
	// Reranker scores the best vector hits with a cross-encoder before the
	// answer is cut to the limit (nil: the vector order stands).
	Reranker rerank.Provider
	// RerankCandidates is how many concepts the reranker sees — the best
	// chunk of each (0 = 20).
	RerankCandidates int
	// RerankMinScore drops reranked hits below this relevance (0: keep all).
	RerankMinScore float32
	// TaskLease is how long a claim holds a task (0: DefaultTaskLease).
	TaskLease time.Duration
	// InboxPageBytes is the byte budget of one page of the consolidation
	// queue, in its JSON form (0: DefaultInboxPageBytes). A page is cut to
	// it — a prefix of its episodes in id order — before a transport's own
	// budget sees it.
	InboxPageBytes int
	// EmbeddingsTitleFirst is the embedding recipe v2 — the concept's title
	// before the chunk's text — and false is recipe v1, the breadcrumb and the
	// text (CAPSA_EMBEDDINGS_RECIPE names it in the configuration). It is part of a vector's identity (Service.chunkIdentity): a
	// recipe switch makes every chunk again.
	EmbeddingsTitleFirst bool
	// NormalisedWords is the word search's opt-in normalisation
	// (CAPSA_FTS_NORM=1): `capsa index` makes the `text_norm` of the chunks
	// a write left without it (NormalisedWordsPass). Off, nothing of the
	// normalisation is on any path.
	NormalisedWords bool
}

// The embedding recipes — what text a chunk is embedded as. RecipeV1 is the
// input as it always was, the chunk's breadcrumb and its text
// (okf.Chunk.Input); RecipeV2 puts the concept's title before the chunk's
// text, in EmbeddingGemma's titled form (`title: … | text: …`). A query has
// no title: its text is the same under both. RecipeV2 is the shipped one
// since 2026-12-05: on the graph 88.6 % R@5 against 80.0 % for RecipeV1, MRR
// 0.749 against 0.641, one question lost of 70 (docs/eval/presets.md).
const (
	RecipeV1 = "v1"
	RecipeV2 = "v2"
)

// defaultRerankCandidates is what the benchmark settled on: the reranker
// sees the best chunk of each of the first 20 concepts, fewer cost several
// points of recall.
const defaultRerankCandidates = 20

// RerankerName is the reranker's name for the answer, "" when there is none.
func (c Config) RerankerName() string {
	if c.Reranker == nil {
		return ""
	}
	return c.Reranker.Name()
}

// Service wires the repository, the embedding provider and the audit log.
type Service struct {
	repo   *store.Repo
	embed  embed.Provider // nil: full-text search only
	logger *slog.Logger
	cfg    Config
	// throttle counts the failed logins (users.go).
	throttle *loginThrottle
	// providerFailure is the class of the last indexing pass's first
	// failure, an embed.FailureClass ("" when the pass refused nothing):
	// read by the status from under any request, written by the worker.
	providerFailure atomic.Value
}

// New creates the service. provider may be nil: the service then searches
// through the full-text index only.
func New(repo *store.Repo, provider embed.Provider, logger *slog.Logger, cfg Config) *Service {
	if cfg.MaxLimit <= 0 {
		cfg.MaxLimit = 50
	}
	if cfg.DefaultLimit <= 0 {
		cfg.DefaultLimit = 8
	}
	if cfg.RerankCandidates <= 0 {
		cfg.RerankCandidates = defaultRerankCandidates
	}
	if cfg.InboxPageBytes <= 0 {
		cfg.InboxPageBytes = DefaultInboxPageBytes
	}
	if logger == nil {
		logger = slog.Default()
	}
	// A failover endpoint says when it answered: by host, an identifier, at
	// debug — never a text, never a vector.
	if fo := failoverOf(provider); fo != nil {
		fo.OnFallback = func(host string) {
			logger.Debug("capsa: embeddings answered by the fallback endpoint", "host", host)
		}
	}
	return &Service{repo: repo, embed: provider, logger: logger, cfg: cfg, throttle: newLoginThrottle()}
}

// failoverOf is the failover under a provider, if there is one: the
// provider itself, or the one its query cache wraps.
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

// Config is the service's configuration as it was built, the defaults
// applied: the reranker's candidates and floor, the search's limits and the
// task lease. A copy.
func (s *Service) Config() Config { return s.cfg }

// RerankerName is the reranker's name, "" when none is configured.
func (s *Service) RerankerName() string { return s.cfg.RerankerName() }

// HasEmbeddings reports whether vector search is available.
func (s *Service) HasEmbeddings() bool { return s.embed != nil }

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

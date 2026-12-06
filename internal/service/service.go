// Package service is capsa's domain logic: OKF bundles in and out, concepts
// with their chunks and edges, tasks with their lease, skills, search with
// its full-text fallback, agent tokens, and the audit trail behind every
// write.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Errors the API and MCP layers map to responses.
var (
	ErrNoBundle  = errors.New("capsa: bundle not found")
	ErrForbidden = errors.New("capsa: token may not access this bundle")
	// ErrInvalidConcept marks a file that is not an OKF concept (no `type`).
	ErrInvalidConcept = errors.New("capsa: not a concept")
	ErrInvalidScope   = errors.New("capsa: unknown scope")
	ErrInvalidPath    = errors.New("capsa: invalid concept path")
	// ErrExists marks a bundle slug that is taken.
	ErrExists = errors.New("capsa: bundle already exists")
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

// ---------------------------------------------------------------------------
// Bundles
// ---------------------------------------------------------------------------

// BundleInfo is a bundle with its counts and when it was made.
type BundleInfo struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	OKFVersion  string `json:"okf_version"`
	Concepts    int64  `json:"concepts"`
	// Pending counts the chunks waiting for the configured model: no vector
	// yet, or one another model made, or one of no recorded model (they are
	// made again, and count as pending until then — what a model switch or
	// an upgrade looks like before `capsa index` has run;
	// Stats.StaleEmbeddings says how many of them carry a stale vector).
	Pending int `json:"pending_chunks"`
	// Chunks is every chunk of the bundle; Indexed those with a vector of the
	// configured identity — «chunks indexed of all» is the pair.
	Chunks  int64 `json:"chunks"`
	Indexed int64 `json:"indexed"`
	// EpisodesWaiting is the bundle's queue: notes memory_remember wrote
	// that no agent consolidated yet.
	EpisodesWaiting int64           `json:"episodes_waiting"`
	Settings        json.RawMessage `json:"settings"`
	// CreatedAt is the server's time of bundle.create (or of the import
	// that made it).
	CreatedAt time.Time `json:"created_at"`
}

// ListBundles returns every bundle with its counts. One request: the store's
// listing answers the concepts, the pending and the indexed chunks and the
// waiting episodes of every bundle together — never a count a bundle, which
// was 1 + 2N requests for N bundles.
func (s *Service) ListBundles(ctx context.Context) ([]BundleInfo, error) {
	rows, err := s.repo.ListBundles(ctx, s.chunkIdentity())
	if err != nil {
		return nil, fmt.Errorf("list bundles: %w", err)
	}
	out := make([]BundleInfo, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		out = append(out, BundleInfo{ID: r.ID, Slug: r.Slug, Title: r.Title, Description: r.Description, OKFVersion: r.OKFVersion,
			Concepts: r.Concepts, Pending: int(r.Pending), Chunks: r.Chunks, Indexed: r.Indexed, EpisodesWaiting: r.Waiting,
			Settings: r.Settings, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// embedName is the configured embedding model's name — the identity every
// vector is recorded with and ranked by — or "" when there is no provider.
func (s *Service) embedName() string {
	if s.embed == nil {
		return ""
	}
	return s.embed.Name()
}

// chunkIdentity is what a chunk's vector is recorded with and ranked by:
// VectorIdentity of the configured model — its name, the recipe under v2
// (`<model>@v2`) and the width at any other width than 1024 and the
// shipped one (`<model>@768`). The identity of a stored vector is the model
// AND the recipe AND the width — a vector is ranked only when the configured
// identity made it, and is made again while another did — so a recipe or a
// width switch is like a model switch: every vector is made again at the
// next index pass; at 1024 (store.FirstVectorDim) and at the shipped width
// the identity carries no width, so every graph already stored stays valid.
// "" without a provider.
func (s *Service) chunkIdentity() string {
	return VectorIdentity(s.embedName(), s.cfg.EmbeddingsTitleFirst, s.embedDim())
}

// chunkInput is the text a chunk is embedded as — the one function both
// indexers, a write's and the pass's, take it from. v1: the breadcrumb and
// the text, as before. v2: the concept's title before the chunk's text, in
// EmbeddingGemma's titled form.
func (s *Service) chunkInput(p *store.PendingChunk) string {
	if s.cfg.EmbeddingsTitleFirst {
		return "title: " + p.Title + " | text: " + p.Text
	}
	return okf.Chunk{Heading: p.Heading, Text: p.Text}.Input()
}

// StaleEmbeddings is how many chunks of the whole installation carry a
// vector the configured model did not make — another model's (not ranked),
// or of no recorded model (ranked as if the configured model made it) —
// waiting to be made again by the worker or `capsa index`. Zero without a
// provider.
func (s *Service) StaleEmbeddings(ctx context.Context) (int, error) {
	n, err := s.repo.CountStaleEmbeddings(ctx, "", s.chunkIdentity())
	if err != nil {
		return 0, fmt.Errorf("stale embeddings: %w", err)
	}
	return n, nil
}

// IndexingRow is one bundle's row of the indexing: its concepts, its
// chunks, and among them the ones with a vector of the configured identity
// and the ones pending for it.
type IndexingRow struct {
	Slug     string `json:"slug"`
	Concepts int64  `json:"concepts"`
	Chunks   int64  `json:"chunks"`
	Indexed  int64  `json:"indexed"`
	Pending  int64  `json:"pending"`
}

// IndexingRows is the indexing of each bundle, a row a bundle, by slug: the
// listing's one request. Its groupCounts walk every chunk of the graph —
// 75 ms at 1,003 chunks (the report of step U1g) — so a screen asks it on a
// refresh, never on a poll.
func (s *Service) IndexingRows(ctx context.Context) ([]IndexingRow, error) {
	bundles, err := s.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]IndexingRow, 0, len(bundles))
	for i := range bundles {
		b := &bundles[i]
		rows = append(rows, IndexingRow{Slug: b.Slug, Concepts: b.Concepts, Chunks: b.Chunks, Indexed: b.Indexed, Pending: int64(b.Pending)})
	}
	return rows, nil
}

// IndexingTotals is the strip's «chunks indexed of all» without the rows:
// every chunk, and those with a vector of the configured identity among
// them — the total less the ones pending for it, the rule of the listing's
// rows. Two counts over the label, a request each, for the poll: never a
// count of the whole label beside a filtered one (two in one request once
// came back under each other's names — not understood, so not asked; the
// report of step U1g has the numbers), and never a counter a write keeps.
func (s *Service) IndexingTotals(ctx context.Context) (indexed, total int64, err error) {
	total, err = s.repo.CountChunks(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("indexing totals: %w", err)
	}
	pending, err := s.repo.CountPendingChunks(ctx, "", s.chunkIdentity())
	if err != nil {
		return 0, 0, fmt.Errorf("indexing totals: %w", err)
	}
	return total - int64(pending), total, nil
}

// Indexing is the rows with the totals added up off them.
func (s *Service) Indexing(ctx context.Context) (rows []IndexingRow, indexed, total int64, err error) {
	if rows, err = s.IndexingRows(ctx); err != nil {
		return nil, 0, 0, err
	}
	for i := range rows {
		total += rows[i].Chunks
		indexed += rows[i].Indexed
	}
	return rows, indexed, total, nil
}

// bundleSettings records how a bundle is indexed; the experiment checks it
// to tell a re-index from a model switch.
func (s *Service) bundleSettings() json.RawMessage {
	provider, model, dim := "none", "", 0
	if s.embed != nil {
		provider, model, dim = "openai-compatible", s.embed.Name(), s.embed.Dim()
	}
	raw, _ := json.Marshal(map[string]any{
		"embedding": map[string]any{"provider": provider, "model": model, "dim": dim},
		"chunk":     map[string]any{"min": okf.DefaultChunkOptions().Min, "max": okf.DefaultChunkOptions().Max},
	})
	return raw
}

// bundle resolves a slug; an unknown slug is ErrNoBundle.
func (s *Service) bundle(ctx context.Context, slug string) (*store.Bundle, error) {
	if slug == "" {
		return nil, ErrNoBundle
	}
	b, err := s.repo.GetBundle(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrNoBundle, slug)
	}
	if err != nil {
		return nil, fmt.Errorf("get bundle %s: %w", slug, err)
	}
	return b, nil
}

// bundleForWrite resolves the bundle of a write and checks the token against
// it. A bundle that does not exist yet is a draft — nothing is stored, and
// its id is a fresh one no read can find: the write creates the bundle in its
// own request (store.UpsertConceptIn), so a refused write leaves no empty
// bundle behind. A token restricted to a list of bundles holds existing ones
// by definition, so it may not write into a bundle that is not there.
func (s *Service) bundleForWrite(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	b, err := s.bundle(ctx, slug)
	switch {
	case err == nil:
		return b, allowed(tok, b)
	case !errors.Is(err, ErrNoBundle):
		return nil, err
	case len(tok.BundleIDs) > 0:
		return nil, fmt.Errorf("%w: %s is not one of the token's bundles", ErrForbidden, slug)
	}
	if !validSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	return store.DraftBundle(slug, "", "", "0.3", s.bundleSettings()), nil
}

// fresh reports whether b is a draft: a bundle no request has stored yet. A
// stored one carries the instant the server made it.
func fresh(b *store.Bundle) bool { return b.CreatedAt.IsZero() }

// importTarget is the bundle an import writes into: a stored one — whose
// metadata the import refreshes, one request of its own, as it always did —
// or a draft that the first concept it stores creates. An import that stores
// nothing creates nothing. The answer carries the stored id, never the one
// of a refresh: the request of a refresh keeps the node it found.
//
// The refresh goes Unawaited: it is one of the import's own requests, and
// the sequence's one awaited write is the audit row that ends it (ANSWERS.md,
// "Bulk sequences"). A run that writes no row leaves the refresh to the
// log's next flush, and nothing is lost that the next import does not write
// again: the metadata as the directory has it.
func (s *Service) importTarget(ctx context.Context, slug, title, description, version string) (*store.Bundle, error) {
	if version == "" {
		version = "0.3"
	}
	b, err := s.bundle(ctx, slug)
	switch {
	case err == nil:
		if _, err := s.repo.UpsertBundle(ctx, slug, title, description, version, s.bundleSettings(), store.Unawaited()); err != nil {
			return nil, fmt.Errorf("ensure bundle %s: %w", slug, err)
		}
		return b, nil
	case !errors.Is(err, ErrNoBundle):
		return nil, err
	}
	return store.DraftBundle(slug, title, description, version, s.bundleSettings()), nil
}

// allowed checks a token's bundle restriction against a bundle for a write.
func allowed(tok *store.Token, b *store.Bundle) error {
	if !tok.AllowsBundle(b.ID) {
		return fmt.Errorf("%w: %s", ErrForbidden, b.Slug)
	}
	return nil
}

// visible is allowed for a read: a bundle the token may not read answers
// "not found", exactly like an unknown one — the difference between the two
// would tell that it exists.
func visible(tok *store.Token, b *store.Bundle) error {
	if !tok.AllowsBundle(b.ID) {
		return fmt.Errorf("%w: %s", ErrNoBundle, b.Slug)
	}
	return nil
}

// mayWrite is the service's own check of the write scope, so that no
// transport can bypass it. The bearer layer and the tool handlers check what
// a route needs; a write through any other door — a new admin route, the
// stdio server — is refused here as well, and refused before anything is
// created. `admin` may write: the admin API stores concepts and moves tasks
// through the service with its token. What `admin` does not imply is the
// right to write a Skill — the type rule of mayPutType, which applies to
// everyone. And `skills` alone grants nothing but Skills.
func mayWrite(tok *store.Token) error {
	switch {
	case tok.HasScope(store.ScopeWrite), tok.HasScope(store.ScopeAdmin):
		return nil
	case tok.HasScope(store.ScopeSkills):
		return forbiddenByScope("the %q scope alone writes Skills only", store.ScopeSkills)
	}
	return forbiddenByScope("this token (%s) has no %q scope", tok.Name, store.ScopeWrite)
}

// forbiddenByScope is a refusal by scope: ErrForbidden to the layers that map
// an error to a response — 403 on the admin API, the bearer gate — and its own
// words to the caller. ErrForbidden's text names the bundle, which is one
// refusal among several: wrapped with it, a token without a scope was
// answered "token may not access this bundle: this token (x) has no "write"
// scope", and a write token that added a `verified` event likewise
// (2026-12-03). The scope refusals say the scope and nothing else.
func forbiddenByScope(format string, args ...any) error {
	return &scopeError{reason: fmt.Sprintf(format, args...)}
}

// scopeError is what forbiddenByScope returns.
type scopeError struct{ reason string }

func (e *scopeError) Error() string { return "capsa: " + e.reason }

// Unwrap makes the refusal ErrForbidden to errors.Is.
func (e *scopeError) Unwrap() error { return ErrForbidden }

// mayPutType applies the scope rule of a concept type to a write. A Skill is
// the text an agent runs under, so an agent must not be able to rewrite the
// skills it runs under: writing one takes the `skills` scope, which `write`
// does not imply and `admin` does not either. Every other type takes the
// write scope (mayWrite).
func mayPutType(tok *store.Token, typ string) error {
	if typ == okf.SkillType {
		if !tok.HasScope(store.ScopeSkills) {
			return forbiddenByScope("writing a Skill needs the %q scope", store.ScopeSkills)
		}
		return nil
	}
	return mayWrite(tok)
}

// mayOverwriteType applies the scope rule of a concept type to the concept
// a write replaces. mayPutType has judged the new file; a Skill is not
// replaced by another type under `write` alone — that would be the scope
// rule ("an agent must not be able to rewrite the skills it runs under")
// defeated by deletion: the skill would be gone from skill_list while its
// path served the Document to every search. stored is nil for a new concept.
func mayOverwriteType(tok *store.Token, stored *store.Concept, newType string) error {
	if stored == nil || stored.Type != okf.SkillType || newType == okf.SkillType {
		return nil
	}
	if !tok.HasScope(store.ScopeSkills) {
		return forbiddenByScope("%s is a Skill; replacing it with a %s needs the %q scope too", stored.Path, newType, store.ScopeSkills)
	}
	return nil
}

// systemToken stands in for a caller that is the process itself: the CLI,
// which holds the database and may write anything, Skills included.
func systemToken(name string) *store.Token {
	return &store.Token{Name: name, Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin, store.ScopeSkills}}
}

// CreateBundle makes an empty bundle.
func (s *Service) CreateBundle(ctx context.Context, actor, slug, title, description string) (*store.Bundle, error) {
	if !validSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	if title == "" {
		title = slug
	}
	if _, err := s.bundle(ctx, slug); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrExists, slug)
	} else if !errors.Is(err, ErrNoBundle) {
		return nil, err
	}
	if _, err := s.bundle(ctx, slug); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrExists, slug)
	} else if !errors.Is(err, ErrNoBundle) {
		return nil, err
	}
	b, err := s.repo.CreateBundle(ctx, slug, title, description, "0.3", s.bundleSettings(),
		&store.AuditRow{Actor: actor, Action: "bundle.create", Extra: map[string]any{"slug": slug}})
	if err != nil {
		return nil, fmt.Errorf("create bundle %s: %w", slug, err)
	}
	return b, nil
}

// DeleteBundle removes a bundle with everything in it.
func (s *Service) DeleteBundle(ctx context.Context, actor, slug string) error {
	if _, err := s.bundle(ctx, slug); err != nil {
		return err
	}
	err := s.repo.DeleteBundle(ctx, slug, &store.AuditRow{Actor: actor, Action: "bundle.delete", Extra: map[string]any{"slug": slug}})
	if err != nil {
		return fmt.Errorf("delete bundle: %w", err)
	}
	return nil
}

// The audit policy of the service, decided with the change feed in mind (the
// feed reads the audit log): a write commits with its audit row or not at
// all. Every write that changes knowledge records its row in its own
// request — a concept write (store.WriteOptions.Audit), an episode, a
// token, a bundle, a task transition (the status write's row is the
// transition's); an import is a sequence of such requests, and its row says
// whether it completed — so the row is there whenever the write is, and a
// row that cannot be written takes the write back: the caller is told, and
// nothing half-landed.
//
// audit is for the one row that is not the record of a change but a note
// about a run whose every change already has its own row: the summary of a
// lint fix (bundle.lint_fix; each fixed concept is a concept.put in its own
// write). Such a row is best-effort: the run stands, and a failed row is
// logged — a warning with the identifiers of the write (action, bundle,
// path) and the database's error code, which is what tells an operator what
// the log is missing. The row holds identifiers only, and so does the log
// line. It runs without the caller's cancellation.
func (s *Service) audit(ctx context.Context, tokenID, actor, action, bundleID, conceptPath string, detail any) {
	var raw json.RawMessage
	if detail != nil {
		raw, _ = json.Marshal(detail) //nolint:errchkjson // identifiers, counts and time values
	}
	err := s.repo.Audit(context.WithoutCancel(ctx), tokenID, actor, action, bundleID, conceptPath, raw)
	if err != nil {
		s.logger.Warn("capsa: audit row not written; the write stands", "action", action, "bundle", bundleID,
			"path", conceptPath, "error", auditFailure(err))
	}
}

// auditFailure says why an audit row failed without the row in it: the
// server's error is named by its code, because its message may quote what it
// refused.
func auditFailure(err error) string {
	if code := helixdb.CodeOf(err); code != "" {
		return "code=" + code
	}
	return shortErr(err)
}

func validSlug(s string) bool {
	if s == "" || len(s) > 100 {
		return false
	}
	for _, r := range s {
		if !slugRune(r) {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Import and export
// ---------------------------------------------------------------------------

// ImportStats is what an import did.
type ImportStats struct {
	Concepts  int `json:"concepts"`
	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	Removed   int `json:"removed"`
	// ClaimedLeft counts the tasks the import left alone because a live
	// lease sat on them: files that differ from what is stored and were not
	// written, and — under prune — tasks the directory no longer holds and
	// were not deleted. Their paths are named on stderr. A file that does
	// not change a claimed task is unchanged, not left.
	ClaimedLeft int `json:"claimed_left"`
	Edges       int `json:"edges"`
	Pending     int `json:"pending_chunks"`
	// Complete is false on a run that failed after it changed something:
	// what it stored stands, the import's audit row says so, and the same
	// command finishes the work. The stats come back with the error too.
	Complete bool `json:"complete"`
	// Lint counts what the linter found in the directory. It never blocks
	// the import: the spec is permissive, and the concepts are stored.
	Lint LintCounts `json:"lint"`
}

// changed is how many concepts a run created, updated or removed: whether a
// failed run left anything behind that its row must speak for.
func (st *ImportStats) changed() int { return st.Created + st.Updated + st.Removed }

// row is the import's audit document: the counts, saying whether the run is
// complete.
func (st *ImportStats) row(complete bool) (json.RawMessage, error) {
	st.Complete = complete
	raw, err := json.Marshal(st) //nolint:errchkjson // the error is checked below; counts and a bool
	return raw, err              //nolint:wrapcheck // worded by every caller with its action
}

// LintCounts is the errors and warnings of a lint run.
type LintCounts struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
}

// ImportBundle stores the OKF bundle under dir as slug. Unchanged concepts
// (same content hash) are left alone, so a re-import is cheap. prune removes
// the concepts of the bundle that the directory no longer holds; wrap turns
// the directory's plain markdown files (no `type`) into concepts. Chunks are
// stored without embeddings; IndexPending (the worker, or the CLI's import)
// embeds them.
//
// A claimed task is left alone (docs/tasks-skills.md §3): the import writes
// with no token, so it holds no lease. A file that differs from a task a
// live lease sits on is not written, prune does not delete such a task, and
// the graph takes the stored file for it. The import counts what it left
// (ClaimedLeft) and names the paths in a warning; the rest of the directory
// is imported, and the import succeeds.
//
// Not atomic (journal 028): a sequence of requests, each its own commit — a
// concept a request, unawaited, its chunks, links and cited episodes inside
// it; the relink pass's requests unawaited too — ended by one awaited write,
// the import's row. A run that fails leaves what it
// wrote: the concepts before the failure stand, and when it changed anything
// the row carries complete:false with the counts; the error names the path
// and says how many of the directory are stored, and the same command
// finishes the work. The prune runs only after every write succeeded, so a
// failed run never prunes. A crash leaves what was written and no row: until
// the next import the bundle is a prefix of the directory. The stats come
// back with a failure's error too — what was stored, for the command to say.
func (s *Service) ImportBundle(ctx context.Context, actor, dir, slug string, prune, wrap bool) (*ImportStats, error) {
	if !validSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	b, err := okf.ScanBundle(dir)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	src, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	defer func() { _ = src.Close() }()
	title := b.Title
	if title == "" {
		title = slug
	}
	return s.runImport(ctx, actor, src, b, slug, title, prune, wrap)
}

// runImport is the body of an import: the sequence of its requests.
func (s *Service) runImport(ctx context.Context, actor string, src *os.Root, b *okf.Bundle, slug, title string, prune, wrap bool) (*ImportStats, error) {
	bundle, err := s.importTarget(ctx, slug, title, b.Description, b.Version)
	if err != nil {
		return nil, err
	}
	// wrap turns the plain markdown files of the directory (no `type`) into
	// concepts with synthesized frontmatter; their change detection is by
	// the original file, so the timestamp in the frontmatter does not make
	// every re-import a new version.
	concepts := b.Concepts
	sourceHashes := map[string]string{}
	if wrap {
		for _, rel := range b.NonConcepts {
			raw, err := src.ReadFile(rel) // confined to the bundle root, like the scan
			if err != nil {
				return nil, fmt.Errorf("import bundle: %w", err)
			}
			c := okf.WrapDocument(okf.ConceptID(rel), path.Dir(rel), raw, time.Now())
			sourceHashes[c.ID] = hash(string(raw))
			concepts = append(concepts, c)
		}
	}
	st := &ImportStats{Concepts: len(concepts), Complete: true}
	// What the linter found in the directory; it never blocks the import
	// (LintBundle fails only on a nil bundle).
	if rep, lerr := okf.LintBundle(b, okf.LintOptions{}); lerr == nil {
		st.Lint = LintCounts{Errors: rep.Errors, Warnings: rep.Warnings}
	}
	// A run that fails after it changed something ends here: what it wrote
	// stands, and its row — the awaited write of the sequence — says so.
	fail := func(err error) (*ImportStats, error) {
		return importFailed(ctx, s, actor, "bundle.import", slug, bundle, b.Root, st, err)
	}
	// The lease invariant: the import writes with no token, so it holds no
	// lease, and a task a live lease sits on is not its file to change. The
	// decision is the write's own (store.WriteOptions.AnyLeaseRefuses, in
	// the request, on the server's clock), so a claim the import could not
	// have read is met. A file that does not change the claimed task is the
	// no-op it always was: nothing to write is never refused.
	var left []string
	paths := make([]string, 0, len(concepts))
	for _, c := range concepts {
		paths = append(paths, c.ID)
		row := s.conceptRow(bundle.ID, c)
		if h, ok := sourceHashes[c.ID]; ok {
			row.ContentHash = h
		}
		// One request a concept: the row, its chunks, its links, the
		// episodes its x-capsa-derived-from cites (for ids that are episodes
		// of this bundle — a directory exported from another installation
		// carries none that are) and no row of its own, as ever. Unawaited:
		// the sequence's last request, the import's row, makes them durable.
		res, err := s.repo.UpsertConceptInSeq(ctx, row, bundle, actor, store.WriteOptions{
			AnyLeaseRefuses: true, Chunks: chunkInputs(c.Body), Links: linkInputs(c), DerivedFrom: citedEpisodes(c),
		}, store.Unawaited())
		switch {
		case errors.Is(err, store.ErrLeaseHeld):
			left = append(left, c.ID) // its holder's: no version, no chunks, no row
			continue
		case err != nil:
			return fail(fmt.Errorf("import bundle: %s: %w; %d of %d concepts are stored — import again to finish",
				c.ID, err, st.Created+st.Updated, len(concepts)))
		}
		if !res.Changed {
			st.Unchanged++
			continue
		}
		if res.Version == 1 {
			st.Created++
		} else {
			st.Updated++
		}
	}
	if fresh(bundle) {
		// A bundle this run's first stored concept created — or nobody: an
		// import that stores nothing creates nothing, and writes no row.
		if bundle, err = s.storedDraft(ctx, slug, bundle); errors.Is(err, ErrNoBundle) {
			return st, nil
		} else if err != nil {
			return nil, err
		}
	}
	st.ClaimedLeft = len(left)
	if prune {
		// Only after every write succeeded. Each pruned concept gets its
		// concept.delete row in the delete's own request: a client of the
		// change feed drops what it cached. A task a live lease sits on is
		// kept by the delete itself — the same request decides, so a claim
		// that landed meanwhile is seen — and is counted with the files left
		// alone.
		gone, kept, err := s.repo.DeleteConceptsNotIn(ctx, bundle.ID, paths, &store.AuditRow{Actor: actor, Action: "concept.delete"})
		// gone comes with an error midway: what it deleted stands, and the
		// failed run's row must speak for it.
		st.Removed, st.ClaimedLeft = int(gone), len(left)+int(kept)
		if err != nil {
			return fail(fmt.Errorf("import bundle: %w", err))
		}
	}
	// The graph follows the stored files: a task a live lease sits on keeps
	// the file that is stored, so its links are that file's and not the
	// directory's, which was refused; a held task the directory lost keeps
	// its edges, as prune keeps its row. lost names those.
	held, err := s.repo.ListHeldTasks(ctx, bundle.ID)
	if err != nil {
		return fail(fmt.Errorf("import bundle: %w", err))
	}
	lost := lostPaths(held, paths)
	// The pass is the import's own sequence of requests: every one
	// unawaited, under the row that ends the run. Awaited-last, as a pass
	// of its own is, it was a second flush of the write-ahead log before
	// the row (measured 2026-12-05, step H1c). A run that fails after the
	// pass and changed nothing writes no row: what the pass wrote — the
	// same edges again — waits for the log's next flush, and the pass at
	// the server's start makes it again if a crash takes it.
	edges, err := s.relinkBundle(ctx, slug, store.Unawaited())
	if err != nil {
		return fail(err)
	}
	st.Edges = edges
	pending, err := s.repo.CountPendingChunks(ctx, bundle.ID, s.chunkIdentity())
	if err != nil {
		return fail(fmt.Errorf("import bundle: %w", err))
	}
	st.Pending = pending
	detail, err := st.row(true)
	if err != nil {
		return nil, err
	}
	// The row of the import is the sequence's one awaited write: what the
	// run wrote unawaited is durable with it.
	if err := s.repo.Audit(ctx, "", actor, "bundle.import", bundle.ID, b.Root, detail); err != nil {
		return st, fmt.Errorf("import bundle: %w", err)
	}
	s.logger.Info("capsa: bundle imported", "bundle", slug, "concepts", st.Concepts, "created", st.Created,
		"updated", st.Updated, "pending", st.Pending, "claimed_left", st.ClaimedLeft, "lint_errors", st.Lint.Errors, "lint_warnings", st.Lint.Warnings)
	s.importLeftAlone(slug, st, left, lost)
	return st, nil
}

// storedDraft answers the bundle a draft stood for, once a write of this run
// created it; ErrNoBundle when nobody did.
func (s *Service) storedDraft(ctx context.Context, slug string, draft *store.Bundle) (*store.Bundle, error) {
	stored, err := s.bundle(ctx, slug)
	if errors.Is(err, ErrNoBundle) {
		return draft, fmt.Errorf("%w: nothing was stored into %s", ErrNoBundle, slug)
	}
	if err != nil {
		return draft, err
	}
	return stored, nil
}

// importProgress is what a failed import says of itself: whether the run
// changed anything, and its row's document, the run complete or not.
type importProgress interface {
	changed() int
	row(complete bool) (json.RawMessage, error)
}

// importFailed ends an import that failed after it began to write: what was
// stored stands. When the run changed something, its row is written with the
// counts and complete:false — the awaited write that makes the run's
// unawaited ones durable; a run that changed nothing writes none. A bundle
// the run was to create and did not is left uncreated. The stats come back
// with the error, for the command to say what was stored.
func importFailed[P importProgress](ctx context.Context, s *Service, actor, action, slug string, bundle *store.Bundle, root string, st P, err error) (P, error) {
	if fresh(bundle) {
		stored, derr := s.storedDraft(ctx, slug, bundle)
		if errors.Is(derr, ErrNoBundle) {
			return st, err // nothing was stored, and nothing is to record
		}
		if derr != nil {
			return st, errors.Join(err, derr)
		}
		bundle = stored
	}
	if st.changed() == 0 {
		return st, err
	}
	detail, derr := st.row(false)
	if derr != nil {
		return st, errors.Join(err, fmt.Errorf("%s: %w", action, derr))
	}
	if aerr := s.repo.Audit(ctx, "", actor, action, bundle.ID, root, detail); aerr != nil {
		return st, errors.Join(err, fmt.Errorf("%s: the row of the failed run was not written: %w", action, aerr))
	}
	s.logger.Warn("capsa: import failed; what it stored stands — import again to finish", "action", action, "bundle", slug,
		"changed", st.changed(), "error", shortErr(err))
	return st, err
}

// importLeftAlone names, in a warning, the tasks the import did not touch:
// those a live lease kept it from writing, and those prune kept. Identifiers
// only (rule 1), so an operator knows where the directory and the bundle
// disagree. The names come from reads beside the writes; a lease that ran
// out in the instant between is counted and not named.
func (s *Service) importLeftAlone(slug string, st *ImportStats, left, lost []string) {
	if st.ClaimedLeft == 0 && len(lost) == 0 {
		return
	}
	named := append(slices.Clone(left), lost...)
	s.logger.Warn("capsa: import left claimed tasks alone; import again once they are free",
		"bundle", slug, "count", st.ClaimedLeft, "paths", slices.Sorted(slices.Values(named)))
}

// lostPaths names the held tasks the directory no longer holds: a live lease
// sits on them, the prune kept them, and the graph keeps their stored file.
func lostPaths(held []store.HeldTask, paths []string) []string {
	inDirectory := make(map[string]bool, len(paths))
	for _, p := range paths {
		inDirectory[p] = true
	}
	var lost []string
	for _, h := range held {
		if !inDirectory[h.Path] {
			lost = append(lost, h.Path)
		}
	}
	return lost
}

// ExportBundle writes the concepts of the bundle as OKF files under dir,
// each exactly as stored, plus a generated root index.md. Reserved files
// (index.md, log.md) are not stored, so the export regenerates index.md and
// writes no log.md. Returns the number of concepts written.
//
// dir is written only when it does not exist yet or is empty — a mass
// write into a directory that holds something else is not capsa's to make
// (rule 4) — unless overwrite is set, and then the files written replace
// those of the same name and nothing else in dir is touched. The files are
// plaintext: treat the directory like the key.
func (s *Service) ExportBundle(ctx context.Context, slug, dir string, overwrite bool) (int, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return 0, err
	}
	if err := exportDirState(dir, overwrite); err != nil {
		return 0, err // worded for the caller, who names the command
	}
	rows, err := s.repo.ListConceptContents(ctx, b.Slug)
	if err != nil {
		return 0, fmt.Errorf("export bundle: %w", err)
	}
	if err := writeBundle(dir, b, rows); err != nil {
		return 0, fmt.Errorf("export bundle: %w", err)
	}
	return len(rows), nil
}

// conceptRow maps a parsed concept onto its stored row.
func (s *Service) conceptRow(bundleID string, c *okf.Concept) *store.Concept {
	fm, err := json.Marshal(c.Frontmatter)
	if err != nil {
		// A frontmatter that does not serialize (non-string keys) is stored
		// as the raw text of the block instead of refusing the concept.
		//nolint:errchkjson // the fallback below is always marshalable
		fm, _ = json.Marshal(map[string]string{"_raw": c.Content[:min(len(c.Content), 8192)]})
	}
	title := c.Title
	if title == "" {
		title = path.Base(c.ID)
	}
	return &store.Concept{
		BundleID: bundleID, Path: c.ID, Type: c.Type, Title: title, Description: c.Description, Tags: c.Tags,
		Status: c.Status, StaleAfter: c.StaleAfter, StaleMalformed: c.StaleMalformed, SupersededBy: c.SupersededBy,
		TrustTier: c.TrustTier(), Frontmatter: fm, Body: c.Body, Content: c.Content, ContentHash: hash(c.Content),
		Rank: c.TaskRank(),
	}
}

// chunkInputs splits a body into the chunks the service stores.
func chunkInputs(body string) []store.ChunkInput {
	chunks := okf.ChunkBody(body, okf.DefaultChunkOptions())
	out := make([]store.ChunkInput, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, store.ChunkInput{Ord: c.Ord, Heading: c.Heading, Text: c.Text})
	}
	return out
}

// citedEpisodes is the episodes a concept's file cites (x-capsa-derived-from): an
// empty set, never nil, when it cites none. A write replaces the CITES
// edges with what the file says now — a put that drops the key empties
// them, as ReplaceEpisodeSources once did. The service hands the set; the
// store (concepts.go, the cites lane) drops the old edges under a non-empty
// one only today, so an empty one leaves them until that guard is widened.
func citedEpisodes(c *okf.Concept) []int64 {
	if ids := derivedFromOf(c.Frontmatter); ids != nil {
		return ids
	}
	return []int64{}
}

// linkInputs is what a concept's file says its own links are: the kinds
// okf.Bundle.Edges stores — link, source, resource, superseded_by and
// depends_on (blocks is its reverse, derived and never stored) — each target
// a bundle-relative concept path. Whether the target is stored is the
// request's to decide: a link to a path that is not there is not an edge, as
// a broken link never was, and becomes one when the path is written or the
// relink pass runs.
func linkInputs(c *okf.Concept) []store.LinkInput {
	var out []store.LinkInput
	add := func(target, kind string) {
		if p, ok := okf.ResolvePath(c.Dir, target); ok {
			out = append(out, store.LinkInput{Kind: kind, Path: strings.TrimSuffix(p, ".md")})
		}
	}
	for _, l := range c.Links {
		add(l, okf.EdgeLink)
	}
	if c.SupersededBy != "" {
		add(c.SupersededBy, okf.EdgeSupersededBy)
	}
	if r, ok := c.Frontmatter["resource"]; ok {
		add(fmt.Sprint(r), okf.EdgeResource)
	}
	for _, src := range c.Sources {
		add(src.Resource, okf.EdgeSource)
	}
	// A dependency is already a concept id (DependsOn normalizes it).
	for _, dep := range c.DependsOn() {
		out = append(out, store.LinkInput{Kind: okf.EdgeDependsOn, Path: dep})
	}
	return out
}

// linksOfStored is the parser the relink pass hands the store
// (store.RelinkBundle): the links a stored file says its concept has. A
// stored file that is not a concept has no links, as it never had an edge.
func linksOfStored(src store.RelinkSource) ([]store.LinkInput, error) {
	c, err := okf.ParseConcept(src.Path, path.Dir(src.Path), []byte(src.Content))
	if err != nil {
		return []store.LinkInput{}, nil //nolint:nilerr // a stored non-concept (should not happen): no links to make edges
	}
	return linkInputs(c), nil
}

// relinkBundle links every concept of the bundle again from its stored file
// — what an import ends with, and what a write that stopped between its two
// steps leaves for the next pass. A concept's own links are replaced at its
// version inside one request, so two passes agree and nothing is locked. It
// answers how many links became edges. The mode is the caller's: a pass of
// its own (RelinkAll) sends every request unawaited but the last; an import
// hands Unawaited, and its audit row is the sequence's one awaited write.
func (s *Service) relinkBundle(ctx context.Context, slug string, opts ...store.SendOption) (int, error) {
	edges, err := s.repo.RelinkBundle(ctx, slug, "", linksOfStored, opts...)
	return edges, wrap("relink bundle", err)
}

// RelinkAll is the relink pass: every bundle is linked again from its stored
// files — what the server runs once at its start, for a write that stopped
// between its two steps (the concept stands; its inbound links waited for
// this pass or for the next write of theirs). A bundle's failure ends the
// pass with what was done before it — counted, as the answer says — and the
// next start tries again.
func (s *Service) RelinkAll(ctx context.Context) (bundles, edges int, err error) {
	rows, err := s.repo.ListBundles(ctx, s.chunkIdentity())
	if err != nil {
		return 0, 0, fmt.Errorf("list bundles: %w", err)
	}
	for i := range rows {
		n, err := s.relinkBundle(ctx, rows[i].Slug)
		if err != nil {
			return bundles, edges, fmt.Errorf("relink %s: %w", rows[i].Slug, err)
		}
		bundles++
		edges += n
	}
	return bundles, edges, nil
}

func slugRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_'
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// ---------------------------------------------------------------------------
// Concepts
// ---------------------------------------------------------------------------

// ConceptView is a concept as the API and MCP return it.
type ConceptView struct {
	Bundle       string           `json:"bundle"`
	Path         string           `json:"path"`
	Type         string           `json:"type"`
	Title        string           `json:"title"`
	Description  string           `json:"description"`
	Tags         []string         `json:"tags,omitempty"`
	Status       string           `json:"status"`
	TrustTier    string           `json:"trust_tier"`
	Stale        bool             `json:"stale"`
	StaleAfter   *time.Time       `json:"stale_after,omitempty"`
	SupersededBy string           `json:"superseded_by,omitempty"`
	Version      int              `json:"version"`
	Content      string           `json:"content"`
	Neighbors    []store.Neighbor `json:"neighbors,omitempty"`
	// Changed says whether the write that returns this view stored a new
	// version. False for a write that changed nothing — the same content
	// put again, a deprecation of what is deprecated, an edit that reads
	// the same — which is a success, and an agent must see it as one. A
	// read leaves it empty.
	Changed bool `json:"changed,omitempty"`
}

func (s *Service) view(ctx context.Context, b *store.Bundle, c *store.Concept) (*ConceptView, error) {
	nb, err := s.repo.ListNeighbors(ctx, c.ID)
	if err != nil {
		return nil, fmt.Errorf("neighbors of %s: %w", c.Path, err)
	}
	stale := c.StaleMalformed || (c.StaleAfter != nil && !time.Now().Before(*c.StaleAfter))
	return &ConceptView{Bundle: b.Slug, Path: c.Path, Type: c.Type, Title: c.Title, Description: c.Description,
		Tags: c.Tags, Status: c.Status, TrustTier: c.TrustTier, Stale: stale, StaleAfter: c.StaleAfter,
		SupersededBy: c.SupersededBy, Version: c.Version, Content: c.Content, Neighbors: nb}, nil
}

// GetConcept returns a concept.
func (s *Service) GetConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*ConceptView, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	c, err := s.repo.GetConcept(ctx, b.ID, NormalizePath(conceptPath))
	if err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	return s.view(ctx, b, c)
}

// ListConcepts lists the concepts of a bundle under a prefix.
func (s *Service) ListConcepts(ctx context.Context, tok *store.Token, slug, prefix string, includeNotCurrent bool) ([]store.ConceptSummary, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	concepts, err := s.repo.ListConcepts(ctx, b.Slug, NormalizePath(prefix), includeNotCurrent)
	return concepts, wrap("list concepts", err)
}

// Page sizes of a bundle listing.
const (
	DefaultListLimit = 200
	MaxListLimit     = 1000
)

// ConceptPage is one page of a bundle's concepts, in path order. NextCursor
// is the path of the last concept of the page, and empty on the last page.
type ConceptPage struct {
	Concepts   []store.ConceptSummary `json:"concepts"`
	NextCursor string                 `json:"next_cursor,omitempty"`
}

// ListConceptsPage lists up to limit concepts of a bundle under a prefix, in
// path order, starting after cursor (the path the previous page ended at).
// limit 0 is DefaultListLimit; anything else is clamped to 1..MaxListLimit —
// a small page is small, it is not raised to the default.
func (s *Service) ListConceptsPage(ctx context.Context, tok *store.Token, slug, prefix, cursor string, limit int, includeNotCurrent bool) (*ConceptPage, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	switch limit {
	case 0:
		limit = DefaultListLimit
	default:
		limit = min(max(limit, 1), MaxListLimit)
	}
	rows, err := s.repo.ListConceptsPage(ctx, b.Slug, NormalizePath(prefix), cursor, limit+1, includeNotCurrent)
	if err != nil {
		return nil, wrap("list concepts", err)
	}
	page := &ConceptPage{Concepts: rows}
	if len(rows) > limit {
		page.Concepts, page.NextCursor = rows[:limit], rows[limit-1].Path
	}
	return page, nil
}

// NormalizePath strips the ".md" suffix and slashes around a concept path.
func NormalizePath(p string) string {
	return strings.Trim(strings.TrimSuffix(strings.TrimSpace(p), ".md"), "/")
}

// ValidatePath reports whether p can be a concept id: a relative path inside
// the bundle, with no reserved filename and no dot-path.
func ValidatePath(p string) error {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "/") {
		return fmt.Errorf("%w: absolute", ErrInvalidPath)
	}
	p = NormalizePath(p)
	if p == "" {
		return fmt.Errorf("%w: empty", ErrInvalidPath)
	}
	switch {
	case strings.HasPrefix(p, "../") || p == ".." || slices.Contains(strings.Split(p, "/"), ".."):
		return fmt.Errorf("%w: escapes the bundle", ErrInvalidPath)
	case len(p) > 500:
		return fmt.Errorf("%w: too long", ErrInvalidPath)
	}
	if !okf.IsConceptFile(p + ".md") {
		return fmt.Errorf("%w: reserved or hidden", ErrInvalidPath)
	}
	return nil
}

// ErrMalformedFrontmatter marks frontmatter that does not parse as YAML.
// The parser's own message may quote the file — a key, an anchor name — so
// it is never part of the error: the error names the path, nothing more.
var ErrMalformedFrontmatter = errors.New("capsa: frontmatter does not parse")

// parse reads a concept file; a file without a type is ErrInvalidConcept.
func parse(p, content string) (*okf.Concept, error) {
	c, err := okf.ParseConcept(p, path.Dir(p), []byte(content))
	if errors.Is(err, okf.ErrNotConcept) {
		return nil, fmt.Errorf("%w: frontmatter needs a non-empty `type`", ErrInvalidConcept)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrMalformedFrontmatter, p)
	}
	return c, nil
}

// PutConcept stores a concept from its whole file content: a new concept, or
// a new version of an existing one. Unchanged content is a no-op, and the
// view says so (Changed false, with the stored version). The concept is
// chunked and embedded at once when the provider answers; when it does not,
// the chunks wait for the worker. ExpectVersion refuses the write when the
// concept is not at the version the caller read. A Task — written, or
// overwritten — is refused with store.ErrLeaseHeld while another token holds
// its lease: a claimed task is changed by its holder's hand only (the
// transitions and the janitor pass their own rule). The trust rule holds on
// every put: a `verified` event that is added or changed takes `admin`
// (mayVerify), and a put whose text differs from the stored file while
// `generated.at` did not move is a generation capsa stamps, so the concept
// reads as unverified until a person confirms it again (newGeneration; an
// identical re-put is a no-op). The write is one request — the concept, its
// chunks, its links, the episodes it cites and its audit row, last — and a
// write that creates the path links, in a second step, the concepts that
// linked to it while it was missing.
func (s *Service) PutConcept(ctx context.Context, tok *store.Token, slug, conceptPath, content string, opts ...WriteOption) (*ConceptView, bool, error) {
	o := writeOpts(opts)
	if o.versionChecked && o.expectedVersion < 0 {
		return nil, false, fmt.Errorf("%w: %d; 0 creates only, a stored version is 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	if err := ValidatePath(conceptPath); err != nil {
		return nil, false, err
	}
	p := NormalizePath(conceptPath)
	c, err := parse(p, content)
	if err != nil {
		return nil, false, err
	}
	if err := mayPutType(tok, c.Type); err != nil {
		return nil, false, err
	}
	// The episodes a write cites are merged into the file before it is
	// stored: the merged file is the version.
	if c, err = withDerivedFrom(p, content, c, o); err != nil {
		return nil, false, err
	}
	b, row, res, err := s.writeConcept(ctx, tok, slug, p, c, o, nil)
	if err != nil {
		return nil, false, err
	}
	return s.written(ctx, b, row, res)
}

// writeAttempts bounds the optimistic write: a write without an expected
// version whose pre-read went stale is read again and decided again this
// many times, then it answers the conflict.
const writeAttempts = 4

// writeConcept is a concept write on the store: a read, the decisions on
// what it saw, and ONE request — the concept, its chunks, its links, the
// episodes it cites, a skill's files (files, when the write carries them)
// and the audit row, the request's last entry — so everything here lands
// together or not at all, and a refused row takes the write back with it.
//
// The read is not locked. It holds because the write carries the version it
// saw: a write without an expected version passes the version its pre-read
// found (create-only when it found nothing), so two writers that read the
// same version cannot both pass — what the row lock made one step is now
// read, decide, write, and a stale answer comes back as a conflict. The
// service answers it with a new pre-read and a new decision (writeAttempts);
// a checked write answers the conflict at once, as the caller asked.
//
// The bundle is a stored one or a draft the request creates: a refused
// write leaves no empty bundle behind. A caller that resolved the bundle and
// read the path hands both (inBundle, justRead): the bundle is not looked up
// again, and the first round decides on what it saw — a stored bundle's
// pre-read and its slug are round trips for nothing otherwise (step H1d).
func (s *Service) writeConcept(ctx context.Context, tok *store.Token, slug, p string, c *okf.Concept, o writeOptions, files *store.SkillFileSet) (*store.Bundle, *store.Concept, store.UpsertConceptResult, error) {
	var (
		res      store.UpsertConceptResult
		b        *store.Bundle
		row      *store.Concept
		stored   *store.Concept
		err      error
		known    *store.Concept // the caller's read: the first round alone
		knownNow bool
	)
	if r := o.resolved; r != nil {
		b, known, knownNow = r.bundle, r.stored, r.read
	}
	if b == nil {
		if b, err = s.bundleForWrite(ctx, tok, slug); err != nil {
			return nil, nil, res, err
		}
	}
	for range writeAttempts {
		c, row, stored, err = s.decideConcept(ctx, tok, b, p, c, o, known, knownNow)
		known, knownNow = nil, false
		if err != nil {
			return nil, nil, res, err
		}
		res, err = s.repo.UpsertConceptIn(ctx, row, b, tok.Name, storeWrite(tok, o, c, stored, files))
		if !errors.Is(err, store.ErrVersionConflict) || o.versionChecked {
			break // the write's answer: a checked conflict, a lease, a failure — or the write itself
		}
		// An unchecked write that met another: read again, decide again.
	}
	switch {
	case err == nil:
	case errors.Is(err, store.ErrLeaseHeld):
		return nil, nil, res, s.leaseHeldOn(ctx, stored, tok)
	case errors.Is(err, store.ErrVersionConflict):
		return nil, nil, res, err //nolint:wrapcheck // an answer of the write, worded already: a prefix would bury the conflict
	case errors.Is(err, store.ErrRequestTooLarge) && files != nil:
		return nil, nil, res, fmt.Errorf("%w: the skill's files are too large for one request", ErrInvalidSkillFile)
	default:
		return nil, nil, res, fmt.Errorf("put concept: %w", err)
	}
	if fresh(b) {
		// Created by the write itself; its id is the request's to give.
		if made, err := s.bundle(ctx, slug); err == nil {
			b = made
		}
	}
	return b, row, res, nil
}

// decideConcept reads what a write meets — the concept it overwrites, if
// there is one; nil for a new path — and judges it: the type rule, the trust
// rule, the episodes it cites. It answers the concept to store (the
// generation rule may have restamped the file), the row to write and what
// the write met. What the caller read a moment ago (known, when knownNow) is
// the read: of a stored bundle the concept is read by its key alone, and of
// a draft — whose id no request knows — by the bundle, as before.
func (s *Service) decideConcept(ctx context.Context, tok *store.Token, b *store.Bundle, p string, c *okf.Concept, o writeOptions, known *store.Concept, knownNow bool) (next *okf.Concept, row, stored *store.Concept, err error) {
	switch {
	case knownNow:
		stored = known
	case fresh(b):
		stored, err = s.repo.GetConcept(ctx, b.ID, p)
	default:
		stored, err = s.repo.GetConceptOf(ctx, b, p)
	}
	switch {
	case err == nil:
	case errors.Is(err, store.ErrNotFound):
		stored = nil // a new path
	default:
		return nil, nil, nil, fmt.Errorf("put concept: %w", err)
	}
	if err := mayOverwriteType(tok, stored, c.Type); err != nil {
		return nil, nil, nil, err
	}
	if err := mayVerify(tok, stored, c); err != nil {
		return nil, nil, nil, err
	}
	// A write that cites episodes (DerivedFrom) meets two rules here: every
	// id is an episode of this bundle — a foreign one is not provenance, and
	// the write is refused with nothing stored — and a human-reviewed concept
	// is not rewritten by it (ErrHumanReviewed).
	if o.derivedFrom != nil {
		if stored != nil && stored.TrustTier == okf.TrustHumanReviewed {
			return nil, nil, nil, fmt.Errorf("%w: %s; write the new claim as a draft beside it (memory_put with "+
				"expected_version 0 and status draft, x-capsa-conflicts-with naming %s) and open a review task with task_create for both paths",
				ErrHumanReviewed, p, p)
		}
		ids := o.episodes()
		mine, err := s.repo.EpisodeIDsOfBundle(ctx, b.ID, ids)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("put concept: %w", err)
		}
		if len(mine) != len(ids) {
			return nil, nil, nil, fmt.Errorf("%w: an episode cited in derived_from is not an episode of bundle %s", store.ErrNotFound, b.Slug)
		}
	}
	row = s.conceptRow(b.ID, c)
	if stored != nil {
		content, stamp, err := s.newGeneration(tok, stored, row.Content, c)
		if err != nil {
			return nil, nil, nil, err
		}
		if stamp {
			// capsa authors this generation: the file is read again with its
			// stamp, and stored as that.
			if c, err = parse(p, content); err != nil {
				return nil, nil, nil, fmt.Errorf("stamp generation: %w", err)
			}
			row = s.conceptRow(b.ID, c)
		}
	}
	return c, row, stored, nil
}

// storeWrite is the repository's view of the write: the caller's options,
// what the write replaces in the same request — the chunks, the concept's
// own links, the episodes its file cites, a skill's files — and the audit
// row. The detail carries identifiers only.
func storeWrite(tok *store.Token, o writeOptions, c *okf.Concept, stored *store.Concept, files *store.SkillFileSet) store.WriteOptions {
	so := o.storeOptions(tok)
	so.Chunks, so.Links, so.DerivedFrom, so.Files = chunkInputs(c.Body), linkInputs(c), citedEpisodes(c), files
	if !o.versionChecked {
		// The version the pre-read saw, create-only when it saw nothing: the
		// decisions above were made on it, and a write over another writer's
		// version is refused and made again.
		if stored == nil {
			so.MustNotExist = true
		} else {
			so.ExpectedVersion = stored.Version
		}
	}
	// The lease invariant: a claimed task is changed by its holder's hand
	// only. A put of a Task — or of anything over a Task — is refused while
	// a lease another token holds sits on it. A transition names its own
	// token and the janitor its rule; every other caller is judged by the
	// token it carries — and one that carries none holds no lease, so any
	// lease at all refuses its write (the CLI's system token: `capsa lint
	// --slug --fix` leaves a claimed task alone, as `okf_lint` does). The
	// janitor is the one writer without a token that changes a task somebody
	// held, and it is no door: `ExpireTaskLeases` removes the lease that ran
	// out — on the server's clock — before the write, which then runs under
	// the strictest rule, so a live lease, or a claim that landed after the
	// expiry, refuses it.
	if c.Type == okf.TaskType || (stored != nil && stored.Type == okf.TaskType) {
		switch {
		case o.exceptLeaseOf != "", o.anyLeaseRefuses:
			// The caller named its rule: a transition, or the janitor.
		case tok.ID == "":
			so.AnyLeaseRefuses = true
		default:
			so.ExceptLeaseOf = tok.ID
		}
	}
	return so
}

// written is what comes after a write committed: a write that created the
// path links the concepts that linked to it while it was missing (its second
// step — a failure there is a warning: the concept stands, and its inbound
// links wait for the next write of theirs or the relink pass at start), the
// concept is indexed when it changed, and the view of it says whether it did.
func (s *Service) written(ctx context.Context, b *store.Bundle, row *store.Concept, res store.UpsertConceptResult) (*ConceptView, bool, error) {
	if res.Created {
		if _, err := s.repo.RelinkBundle(ctx, b.Slug, row.Path, linksOfStored); err != nil {
			s.logger.Warn("capsa: concept stored, the links into it wait for the next write of theirs or the relink pass", "path", row.Path, "error", shortErr(err))
		}
	}
	if res.Changed {
		if err := s.indexConcept(ctx, res.ID); err != nil {
			s.logger.Warn("capsa: concept stored, embedding deferred", "path", row.Path, "error", err)
		}
	}
	row.ID, row.Version = res.ID, res.Version
	v, err := s.view(ctx, b, row)
	if v != nil {
		v.Changed = res.Changed
	}
	return v, res.Created, err
}

// leaseHeldOn words a put refused because another token holds the lease of
// the task it writes: the holder and until when — identifiers — and the way
// out. When the lease moved on between the refusal and this read, the bare
// answer is the true one.
func (s *Service) leaseHeldOn(ctx context.Context, c *store.Concept, tok *store.Token) error {
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil || !has || lease.TokenID == tok.ID {
		return store.ErrLeaseHeld
	}
	return fmt.Errorf("%w: %s is held by %s until %s; the task tools write a claimed task, and a put writes it once it is free",
		store.ErrLeaseHeld, c.Path, lease.Holder, lease.LeaseUntil.UTC().Format(time.RFC3339))
}

// DeprecateConcept marks a concept deprecated in its own frontmatter, with
// an optional replacement, and stores that as a new version. ExpectVersion
// is checked as on PutConcept; without one, the write is conditional on the
// version this deprecation itself read. Deprecating a concept that is
// deprecated already changes nothing: the view says so (Changed false).
func (s *Service) DeprecateConcept(ctx context.Context, tok *store.Token, slug, conceptPath, supersededBy string, opts ...WriteOption) (*ConceptView, error) {
	if o := writeOpts(opts); o.versionChecked && o.expectedVersion < 1 {
		// "Must not exist" on a deprecation is a contradiction: the concept
		// is what is being deprecated.
		return nil, fmt.Errorf("%w: %d; a deprecation needs a stored version, 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	p := NormalizePath(conceptPath)
	if supersededBy != "" {
		supersededBy = "/" + strings.Trim(supersededBy, "/")
		if !strings.HasSuffix(supersededBy, ".md") {
			supersededBy += ".md"
		}
	}
	c, err := s.GetConcept(ctx, tok, slug, p)
	if err != nil {
		return nil, err
	}
	content, err := setFrontmatterKeys(c.Content, map[string]string{"status": "deprecated", "superseded_by": supersededBy})
	if err != nil {
		return nil, fmt.Errorf("deprecate %s: %w", p, err)
	}
	v, _, err := s.PutConcept(ctx, tok, slug, p, content, append(orExpected(opts, c.Version), auditAs("concept.deprecate", nil))...)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// setFrontmatterKeys returns the content with the top-level frontmatter keys
// set, rewriting only the lines that change so a diff stays small (§4:
// a producer should not re-serialize what it did not change). An empty value
// removes the key. Everything else — the delimiters, the body, the line
// endings, a byte order mark — stays byte for byte.
func setFrontmatterKeys(content string, kv map[string]string) (string, error) {
	return editFrontmatter(content, func(lines []string, nl string) []string {
		// Edit existing top-level lines in place, in a fixed order; collect
		// the new keys. A removed line becomes removed and is dropped below.
		const removed = "\x00"
		var missing []string
		for _, key := range slices.Sorted(maps.Keys(kv)) {
			val, found := kv[key], false
			for i, line := range lines {
				if !strings.HasPrefix(line, key+":") {
					continue
				}
				found = true
				if val == "" {
					lines[i] = removed
				} else {
					lines[i] = key + ": " + val + lineBreak(line)
				}
			}
			if !found && val != "" {
				missing = append(missing, key+": "+val)
			}
		}
		out := make([]string, 0, len(lines)+len(missing))
		for _, line := range lines {
			if line != removed {
				out = append(out, line)
			}
		}
		// New keys go right after `type:`, else at the end of the block, with
		// the line break of the line they follow.
		at, br := len(out), nl
		for i, line := range out {
			if strings.HasPrefix(line, "type:") {
				at, br = i+1, lineBreak(line)
				break
			}
		}
		if at == len(out) && len(out) > 0 {
			br = lineBreak(out[len(out)-1])
		}
		for i, l := range missing {
			out = slices.Insert(out, at+i, l+br)
		}
		return out
	})
}

// editFrontmatter returns the content with the lines of its frontmatter
// rewritten by fn. The delimiters, a byte order mark, the body and every
// line fn leaves alone stay byte for byte, so a CRLF file stays CRLF. fn
// receives the lines between the delimiters, each with its own line break,
// and nl, the file's line break; it returns the lines to store in their
// place. A file that is not a concept is ErrInvalidConcept.
func editFrontmatter(content string, fn func(lines []string, nl string) []string) (string, error) {
	front, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	front.Lines = fn(front.Lines, lineBreak(front.Open))
	return front.String() + body, nil
}

// lineBreak is how a line ends: "\r\n" or "\n". A line without either (the
// last line of a file) is taken to end like the others, with "\n".
func lineBreak(line string) string {
	if strings.HasSuffix(line, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// indexConcept embeds the pending chunks of one concept. The vectors are
// stored under the version the chunks were cut from: a write that moved the
// concept on while the provider answered makes them a no-op, and that
// write's own indexing stores its own.
func (s *Service) indexConcept(ctx context.Context, conceptID int64) error {
	if s.embed == nil {
		return ErrNoEmbeddings
	}
	// This concept's pending chunks and no others: the whole installation's
	// listing used to be read and opened here, on every put, for the chunks
	// of one concept to be picked out of it.
	pending, err := s.repo.ListPendingChunksOf(ctx, conceptID, s.chunkIdentity())
	if err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	var ords []int
	var texts []string
	for i := range pending {
		ords, texts = append(ords, pending[i].Ord), append(texts, s.chunkInput(&pending[i]))
	}
	if len(ords) == 0 {
		return nil
	}
	vecs, err := s.embed.Embed(ctx, texts, embed.Document)
	if err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	if _, err := s.repo.SetChunkEmbeddings(ctx, conceptID, pending[0].Version, s.chunkIdentity(), ords, vecs); err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	return nil
}

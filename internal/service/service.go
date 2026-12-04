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

	"github.com/jackc/pgx/v5/pgconn"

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
}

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
	return &Service{repo: repo, embed: provider, logger: logger, cfg: cfg}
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

// BundleInfo is a bundle with its concept count.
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
	Pending  int             `json:"pending_chunks"`
	Settings json.RawMessage `json:"settings"`
}

// ListBundles returns every bundle.
func (s *Service) ListBundles(ctx context.Context) ([]BundleInfo, error) {
	rows, err := s.repo.ListBundles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bundles: %w", err)
	}
	model := s.embedName()
	out := make([]BundleInfo, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		pending, err := s.repo.CountPendingChunks(ctx, r.ID, model)
		if err != nil {
			return nil, fmt.Errorf("count pending chunks of %s: %w", r.Slug, err)
		}
		out = append(out, BundleInfo{ID: r.ID, Slug: r.Slug, Title: r.Title, Description: r.Description, OKFVersion: r.OKFVersion,
			Concepts: r.Concepts, Pending: pending, Settings: r.Settings})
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

// StaleEmbeddings is how many chunks of the whole installation carry a
// vector the configured model did not make — another model's (not ranked),
// or of no recorded model (ranked as if the configured model made it) —
// waiting to be made again by the worker or `capsa index`. Zero without a
// provider.
func (s *Service) StaleEmbeddings(ctx context.Context) (int, error) {
	n, err := s.repo.CountStaleEmbeddings(ctx, "", s.embedName())
	if err != nil {
		return 0, fmt.Errorf("stale embeddings: %w", err)
	}
	return n, nil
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

// ensureBundle creates the bundle on first use — or refreshes its metadata —
// and returns it, through the repository the caller's write runs on.
func (s *Service) ensureBundle(ctx context.Context, repo *store.Repo, slug, title, description, version string) (*store.Bundle, error) {
	if version == "" {
		version = "0.3"
	}
	b, err := repo.UpsertBundle(ctx, slug, title, description, version, s.bundleSettings())
	if err != nil {
		return nil, fmt.Errorf("ensure bundle %s: %w", slug, err)
	}
	return b, nil
}

// bundle resolves a slug; an unknown slug is ErrNoBundle.
func (s *Service) bundle(ctx context.Context, slug string) (*store.Bundle, error) {
	return s.bundleOn(ctx, s.repo, slug)
}

// bundleOn is bundle on a given repository: the pool's, or the transaction
// of a write.
func (s *Service) bundleOn(ctx context.Context, repo *store.Repo, slug string) (*store.Bundle, error) {
	if slug == "" {
		return nil, ErrNoBundle
	}
	b, err := repo.GetBundle(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrNoBundle, slug)
	}
	if err != nil {
		return nil, fmt.Errorf("get bundle %s: %w", slug, err)
	}
	return b, nil
}

// bundleForWrite resolves the bundle of a write and checks the token against
// it. A bundle that does not exist yet is created — unless the token is
// restricted to a list of bundles, which by definition holds existing ones.
func (s *Service) bundleForWrite(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	return s.bundleForWriteOn(ctx, s.repo, tok, slug)
}

// bundleForWriteOn is bundleForWrite on a given repository — the
// transaction of the write, so that a bundle created on first use commits
// with the write or not at all.
func (s *Service) bundleForWriteOn(ctx context.Context, repo *store.Repo, tok *store.Token, slug string) (*store.Bundle, error) {
	b, err := s.bundleOn(ctx, repo, slug)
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
	return s.ensureBundle(ctx, repo, slug, "", "", "")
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
// transaction — a concept write (store.WriteOptions.Audit), an episode, a
// token, a bundle, an import (store.InTx), a task transition (the status
// write's row is the transition's) — so the row is there whenever the write
// is, and a row that cannot be written takes the write back: the caller is
// told, and nothing half-landed.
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

// auditFailure says why an audit row failed without the row in it: a database
// error is named by its code and constraint, because its message quotes the
// row it refused.
func auditFailure(err error) string {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return fmt.Sprintf("code=%s constraint=%s", pgErr.Code, pgErr.ConstraintName)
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
	// Lint counts what the linter found in the directory. It never blocks
	// the import: the spec is permissive, and the concepts are stored.
	Lint LintCounts `json:"lint"`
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
	// The whole import is one transaction, its audit row included: a bundle
	// is stored whole or not at all — an import that fails on its last
	// concept no longer leaves the ones before it in the database, and the
	// change feed never misses an import whose row could not be written.
	var st *ImportStats
	err = s.repo.InTx(ctx, func(tx *store.Repo) error {
		st, err = s.importInTx(ctx, tx, actor, src, b, slug, title, prune, wrap)
		return err
	})
	if err != nil {
		return nil, err
	}
	return st, nil
}

// importInTx is the body of an import, on the repository of its
// transaction: every statement it makes commits with the audit row it ends
// with.
func (s *Service) importInTx(ctx context.Context, repo *store.Repo, actor string, src *os.Root, b *okf.Bundle, slug, title string, prune, wrap bool) (*ImportStats, error) {
	bundle, err := s.ensureBundle(ctx, repo, slug, title, b.Description, b.Version)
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
	st := &ImportStats{Concepts: len(concepts)}
	// What the linter found in the directory; it never blocks the import
	// (LintBundle fails only on a nil bundle).
	if rep, lerr := okf.LintBundle(b, okf.LintOptions{}); lerr == nil {
		st.Lint = LintCounts{Errors: rep.Errors, Warnings: rep.Warnings}
	}
	// The lease invariant: the import writes with no token, so it holds no
	// lease, and a task a live lease sits on is not its file to change. The
	// decision is the write's own (store.WriteOptions.AnyLeaseRefuses, in
	// the statement, under the row lock), so a claim the import could not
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
		res, err := repo.UpsertConceptIf(ctx, row, actor, store.WriteOptions{AnyLeaseRefuses: true})
		switch {
		case errors.Is(err, store.ErrLeaseHeld):
			left = append(left, c.ID) // its holder's: no version, no chunks, no row
			continue
		case err != nil:
			return nil, fmt.Errorf("import %s: %w", c.ID, err)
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
		if err := repo.ReplaceChunks(ctx, res.ID, chunkInputs(c.Body)); err != nil {
			return nil, fmt.Errorf("import %s: %w", c.ID, err)
		}
		// An imported file's x-capsa-derived-from is followed as any write's
		// is — for the ids that are episodes of this bundle (a directory
		// exported from another installation carries none that are).
		if err := repo.ReplaceEpisodeSources(ctx, res.ID, derivedFromOf(c.Frontmatter)); err != nil {
			return nil, fmt.Errorf("import %s: %w", c.ID, err)
		}
	}
	st.ClaimedLeft = len(left)
	if prune {
		// Each pruned concept gets its concept.delete row in the delete's
		// own statement: a client of the change feed drops what it cached.
		// A task a live lease sits on is kept by the delete itself — the
		// same statement decides, so a claim that landed meanwhile is seen —
		// and is counted with the files left alone.
		gone, kept, err := repo.DeleteConceptsNotIn(ctx, bundle.ID, paths, &store.AuditRow{Actor: actor, Action: "concept.delete"})
		if err != nil {
			return nil, fmt.Errorf("import bundle: %w", err)
		}
		st.Removed, st.ClaimedLeft = int(gone), len(left)+int(kept)
	}
	// The graph is rebuilt from the directory's files — except for a task a
	// live lease sits on: the file that is stored is the bundle's, so its
	// links and its dependencies are that file's and not the directory's,
	// which was refused; and a held task the directory lost keeps its edges
	// as prune keeps its row.
	held, err := repo.ListHeldTasks(ctx, bundle.ID)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	graph, lost := storedGraph(concepts, held)
	edges, err := s.rebuildEdges(ctx, repo, bundle.ID, graph)
	if err != nil {
		return nil, err
	}
	st.Edges = edges
	pending, err := repo.CountPendingChunks(ctx, bundle.ID, s.embedName())
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	st.Pending = pending
	detail, err := json.Marshal(st) //nolint:errchkjson // counts
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	// The row of the import is written in its transaction: it is there
	// whenever the import is, and never without it.
	if err := repo.Audit(ctx, "", actor, "bundle.import", bundle.ID, b.Root, detail); err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	s.logger.Info("capsa: bundle imported", "bundle", slug, "concepts", st.Concepts, "created", st.Created,
		"updated", st.Updated, "pending", st.Pending, "claimed_left", st.ClaimedLeft, "lint_errors", st.Lint.Errors, "lint_warnings", st.Lint.Warnings)
	if st.ClaimedLeft > 0 {
		// Identifiers only (rule 1): which tasks the import did not touch,
		// so an operator knows where the directory and the bundle disagree.
		// The names come from reads beside the writes; a lease that ran out
		// in the instant between is counted and not named.
		named := slices.Clone(left)
		if prune {
			named = append(named, lost...)
		}
		s.logger.Warn("capsa: import left claimed tasks alone; import again once they are free",
			"bundle", slug, "count", st.ClaimedLeft, "paths", slices.Sorted(slices.Values(named)))
	}
	return st, nil
}

// storedGraph is what an import rebuilds a bundle's graph from: the
// directory's concepts, and in place of a task's its stored file whenever a
// live lease sits on that task — what the bundle holds is that file, and
// the directory's was refused. A held task the directory no longer holds
// keeps its place in the graph, as prune keeps its row; lost names those.
// Without a held task the graph is the directory's, and nothing is lost.
func storedGraph(concepts []*okf.Concept, held []store.HeldTask) (graph []*okf.Concept, lost []string) {
	graph = concepts
	if len(held) == 0 {
		return graph, nil
	}
	stored := make(map[string]*okf.Concept, len(held))
	for _, h := range held {
		c, err := okf.ParseConcept(h.Path, path.Dir(h.Path), []byte(h.Content))
		if err != nil {
			continue // a stored non-concept (should not happen) has no links
		}
		stored[h.Path] = c
	}
	inDirectory := make(map[string]bool, len(concepts))
	for _, c := range concepts {
		inDirectory[c.ID] = true
	}
	graph = make([]*okf.Concept, 0, len(concepts)+len(held))
	for _, c := range concepts {
		if inStore, ok := stored[c.ID]; ok {
			c = inStore
		}
		graph = append(graph, c)
	}
	for _, h := range held {
		if c, ok := stored[h.Path]; ok && !inDirectory[h.Path] {
			graph = append(graph, c)
			lost = append(lost, h.Path)
		}
	}
	return graph, lost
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
	rows, err := s.repo.ListConceptContents(ctx, b.ID)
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

// rebuildEdges stores the bundle graph computed from the given concepts. Of
// the task edges only depends_on is stored: blocks is its reverse, which
// Edges computes, and a relationship is stored once.
//
// The bundle's row lock comes first, before a concept is read: a rebuild
// is whole-bundle — delete everything, insert what the files say now — so
// one that read before another's commit and wrote after it would put back
// the links the other removed. Under the lock the second rebuild reads
// what the first committed. For a put or a bundle's import the lock is
// held since its first statement and this only re-takes it.
func (s *Service) rebuildEdges(ctx context.Context, repo *store.Repo, bundleID string, concepts []*okf.Concept) (int, error) {
	if err := repo.LockBundle(ctx, bundleID); err != nil {
		return 0, fmt.Errorf("rebuild edges: %w", err)
	}
	var scan *okf.Bundle
	if concepts == nil {
		rows, err := repo.ListConceptContents(ctx, bundleID)
		if err != nil {
			return 0, fmt.Errorf("rebuild edges: %w", err)
		}
		scan = &okf.Bundle{}
		for _, r := range rows {
			c, err := okf.ParseConcept(r.Path, path.Dir(r.Path), []byte(r.Content))
			if err != nil {
				continue // a stored non-concept (should not happen) has no links
			}
			scan.Concepts = append(scan.Concepts, c)
		}
	} else {
		scan = &okf.Bundle{Concepts: concepts}
	}
	edges := scan.Edges()
	inputs := make([]store.EdgeInput, 0, len(edges))
	for _, e := range edges {
		if e.Kind == okf.EdgeBlocks {
			continue // the reverse of depends_on, computed by Edges; stored once, as depends_on
		}
		inputs = append(inputs, store.EdgeInput{Src: e.From, Dst: e.To, Kind: e.Kind})
	}
	if err := repo.ReplaceEdges(ctx, bundleID, inputs); err != nil {
		return 0, fmt.Errorf("rebuild edges: %w", err)
	}
	return len(inputs), nil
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
	concepts, err := s.repo.ListConcepts(ctx, b.ID, NormalizePath(prefix), includeNotCurrent)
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
	rows, err := s.repo.ListConceptsPage(ctx, b.ID, NormalizePath(prefix), cursor, limit+1, includeNotCurrent)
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
// identical re-put is a no-op). The write records its audit row in its own
// transaction.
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
	var (
		b   *store.Bundle
		row *store.Concept
		res store.UpsertConceptResult
	)
	err = s.repo.InTx(ctx, func(tx *store.Repo) error {
		var err error
		b, row, res, err = s.writeConcept(ctx, tx, tok, slug, p, c, o, nil)
		return err
	})
	if err != nil {
		return nil, false, err //nolint:wrapcheck // worded inside: an answer of the write as it is, the rest with its operation
	}
	return s.written(ctx, b, row, res)
}

// writeConcept is the transaction of a concept write, on the repository's
// transaction: the bundle when the write creates it, the concept, the
// chunks, the edges — then more, what belongs to the same write and must
// commit with the concept (a skill's files) — and the audit row, last.
//
// One transaction: everything here commits together or not at all. (A
// chunk write that failed used to leave the new version stored with the
// previous version's chunks; a refused row left an empty bundle.) The row
// is the write's last statement: every audit insert takes a lock that is
// held until commit — so that ids follow commits — and this way it is held
// for an insert and a commit, not for the edges.
func (s *Service) writeConcept(ctx context.Context, tx *store.Repo, tok *store.Token, slug, p string, c *okf.Concept, o writeOptions,
	more func(tx *store.Repo, b *store.Bundle, row *store.Concept, res store.UpsertConceptResult) error,
) (*store.Bundle, *store.Concept, store.UpsertConceptResult, error) {
	var res store.UpsertConceptResult
	row := s.conceptRow("", c) // the bundle is known inside the transaction
	b, err := s.bundleForWriteOn(ctx, tx, tok, slug)
	if err != nil {
		return nil, nil, res, err
	}
	// The bundle's row lock, before a concept row is locked: every writer
	// to a bundle takes its locks in this order — the bundle, then its
	// concepts — as a bundle's deletion does (the row, then the cascade), so
	// the two wait for each other instead of deadlocking. Held to the
	// commit, it is what makes the rebuild's whole-bundle read and write
	// one step: a second writer reads what the first committed.
	if err := tx.LockBundle(ctx, b.ID); err != nil {
		return nil, nil, res, fmt.Errorf("put concept: %w", err)
	}
	// What the write meets, read under the row lock: the concept it
	// overwrites, if there is one.
	stored, err := tx.ConceptForUpdate(ctx, b.ID, p)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, nil, res, fmt.Errorf("put concept: %w", err)
	}
	if err := mayOverwriteType(tok, stored, c.Type); err != nil {
		return nil, nil, res, err
	}
	if err := mayVerify(tok, stored, c); err != nil {
		return nil, nil, res, err
	}
	// A write that cites episodes (DerivedFrom) meets two rules here, under
	// the locks: every id is an episode of this bundle — a foreign one is
	// not provenance, and the write is refused with nothing stored — and a
	// human-reviewed concept is not rewritten by it (ErrHumanReviewed).
	if o.derivedFrom != nil {
		if stored != nil && stored.TrustTier == okf.TrustHumanReviewed {
			return nil, nil, res, fmt.Errorf("%w: %s; write the new claim as a draft beside it (memory_put with "+
				"expected_version 0 and status draft, x-capsa-conflicts-with naming %s) and open a review task with task_create for both paths",
				ErrHumanReviewed, p, p)
		}
		ids := o.episodes()
		mine, err := tx.EpisodeIDsOfBundle(ctx, b.ID, ids)
		if err != nil {
			return nil, nil, res, fmt.Errorf("put concept: %w", err)
		}
		if len(mine) != len(ids) {
			return nil, nil, res, fmt.Errorf("%w: an episode cited in derived_from is not an episode of bundle %s", store.ErrNotFound, b.Slug)
		}
	}
	if stored != nil {
		content, stamp, err := s.newGeneration(tok, stored, row.Content, c)
		if err != nil {
			return nil, nil, res, err
		}
		if stamp {
			// capsa authors this generation: the file is read again with its
			// stamp, and stored as that.
			if c, err = parse(p, content); err != nil {
				return nil, nil, res, fmt.Errorf("stamp generation: %w", err)
			}
			row = s.conceptRow("", c)
		}
	}
	row.BundleID = b.ID
	so := o.storeOptions(tok)
	audit := *so.Audit
	so.Audit = nil
	// The lease invariant: a claimed task is changed by its holder's hand
	// only. A put of a Task — or of anything over a Task — is refused while
	// a lease another token holds sits on it. A transition names its own
	// token and the janitor its rule; every other caller is judged by the
	// token it carries — and one that carries none holds no lease, so any
	// lease at all refuses its write (the CLI's system token: `capsa lint
	// --slug --fix` leaves a claimed task alone, as `okf_lint` does). The
	// janitor is the one writer without a token that changes a task somebody
	// held, and it is no door: `ExpireTaskLeases` deletes the lease that ran
	// out — on the database's clock — before the write, which then runs
	// under the strictest rule, so a live lease, or a claim that landed after
	// the expiry, refuses it.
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
	res, err = tx.UpsertConceptIf(ctx, row, tok.Name, so)
	if err != nil {
		if errors.Is(err, store.ErrLeaseHeld) {
			return nil, nil, res, s.leaseHeldOn(ctx, stored, tok)
		}
		if errors.Is(err, store.ErrVersionConflict) {
			return nil, nil, res, err //nolint:wrapcheck // an answer of the write, worded already: a prefix would bury the conflict
		}
		return nil, nil, res, fmt.Errorf("put concept: %w", err)
	}
	if res.Changed {
		if err := tx.ReplaceChunks(ctx, res.ID, chunkInputs(c.Body)); err != nil {
			return nil, nil, res, fmt.Errorf("put concept: %w", err)
		}
		if !o.noEdges {
			if _, err := s.rebuildEdges(ctx, tx, b.ID, nil); err != nil {
				return nil, nil, res, err
			}
		}
		// The link rows follow the file: what its x-capsa-derived-from says
		// now, in the write's transaction — a later whole-file put that
		// drops the key empties them.
		if err := tx.ReplaceEpisodeSources(ctx, res.ID, derivedFromOf(c.Frontmatter)); err != nil {
			return nil, nil, res, fmt.Errorf("put concept: %w", err)
		}
	}
	if more != nil {
		if err := more(tx, b, row, res); err != nil {
			return nil, nil, res, err
		}
	}
	if err := tx.WriteAudit(ctx, audit, row, res); err != nil {
		return nil, nil, res, fmt.Errorf("put concept: %w", err)
	}
	return b, row, res, nil
}

// written is what comes after a write committed: the concept is indexed
// when it changed, and the view of it says whether it did.
func (s *Service) written(ctx context.Context, b *store.Bundle, row *store.Concept, res store.UpsertConceptResult) (*ConceptView, bool, error) {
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
	pending, err := s.repo.ListPendingChunksOf(ctx, conceptID, s.embed.Name())
	if err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	var ords []int
	var texts []string
	for _, p := range pending {
		ords, texts = append(ords, p.Ord), append(texts, okf.Chunk{Heading: p.Heading, Text: p.Text}.Input())
	}
	if len(ords) == 0 {
		return nil
	}
	vecs, err := s.embed.Embed(ctx, texts, embed.Document)
	if err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	if _, err := s.repo.SetChunkEmbeddings(ctx, conceptID, pending[0].Version, s.embed.Name(), ords, vecs); err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	return nil
}

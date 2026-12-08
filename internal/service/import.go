package service

// The import: a directory stored as a bundle, a sequence of requests whose audit row says whether it completed

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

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
	// Excluded is how many files the scan's Exclude patterns left out of
	// the directory: they are not in the bundle as this import reads it,
	// and under prune their stored concepts go.
	Excluded int `json:"excluded"`
	// Complete is false on a run that failed after it changed something:
	// what it stored stands, the import's audit row says so, and the same
	// command finishes the work. The stats come back with the error too.
	Complete bool `json:"complete"`
	// Lint counts what the linter found in the directory. Nothing in it
	// blocks the import — the spec is permissive, and the concepts are
	// stored — but one rule's findings stand before the first write:
	// CAPSA-W007, a line that looks like a secret (ErrSecrets).
	Lint ImportLint `json:"lint"`
	// SecretsAllowed is how many lines the import stored although they look
	// like a secret (okf.RuleSecret): set only under AllowSecrets, and zero
	// when the directory holds none.
	SecretsAllowed int `json:"secrets_allowed,omitempty"`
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

// LintCounts is the errors and warnings of a lint run over one file — what a
// write answers beside its concept. The MCP tools' output schema is drawn
// from this type: a field added here is bytes in every write's catalog, and
// the catalog's byte budget is a ratchet.
type LintCounts struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
}

// ImportLint is the lint of an import over its directory: the counts, and
// TopRules — the rules most of the findings come from: at most topShown,
// errors, warnings and infos counted together, the most first and a tie in
// id order. Nil without a finding. An import alone answers them.
type ImportLint struct {
	LintCounts
	TopRules []RuleCount `json:"top_rules,omitempty"`
}

// RuleCount is how many findings one rule has.
type RuleCount struct {
	ID       string       `json:"id"`
	Severity okf.Severity `json:"severity"`
	Count    int          `json:"count"`
}

// topShown is how many rules an import's lint names.
const topShown = 5

// ImportOptions is what an import is asked to do, beside the directory and
// the slug.
type ImportOptions struct {
	// Prune removes the concepts of the bundle that the directory no longer
	// holds.
	Prune bool
	// Wrap turns the directory's plain markdown files (no `type`) into
	// concepts.
	Wrap bool
	// Exclude is the scan's (okf.ScanBundleOptions.Exclude): what its
	// patterns name is not in the directory as the import reads it — never
	// linted, never stored, and under Prune a stored concept of it goes.
	Exclude []string
	// AllowSecrets stores the directory although a line of it looks like a
	// secret (okf.RuleSecret). Without it such a line is the import's gate:
	// ErrSecrets, before anything is written.
	AllowSecrets bool
}

// ErrSecrets is the import's gate: the directory holds what looks like a
// secret — a finding of okf.RuleSecret — and the import was not told to
// store it anyway (ImportOptions.AllowSecrets). capsa stores plaintext and
// sends every chunk to the embeddings provider, so what such an import puts
// in cannot be taken back; the gate stands before the first write.
var ErrSecrets = errors.New("the directory holds what looks like a secret")

// SecretsError is ErrSecrets with what the linter named: a path, a line and
// a kind for each finding — identifiers, never a value.
type SecretsError struct {
	Findings []okf.SecretFinding
}

func (e *SecretsError) Error() string {
	s := fmt.Sprintf("%s: %d line(s)", ErrSecrets, len(e.Findings))
	if len(e.Findings) > 0 {
		s += ", the first at " + e.Findings[0].String()
	}
	return s + "; move it out of the bundle, leave the file out with --exclude, or pass --allow-secrets to store it as written"
}

func (e *SecretsError) Unwrap() error { return ErrSecrets }

// ImportBundle stores the OKF bundle under dir as slug. Unchanged concepts
// (same content hash) are left alone, so a re-import is cheap. prune removes
// the concepts of the bundle that the directory no longer holds; wrap turns
// the directory's plain markdown files (no `type`) into concepts. Chunks are
// stored without embeddings; IndexPending (the worker, or the CLI's import)
// embeds them.
//
// A claimed task is left alone (docs/tasks.md §3): the import writes
// with no token, so it holds no lease. A file that differs from a task a
// live lease sits on is not written, prune does not delete such a task, and
// the graph takes the stored file for it. The import counts what it left
// (ClaimedLeft) and names the paths in a warning; the rest of the directory
// is imported, and the import succeeds.
//
// Not atomic: a sequence of requests, each its own commit — a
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
	return s.ImportBundleWith(ctx, actor, dir, slug, ImportOptions{Prune: prune, Wrap: wrap})
}

// ImportBundleWith is ImportBundle under its options; the lint of the
// directory is the scan's — an excluded file has no finding — and the stats
// count what the patterns left out.
func (s *Service) ImportBundleWith(ctx context.Context, actor, dir, slug string, opts ImportOptions) (*ImportStats, error) {
	if !validSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	b, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Exclude: opts.Exclude})
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	src, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	defer func() { _ = src.Close() }()
	// The gate stands before the first write: the lint of the directory is
	// made here, once, and what it says is the import's.
	lint, secrets, err := lintDirectory(b, opts.AllowSecrets)
	if err != nil {
		return nil, err
	}
	// The plain files the import wraps are read once, here, and the gate asks
	// of those very bytes: the lint read them a moment before, and one changed
	// since would be stored as it stands now. A read that fails ends the import
	// before anything is written.
	wrapped, err := readWrapped(src, b, opts.Wrap)
	if err != nil {
		return nil, err
	}
	if err := gateWrapped(wrapped, opts.AllowSecrets); err != nil {
		return nil, err
	}
	title := b.Title
	if title == "" {
		title = slug
	}
	return s.runImport(ctx, actor, b, slug, title, opts, lint, secrets, wrapped)
}

// runImport is the body of an import: the sequence of its requests. The
// lint of the directory — and the gate over it, and over the wrapped files'
// bytes — was made before it, by the caller: lint is what it found, secrets
// what it let through under AllowSecrets, and wrapped the bytes the wrapped
// concepts are made from (nil when nothing is wrapped). Nothing is read from
// the directory inside it: the first write stands after every read.
func (s *Service) runImport(ctx context.Context, actor string, b *okf.Bundle, slug, title string, opts ImportOptions, lint ImportLint, secrets int, wrapped map[string][]byte) (*ImportStats, error) {
	bundle, err := s.importTarget(ctx, slug, title, b.Description, b.Version)
	if err != nil {
		return nil, err
	}
	concepts, sourceHashes := importConcepts(b, wrapped)
	r := &importRun{
		s: s, actor: actor, slug: slug, root: b.Root, bundle: bundle,
		st: &ImportStats{Concepts: len(concepts), Excluded: b.Excluded, Complete: true, Lint: lint, SecretsAllowed: secrets},
	}
	paths, left, err := r.storeConcepts(ctx, concepts, sourceHashes)
	if err != nil {
		return r.fail(ctx, err)
	}
	if fresh(bundle) {
		// A bundle this run's first stored concept created — or nobody: an
		// import that stores nothing creates nothing, and writes no row.
		if r.bundle, err = s.storedDraft(ctx, slug, bundle); errors.Is(err, ErrNoBundle) {
			return r.st, nil
		} else if err != nil {
			return nil, err
		}
	}
	return r.end(ctx, paths, left, opts.Prune)
}

// importConcepts is what the import stores: the bundle's concepts and, when
// wrap is set, the plain markdown files of the directory (no `type`) turned
// into concepts with synthesized frontmatter, each with the hash of the file
// it was made from: their change detection is by the original file, so the
// timestamp in the frontmatter does not make every re-import a new version.
func importConcepts(b *okf.Bundle, wrapped map[string][]byte) (concepts []*okf.Concept, sourceHashes map[string]string) {
	concepts = b.Concepts
	sourceHashes = map[string]string{}
	if wrapped == nil {
		return concepts, sourceHashes
	}
	for _, rel := range b.NonConcepts {
		raw := wrapped[rel] // read once, before the gate; never again
		c := okf.WrapDocument(okf.ConceptID(rel), path.Dir(rel), raw, time.Now())
		sourceHashes[c.ID] = hash(string(raw))
		concepts = append(concepts, c)
	}
	return concepts, sourceHashes
}

// readWrapped reads the plain markdown files the import wraps, each once and
// before the first write: the wrapped concepts are made from these bytes and
// from no later read. Without Wrap nothing is read and the answer is nil.
func readWrapped(src *os.Root, b *okf.Bundle, wrap bool) (map[string][]byte, error) {
	if !wrap {
		return nil, nil
	}
	out := make(map[string][]byte, len(b.NonConcepts))
	for _, rel := range b.NonConcepts {
		raw, err := src.ReadFile(rel) // confined to the bundle root, like the scan
		if err != nil {
			return nil, fmt.Errorf("import bundle: %w", err)
		}
		out[rel] = raw
	}
	return out, nil
}

// gateWrapped is the secret gate over the bytes readWrapped captured: a line
// that looks like a secret refuses the import unless allow is set. It counts
// nothing — the lint counted the same files a moment before, and under
// AllowSecrets its count is the document's. The findings are in path and line
// order, so the error names the same first one every time.
func gateWrapped(wrapped map[string][]byte, allow bool) error {
	found := make([]okf.SecretFinding, 0, len(wrapped))
	for rel, raw := range wrapped {
		found = append(found, okf.SecretsIn(okf.ConceptID(rel), raw)...)
	}
	if len(found) == 0 || allow {
		return nil
	}
	slices.SortFunc(found, func(a, b okf.SecretFinding) int {
		if c := cmp.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return cmp.Compare(a.Line, b.Line)
	})
	return &SecretsError{Findings: found}
}

// lintDirectory is the lint of an import over its directory — the counts,
// and the top rules — and the import's gate over it: the findings of
// okf.RuleSecret refuse the import unless allow is set, and under it they
// are counted. Nothing else in the lint blocks the import. LintBundle fails
// only on a nil bundle, so a lint that failed counts nothing.
func lintDirectory(b *okf.Bundle, allow bool) (ImportLint, int, error) {
	rep := lintOrNothing(b)
	if rep == nil {
		return ImportLint{}, 0, nil
	}
	secrets := okf.SecretsOf(rep)
	if len(secrets) > 0 && !allow {
		return ImportLint{}, 0, &SecretsError{Findings: secrets}
	}
	return ImportLint{Errors: rep.Errors, Warnings: rep.Warnings, TopRules: topRules(rep.Findings)}, len(secrets), nil
}

// lintOrNothing is the linter's report over a directory; nil when the lint
// failed — LintBundle fails on a nil bundle alone — so a lint that failed
// counts nothing and gates nothing.
func lintOrNothing(b *okf.Bundle) *okf.LintReport {
	rep, err := okf.LintBundle(b, okf.LintOptions{})
	if err != nil {
		return nil
	}
	return rep
}

// topRules ranks a report's findings by their rule: the topShown with the
// most, errors, warnings and infos counted together, the most first and a
// tie in id order. Nil without a finding.
func topRules(findings []okf.Finding) []RuleCount {
	counts := map[string]*RuleCount{}
	for _, f := range findings {
		c := counts[f.Rule]
		if c == nil {
			c = &RuleCount{ID: f.Rule, Severity: f.Severity}
			counts[f.Rule] = c
		}
		c.Count++
	}
	out := make([]RuleCount, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	if len(out) == 0 {
		return nil
	}
	slices.SortFunc(out, func(a, b RuleCount) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out[:min(topShown, len(out))]
}

// importRun is an import's sequence of requests as it goes: who runs it, the
// bundle it writes into and the directory it read, the numbers it answers,
// and the bundle as it is stored — which changes when a draft becomes one.
type importRun struct {
	s      *Service
	actor  string
	slug   string
	root   string
	st     *ImportStats
	bundle *store.Bundle
}

// fail ends a run that failed after it changed something: what it wrote
// stands, and its row — the awaited write of the sequence — says so.
func (r *importRun) fail(ctx context.Context, err error) (*ImportStats, error) {
	return importFailed(ctx, r.s, r.actor, "bundle.import", r.slug, r.bundle, r.root, r.st, err)
}

// storeConcepts is the import's writes, one request a concept: the row, its
// chunks, its links, the episodes its x-capsa-derived-from cites (for ids
// that are episodes of this bundle — a directory exported from another
// installation carries none that are) and no row of its own, as ever.
// Unawaited: the sequence's last request, the import's row, makes them
// durable.
//
// The lease invariant: the import writes with no token, so it holds no
// lease, and a task a live lease sits on is not its file to change. The
// decision is the write's own (store.WriteOptions.AnyLeaseRefuses, in the
// request, on the server's clock), so a claim the import could not have read
// is met. A file that does not change the claimed task is the no-op it
// always was: nothing to write is never refused.
//
// It answers the paths stored — the prune keeps those — and the ones left
// alone, their holders'. A write that fails names what is stored so far.
func (r *importRun) storeConcepts(ctx context.Context, concepts []*okf.Concept, sourceHashes map[string]string) (paths, left []string, err error) {
	paths = make([]string, 0, len(concepts))
	for _, c := range concepts {
		paths = append(paths, c.ID)
		row := r.s.conceptRow(r.bundle.ID, c)
		if h, ok := sourceHashes[c.ID]; ok {
			row.ContentHash = h
		}
		res, err := r.s.repo.UpsertConceptInSeq(ctx, row, r.bundle, r.actor, store.WriteOptions{
			AnyLeaseRefuses: true, Chunks: chunkInputs(c.Body), Links: linkInputs(c), DerivedFrom: citedEpisodes(c),
		}, store.Unawaited())
		switch {
		case errors.Is(err, store.ErrLeaseHeld):
			left = append(left, c.ID) // its holder's: no version, no chunks, no row
			continue
		case err != nil:
			return nil, nil, fmt.Errorf("import bundle: %s: %w; %d of %d concepts are stored — import again to finish",
				c.ID, err, r.st.Created+r.st.Updated, len(concepts))
		}
		if !res.Changed {
			r.st.Unchanged++
			continue
		}
		if res.Version == 1 {
			r.st.Created++
		} else {
			r.st.Updated++
		}
	}
	return paths, left, nil
}

// end is the run after its writes: what was left alone is counted, the prune
// when it was asked for, what follows the stored files, the row of the import
// and its log line.
func (r *importRun) end(ctx context.Context, paths, left []string, prune bool) (*ImportStats, error) {
	r.st.ClaimedLeft = len(left)
	if prune {
		if err := r.prune(ctx, paths, left); err != nil {
			return r.fail(ctx, err)
		}
	}
	lost, err := r.follow(ctx, paths)
	if err != nil {
		return r.fail(ctx, err)
	}
	if st, err := r.row(ctx); err != nil {
		return st, err
	}
	r.s.importLeftAlone(r.slug, r.st, left, lost)
	return r.st, nil
}

// prune removes what the directory no longer holds, only after every write
// succeeded. Each pruned concept gets its concept.delete row in the delete's
// own request: a client of the change feed drops what it cached. A task a
// live lease sits on is kept by the delete itself — the same request decides,
// so a claim that landed meanwhile is seen — and is counted with the files
// left alone. gone comes with an error midway: what it deleted stands, and
// the failed run's row must speak for it.
func (r *importRun) prune(ctx context.Context, paths, left []string) error {
	gone, kept, err := r.s.repo.DeleteConceptsNotIn(ctx, r.bundle.ID, paths, &store.AuditRow{Actor: r.actor, Action: "concept.delete"})
	r.st.Removed, r.st.ClaimedLeft = int(gone), len(left)+int(kept)
	if err != nil {
		return fmt.Errorf("import bundle: %w", err)
	}
	return nil
}

// follow is what follows the stored files. The graph follows them: a task a
// live lease sits on keeps the file that is stored, so its links are that
// file's and not the directory's, which was refused; a held task the
// directory lost keeps its edges, as prune keeps its row. lost names those.
//
// The pass is the import's own sequence of requests: every one unawaited,
// under the row that ends the run. Awaited-last, as a pass of its own is, it
// was a second flush of the write-ahead log before the row (measured
// 2026-12-05). A run that fails after the pass and changed nothing
// writes no row: what the pass wrote — the same edges again — waits for the
// log's next flush, and the pass at the server's start makes it again if a
// crash takes it.
func (r *importRun) follow(ctx context.Context, paths []string) (lost []string, err error) {
	held, err := r.s.repo.ListHeldTasks(ctx, r.bundle.ID)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	lost = lostPaths(held, paths)
	edges, err := r.s.relinkBundle(ctx, r.slug, store.Unawaited())
	if err != nil {
		return nil, err
	}
	r.st.Edges = edges
	pending, err := r.s.repo.CountPendingChunks(ctx, r.bundle.ID, r.s.chunkIdentity())
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	r.st.Pending = pending
	return lost, nil
}

// row is the import's row — the sequence's one awaited write: what the run
// wrote unawaited is durable with it — and the log line of the import. A row
// that cannot be made answers no stats; a row the store refuses answers them
// with the error.
func (r *importRun) row(ctx context.Context) (*ImportStats, error) {
	detail, err := r.st.row(true)
	if err != nil {
		return nil, err
	}
	if err := r.s.repo.Audit(ctx, "", r.actor, "bundle.import", r.bundle.ID, r.root, detail); err != nil {
		return r.st, fmt.Errorf("import bundle: %w", err)
	}
	args := []any{"bundle", r.slug, "concepts", r.st.Concepts, "created", r.st.Created, "updated", r.st.Updated, "pending", r.st.Pending,
		"claimed_left", r.st.ClaimedLeft, "excluded", r.st.Excluded, "lint_errors", r.st.Lint.Errors, "lint_warnings", r.st.Lint.Warnings}
	if r.st.SecretsAllowed > 0 {
		// A count: what the import stored although it looks like a secret.
		args = append(args, "secrets_allowed", r.st.SecretsAllowed)
	}
	if top := r.st.Lint.TopRules; len(top) > 0 {
		// What the counts come from, `id:count` a rule: without a finding
		// there is nothing to name.
		keys := make([]string, len(top))
		for i, r := range top {
			keys[i] = r.ID + ":" + strconv.Itoa(r.Count)
		}
		args = append(args, "lint_top", keys)
	}
	r.s.logger.Info("capsa: bundle imported", args...)
	return r.st, nil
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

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
	// ClaimedLeft counts the tasks a live lease kept the import from writing or, under prune, deleting; their paths are named on stderr.
	ClaimedLeft int `json:"claimed_left"`
	Edges       int `json:"edges"`
	Pending     int `json:"pending_chunks"`
	// Excluded is how many files the scan's Exclude patterns left out; under prune their stored concepts go.
	Excluded int `json:"excluded"`
	// Complete is false on a run that failed after it changed something; the same command finishes the work.
	Complete bool `json:"complete"`
	// Lint is the linter's counts over the directory. Nothing in it blocks the
	// import but CAPSA-W007, a line that looks like a secret (ErrSecrets).
	Lint ImportLint `json:"lint"`
	// SecretsAllowed is how many lines that look like a secret were stored anyway; zero without AllowSecrets.
	SecretsAllowed int `json:"secrets_allowed,omitempty"`
}

// changed says whether a failed run left anything behind that its row must speak for.
func (st *ImportStats) changed() int { return st.Created + st.Updated + st.Removed }

// row is the import's audit document: the counts, saying whether the run is complete.
func (st *ImportStats) row(complete bool) (json.RawMessage, error) {
	st.Complete = complete
	raw, err := json.Marshal(st) //nolint:errchkjson // the error is checked below; counts and a bool
	return raw, err              //nolint:wrapcheck // worded by every caller with its action
}

// LintCounts is the errors and warnings of a lint run over one file. The MCP
// tools' output schema is drawn from this type: a field added here is bytes
// in every write's catalog.
type LintCounts struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
}

// ImportLint is the lint of an import over its directory: the counts, and
// TopRules, at most topShown rules with the most findings, the most first
// and a tie in id order. Nil without a finding.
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

// ImportOptions is what an import is asked to do, beside the directory and the slug.
type ImportOptions struct {
	// Prune removes the concepts of the bundle that the directory no longer holds.
	Prune bool
	// Wrap turns the directory's plain markdown files (no `type`) into concepts.
	Wrap bool
	// Exclude is the scan's patterns: what they name is never linted, never stored,
	// and under Prune a stored concept of it goes.
	Exclude []string
	// AllowSecrets stores the directory although a line of it looks like a secret
	// (okf.RuleSecret); without it ErrSecrets refuses the import before anything is written.
	AllowSecrets bool
}

// ErrSecrets is the import's gate: the directory holds what looks like a
// secret (okf.RuleSecret) and ImportOptions.AllowSecrets is not set. What is
// stored goes to the embeddings provider and cannot be taken back, so the
// gate stands before the first write.
var ErrSecrets = errors.New("the directory holds what looks like a secret")

// SecretsError is ErrSecrets with what the linter named: a path, a line and a kind for each finding — identifiers, never a value.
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

// ImportBundle stores the OKF bundle under dir as slug; an unchanged concept
// (same content hash) is left alone. Chunks are stored without vectors.
//
// A sequence of requests, not atomic: a run that fails leaves what it wrote,
// its audit row carries complete:false, and the same command finishes the
// work; the prune runs only after every write succeeded. A claimed task is
// left alone (docs/tasks.md §3).
func (s *Service) ImportBundle(ctx context.Context, actor, dir, slug string, prune, wrap bool) (*ImportStats, error) {
	return s.ImportBundleWith(ctx, actor, dir, slug, ImportOptions{Prune: prune, Wrap: wrap})
}

// ImportBundleWith is ImportBundle under its options: an excluded file has no finding and counts as excluded.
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
	// The gate stands before the first write: the lint is made here, once.
	lint, secrets, err := lintDirectory(b, opts.AllowSecrets)
	if err != nil {
		return nil, err
	}
	// The wrapped files are read once, here, so the gate asks of the very bytes that are stored.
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

// runImport is the body of an import: the sequence of its requests. Nothing is
// read from the directory inside it: the first write stands after every read.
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
		// A bundle is created by the run's first stored concept; an import that
		// stores nothing creates nothing and writes no row.
		if r.bundle, err = s.storedDraft(ctx, slug, bundle); errors.Is(err, ErrNoBundle) {
			return r.st, nil
		} else if err != nil {
			return nil, err
		}
	}
	return r.end(ctx, paths, left, opts.Prune)
}

// importConcepts is what the import stores: the bundle's concepts and the
// wrapped plain files, each with the hash of the file it was made from, so
// the synthesized timestamp does not make every re-import a new version.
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

// readWrapped reads the plain files the import wraps, each once; nil without Wrap.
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

// gateWrapped is the secret gate over the bytes readWrapped captured. It
// counts nothing: the lint counted the same files, and under allow that count
// is the document's.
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

// lintDirectory is the lint of an import over its directory, and its gate:
// a finding of okf.RuleSecret refuses the import unless allow is set. Nothing
// else blocks it.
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

// lintOrNothing is the linter's report over a directory; nil when the lint failed, so it counts nothing.
func lintOrNothing(b *okf.Bundle) *okf.LintReport {
	rep, err := okf.LintBundle(b, okf.LintOptions{})
	if err != nil {
		return nil
	}
	return rep
}

// topRules ranks a report's findings by their rule: the topShown with the most, the most first, a tie in id order.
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
// bundle, the counts, and the bundle as it is stored.
type importRun struct {
	s      *Service
	actor  string
	slug   string
	root   string
	st     *ImportStats
	bundle *store.Bundle
}

// fail ends a run that failed after it changed something: what it wrote
// stands, and its row says so.
func (r *importRun) fail(ctx context.Context, err error) (*ImportStats, error) {
	return importFailed(ctx, r.s, r.actor, "bundle.import", r.slug, r.bundle, r.root, r.st, err)
}

// storeConcepts is the import's writes, one request a concept, unawaited:
// the import's row makes them durable. The import writes with no token, so
// it holds no lease, and a task a live lease sits on is not its file to
// change: the write's own condition decides (store.WriteOptions.AnyLeaseRefuses),
// and an unchanged file is never refused. It answers the paths stored and the
// ones left alone.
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

// end is the run after its writes: what was left alone is counted, the prune,
// what follows the stored files, the row of the import.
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
// succeeded. A task a live lease sits on is kept by the delete itself and
// counted with the files left alone; what a failed run deleted stands, and
// its row must speak for it.
func (r *importRun) prune(ctx context.Context, paths, left []string) error {
	gone, kept, err := r.s.repo.DeleteConceptsNotIn(ctx, r.bundle.ID, paths, &store.AuditRow{Actor: r.actor, Action: "concept.delete"})
	r.st.Removed, r.st.ClaimedLeft = int(gone), len(left)+int(kept)
	if err != nil {
		return fmt.Errorf("import bundle: %w", err)
	}
	return nil
}

// follow is what follows the stored files: a task a live lease sits on keeps
// the file that is stored, so its links are that file's; lost names the held
// tasks the directory lost. The pass is the import's own sequence, every
// request unawaited under the row that ends the run.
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

// row is the import's row, the sequence's one awaited write: what the run
// wrote unawaited is durable with it. A row the store refuses answers the
// stats with the error.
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
		args = append(args, "secrets_allowed", r.st.SecretsAllowed)
	}
	if top := r.st.Lint.TopRules; len(top) > 0 {
		keys := make([]string, len(top))
		for i, r := range top {
			keys[i] = r.ID + ":" + strconv.Itoa(r.Count)
		}
		args = append(args, "lint_top", keys)
	}
	r.s.logger.Info("capsa: bundle imported", args...)
	return r.st, nil
}

// storedDraft answers the bundle a draft stood for once a write of this run created it; ErrNoBundle when nobody did.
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

// importProgress is what a failed import says of itself: whether the run changed anything, and its row's document.
type importProgress interface {
	changed() int
	row(complete bool) (json.RawMessage, error)
}

// importFailed ends an import that failed after it began to write. A run that
// changed something writes its row with complete:false, the awaited write
// that makes the rest durable; a run that changed nothing writes none.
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

// importLeftAlone warns of the tasks the import did not touch, by path
// alone. A lease that ran out between the read and the write is counted and not named.
func (s *Service) importLeftAlone(slug string, st *ImportStats, left, lost []string) {
	if st.ClaimedLeft == 0 && len(lost) == 0 {
		return
	}
	named := append(slices.Clone(left), lost...)
	s.logger.Warn("capsa: import left claimed tasks alone; import again once they are free",
		"bundle", slug, "count", st.ClaimedLeft, "paths", slices.Sorted(slices.Values(named)))
}

// lostPaths names the held tasks the directory no longer holds: the prune kept them, the graph keeps their stored file.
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

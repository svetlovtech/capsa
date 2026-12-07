package service

// The import: a directory stored as a bundle, a sequence of requests whose audit row says whether it completed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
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
// A claimed task is left alone (docs/tasks.md §3): the import writes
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

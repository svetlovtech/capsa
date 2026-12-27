package service

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A bundle's lint between two of its writes: the hygiene, the review and a lint of a stored bundle answer from one
// lint made after the bundle's last write, until its next one.

// lintCacheBound is how many bundles keep their lint: the least recently used leaves.
const lintCacheBound = 64

// lintFlightTime bounds a lint that callers share. It is nobody's request to cancel — a caller that leaves takes
// nothing from the others — so it runs under a context of its own, and this is where that context ends.
const lintFlightTime = 2 * time.Minute

// lintReads is how many times a read resolves a bundle under its slug when the bundle leaves it as its lint is
// made: the read is made again under the bundle that stands, and no more than this.
const lintReads = 3

// errBundleLeft says that the bundle a lint resolved no longer stood under its slug when its files were listed
// — deleted or renamed, its slug free for another to take — so the listing answered what stands there, which
// is no lint of the bundle asked for. Such a lint is kept by no reader. The error is ErrNoBundle: a caller that
// does not read again answers the bundle as unknown. lintSnapshotOf and ReviewPage read again, resolving the slug
// anew and admitting the token to the bundle that stands as to one asked for by name.
var errBundleLeft = fmt.Errorf("%w: the bundle left its slug as its lint was made", ErrNoBundle)

// lintSnapshot is one bundle's lint. head is the number it stands under: the greatest number of the bundle's rows
// of the audit log, read before its files were — so nothing here is older than the key — and a write of the bundle
// moves that number: the snapshot is answered no more. concepts are the linted ones by their identity alone (the
// id, the type and the status the review ranks by) and rows the review's candidates with the version and the last
// write of the content that was linted. Nothing here is handed out as it stands: lintReport and lintHygiene answer
// copies, for a caller may cut a report to its page.
type lintSnapshot struct {
	bundle   string
	head     int64
	report   *LintReport
	hygiene  *Hygiene
	concepts []*okf.Concept
	rows     []store.ConceptSummary
}

// lintReport is the snapshot's report as a caller's own.
func (snap *lintSnapshot) lintReport() *LintReport {
	rep := *snap.report
	rep.Findings = slices.Clone(rep.Findings)
	rep.MissingTargets = slices.Clone(rep.MissingTargets)
	for i := range rep.MissingTargets {
		rep.MissingTargets[i].From = slices.Clone(rep.MissingTargets[i].From)
	}
	return &rep
}

// lintHygiene is the snapshot's hygiene as a caller's own.
func (snap *lintSnapshot) lintHygiene() *Hygiene {
	h := *snap.hygiene
	h.MostWanted, h.Keys = slices.Clone(h.MostWanted), slices.Clone(h.Keys)
	for i := range h.MostWanted {
		h.MostWanted[i].From = slices.Clone(h.MostWanted[i].From)
	}
	h.ByFolder, h.ByType, h.ByWriter = slices.Clone(h.ByFolder), slices.Clone(h.ByType), slices.Clone(h.ByWriter)
	return &h
}

// lintCache keeps a bundle's lint between two of its writes: one entry a bundle, under the number it was made at,
// at most lintCacheBound bundles — the least recently used the first to leave. No time stands in it: an entry is
// answered while its number is the bundle's. A read drops nothing and writes nothing but the lint's own entry.
// The zero value is ready.
type lintCache struct {
	mu      sync.Mutex
	held    []string                 // the bundles' ids, the least recently used first
	entries map[string]*lintSnapshot // by the bundle's id
	flights map[lintKey]*lintFlight  // the lints being made
}

// lintKey is a lint's: a bundle at the number its rows stood at when the lint was asked for. The callers of one
// key wait on one lint. A caller that read a newer number never waits on an older lint: it would be answered what
// stood before a write that caller has seen.
type lintKey struct {
	bundle string
	head   int64
}

// lintFlight is a lint being made. Those who wait on it leave when done closes, with the snapshot or the error.
type lintFlight struct {
	done chan struct{}
	snap *lintSnapshot
	err  error
}

// get answers the bundle's lint made under head: nil when none stands under it. A hit is the bundle's latest use.
func (c *lintCache) get(bundle string, head int64) *lintSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	snap := c.entries[bundle]
	if snap == nil || snap.head != head {
		return nil
	}
	c.touch(bundle)
	return snap
}

// drop takes a bundle's lint away: the next read lints again.
func (c *lintCache) drop(bundle string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, bundle)
	if i := slices.Index(c.held, bundle); i >= 0 {
		c.held = slices.Delete(c.held, i, i+1)
	}
}

// touch makes the bundle the most recently used. The lock is held.
func (c *lintCache) touch(bundle string) {
	if i := slices.Index(c.held, bundle); i >= 0 {
		c.held = slices.Delete(c.held, i, i+1)
	}
	c.held = append(c.held, bundle)
}

// keep holds a bundle's lint, the one entry it has; at the bound the entry of a bundle new here makes the least
// recently used leave. The lock is held.
func (c *lintCache) keep(snap *lintSnapshot) {
	if c.entries == nil {
		c.entries, c.flights = map[string]*lintSnapshot{}, map[lintKey]*lintFlight{}
	}
	if _, stands := c.entries[snap.bundle]; !stands && len(c.held) >= lintCacheBound {
		delete(c.entries, c.held[0])
		c.held = c.held[1:]
	}
	c.entries[snap.bundle] = snap
	c.touch(snap.bundle)
}

// lint answers the bundle's lint under key: the entry made under it — a late caller takes it, and reads the bundle
// no second time —, the lint being made under it — the caller waits on it —, or its own, by run. A lint that
// failed is kept by nobody: the next caller makes its own. A caller whose context ends while it waits answers
// that, and nothing of the lint.
func (c *lintCache) lint(ctx context.Context, key lintKey, run func(ctx context.Context) (*lintSnapshot, error)) (*lintSnapshot, error) {
	c.mu.Lock()
	if f := c.flights[key]; f != nil {
		c.mu.Unlock()
		select {
		case <-f.done:
			return f.snap, f.err
		case <-ctx.Done():
			return nil, fmt.Errorf("wait for the bundle's lint: %w", ctx.Err())
		}
	}
	// A late caller found no entry before the lint that made it ended, and comes here after that lint ended: no
	// flight stands, and the entry the lint kept does. From the entry the bundle is read no second time.
	if snap := c.entries[key.bundle]; snap != nil && snap.head == key.head {
		c.touch(key.bundle)
		c.mu.Unlock()
		return snap, nil
	}
	f := &lintFlight{done: make(chan struct{})}
	if c.flights == nil {
		c.flights = map[lintKey]*lintFlight{}
	}
	c.flights[key] = f
	c.mu.Unlock()

	bounded, end := context.WithTimeout(context.WithoutCancel(ctx), lintFlightTime)
	snap, err := run(bounded)
	end()
	c.mu.Lock()
	delete(c.flights, key)
	if err == nil {
		c.keep(snap)
	}
	f.snap, f.err = snap, err
	c.mu.Unlock()
	close(f.done)
	return snap, err
}

// lintSnapshotOf answers a stored bundle's lint as it stands: the one made after its last write when no write of
// the bundle has come since — a write of another bundle moves nothing — and a new lint otherwise, one at a time a
// bundle: the callers of one lint wait on it. A bundle the token may not read answers ErrNoBundle, like an
// unknown one. Nothing is written.
func (s *Service) lintSnapshotOf(ctx context.Context, tok *store.Token, slug string) (*lintSnapshot, error) {
	for range lintReads {
		b, err := s.bundle(ctx, slug)
		if err != nil {
			return nil, err
		}
		if err := visible(tok, b); err != nil {
			return nil, err
		}
		snap, err := s.lintSnapshotBase(ctx, b)
		if !errors.Is(err, errBundleLeft) {
			return snap, err
		}
	}
	return nil, errBundleLeft
}

// lintSnapshotBase is lintSnapshotOf for a bundle the caller resolved and admitted already: a page that
// reads a base by two ways holds the one it resolved, whatever is made under its slug meanwhile.
func (s *Service) lintSnapshotBase(ctx context.Context, b *store.Bundle) (*lintSnapshot, error) {
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	// The number is read where the bundle's rows are — the database of its base when it has one — and before its
	// files: a listing read after it holds nothing older than it, and a write landing between the two moves it.
	head, err := repo.BundleAuditHead(ctx, b.ID)
	if err != nil {
		return nil, fmt.Errorf("lint bundle %s: %w", b.Slug, err)
	}
	if snap := s.lints.get(b.ID, head); snap != nil {
		return snap, nil
	}
	return s.lints.lint(ctx, lintKey{bundle: b.ID, head: head}, func(ctx context.Context) (*lintSnapshot, error) {
		return lintBundleOnce(ctx, repo, b, head)
	})
}

// lintBundleOnce is the lint a miss makes. The bundle's files are read once, their versions beside their content,
// parsed and linted; the hygiene is summarized over the report and the facts; the review's rows are taken from the
// same listing, so a finding is never labelled with a version its content did not have — a concept written after
// the listing is the next lint's, under the bundle's new number.
// The listing walks the slug's keys, not the bundle's id: a bundle deleted after the caller resolved it, its slug
// taken meanwhile, has the other's files listed under its own number. So the bundle is read again under the slug
// once the files are: another one, or none, and this lint is nobody's (errBundleLeft).
func lintBundleOnce(ctx context.Context, repo store.Store, b *store.Bundle, head int64) (*lintSnapshot, error) {
	rows, err := repo.ListConceptContents(ctx, b.Slug)
	if err != nil {
		return nil, fmt.Errorf("lint bundle %s: %w", b.Slug, err)
	}
	stands, err := repo.GetBundle(ctx, b.Slug)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errBundleLeft
	}
	if err != nil {
		return nil, fmt.Errorf("lint bundle %s: the bundle under its slug: %w", b.Slug, err)
	}
	if stands.ID != b.ID {
		return nil, errBundleLeft
	}
	var (
		scan  = &okf.Bundle{Version: b.OKFVersion, Manifest: bundleManifest(b)}
		files []store.ConceptContent // the listing's rows of the concepts, as scan.Concepts are
	)
	for _, r := range rows {
		c, err := okf.ParseConcept(r.Path, path.Dir(r.Path), []byte(r.Content))
		switch {
		case errors.Is(err, okf.ErrNotConcept):
			continue // stored, but not a concept: it has no rules to break
		case err != nil:
			scan.FileErrors = append(scan.FileErrors, okf.FileError{Path: r.Path + ".md", Err: err, Content: []byte(r.Content)})
		default:
			scan.Concepts = append(scan.Concepts, c)
			files = append(files, r)
		}
	}
	rep, err := okf.LintBundleWithContext(ctx, scan, okf.LintOptions{})
	if err != nil {
		return nil, fmt.Errorf("lint bundle %s: %w", b.Slug, err)
	}
	report := &LintReport{Bundle: b.Slug, OKFVersion: scan.Version, Source: lintSourceStored, LintReport: *rep}
	snap := &lintSnapshot{bundle: b.ID, head: head, report: report,
		hygiene: &Hygiene{HygieneSummary: *okf.HygieneOf(b.Slug, &report.LintReport, okf.FactsOf(scan.Concepts))}}
	candidates := map[string]bool{}
	for _, f := range rep.Findings {
		if ReviewPlace(f.Rule) >= 0 {
			candidates[strings.TrimSuffix(f.Path, ".md")] = true
		}
	}
	for i, c := range scan.Concepts {
		snap.concepts = append(snap.concepts, &okf.Concept{ID: c.ID, Type: c.Type, Status: c.Status})
		if candidates[c.ID] {
			snap.rows = append(snap.rows, store.ConceptSummary{Path: c.ID, Type: c.Type, Status: c.Status,
				Version: files[i].Version, UpdatedAt: files[i].UpdatedAt})
		}
	}
	return snap, nil
}

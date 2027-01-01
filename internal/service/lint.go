package service

import (
	"context"
	"errors"
	"fmt"
	"path"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// LintSourceStored marks a report over stored concepts: the rules that need the files capsa does
// not keep did not run, and a link to such a file reads as broken.
const lintSourceStored = "stored"

// LintSourceDirectory marks a report over a bundle directory, where every file of the bundle is there to be linted.
const LintSourceDirectory = "directory"

// LintReport is what the API and MCP return for a lint of a stored bundle.
type LintReport struct {
	Bundle     string `json:"bundle"`
	OKFVersion string `json:"okf_version,omitempty"`
	Source     string `json:"source"`
	okf.LintReport
}

// FixedConcept is a concept the fixer changed, or — in a dry run — would
// change. Version is the version after the write, 0 in a dry run.
type FixedConcept struct {
	Path    string   `json:"path"`
	Applied []string `json:"applied"`
	Version int      `json:"version"`
}

// LintBundle lints a stored bundle: every concept, with the neighbors it has in the store. Without options it is
// the bundle's lint made once between two of its writes (lintSnapshotOf); options of the caller's — an instant of
// their own — are linted for them alone. A bundle the token may not read answers ErrNoBundle, exactly like an
// unknown one.
func (s *Service) LintBundle(ctx context.Context, tok *store.Token, slug string, opts okf.LintOptions) (*LintReport, error) {
	if opts == (okf.LintOptions{}) {
		snap, err := s.lintSnapshotOf(ctx, tok, slug)
		if err != nil {
			return nil, err
		}
		return snap.lintReport(), nil
	}
	b, scan, _, err := s.storedBundle(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	rep, err := okf.LintBundleWithContext(ctx, scan, opts)
	if err != nil {
		return nil, fmt.Errorf("lint bundle %s: %w", slug, err)
	}
	return &LintReport{Bundle: b.Slug, OKFVersion: scan.Version, Source: lintSourceStored, LintReport: *rep}, nil
}

// LintBundleAs is LintBundle on the CLI's behalf: no calling token, so every bundle is visible.
func (s *Service) lintBundleAs(ctx context.Context, slug string, opts okf.LintOptions) (*LintReport, error) {
	return s.LintBundle(ctx, systemToken("cli"), slug, opts)
}

// FixBundle applies the safe fixes to a stored bundle: a dry run returns what would change and
// writes nothing; apply stores each fixed concept as a new version through PutConcept, under the
// calling token and under the version the run read the concept at, and audits bundle.lint_fix.
// Applying takes the write scope; the service checks it.
func (s *Service) FixBundle(ctx context.Context, tok *store.Token, slug string, apply bool) (*LintReport, []FixedConcept, error) {
	if apply {
		if err := mayWrite(tok); err != nil {
			return nil, nil, err
		}
	}
	b, scan, rows, err := s.storedBundle(ctx, tok, slug)
	if err != nil {
		return nil, nil, err
	}
	if apply {
		// Before a fix is written: the policy refuses the run, not the first fix it would store.
		if err := writable(b); err != nil {
			return nil, nil, err
		}
	}
	// Nothing is written until every fix is known to apply: a refused write
	// changes nothing — rather than the concepts before it, and no row for
	// the run.
	planned, err := planFixes(scan, rows)
	if err != nil {
		return nil, nil, err
	}
	if apply {
		wrote, err := s.storeFixes(ctx, tok, slug, b, planned)
		if err != nil {
			return nil, fixedConcepts(planned[:wrote]), err
		}
		// The bundle changed, and its lint stands no more: the lint below is made again, under the new number.
		s.lints.drop(b.ID)
	}
	report, err := s.LintBundle(ctx, tok, slug, okf.LintOptions{})
	if err != nil {
		return nil, nil, err
	}
	return report, fixedConcepts(planned), nil
}

// FixBundleAs is FixBundle on the CLI's behalf: no calling token, an actor
// name for the versions and the audit trail.
func (s *Service) FixBundleAs(ctx context.Context, actor, slug string, apply bool) (*LintReport, []FixedConcept, error) {
	return s.FixBundle(ctx, systemToken(actor), slug, apply)
}

// planFixes is what a run would store, in the scan's order: every concept with the fixes the linter's
// fixer applies to its content, the file it becomes, and the version the listing read the concept at — the
// one its write expects. The list is empty, not nil, when there is none.
func planFixes(scan *okf.Bundle, rows []store.ConceptContent) ([]plannedFix, error) {
	versions := make(map[string]int, len(rows))
	for _, r := range rows {
		versions[r.Path] = r.Version
	}
	planned := []plannedFix{}
	for _, r := range scan.Concepts {
		content, applied, err := fixedContent(r.ID, r.Dir, []byte(r.Content))
		if err != nil {
			return nil, err
		}
		if len(applied) == 0 {
			continue
		}
		planned = append(planned, plannedFix{fixed: FixedConcept{Path: r.ID, Applied: applied}, concept: r, content: string(content), version: versions[r.ID]})
	}
	return planned, nil
}

// fixedContent is okf.FixContent on one concept's file as it stands: the content after the
// linter's fixes and their ids. An error names the concept.
func fixedContent(p, dir string, content []byte) (fixed []byte, applied []string, err error) {
	fixed, applied, err = okf.FixContent(p, dir, content, okf.LintOptions{})
	if err != nil {
		return nil, nil, fixErr(p, err)
	}
	return fixed, applied, nil
}

// fixErr is an error of a fix: the concept's path, then the error.
func fixErr(p string, err error) error {
	return fmt.Errorf("fix %s: %w", p, err)
}

// storeFixes stores the planned fixes and records the run: one audit row (bundle.lint_fix, the
// paths and their count) and a log line. It returns how many were written.
func (s *Service) storeFixes(ctx context.Context, tok *store.Token, slug string, b *store.Bundle, planned []plannedFix) (int, error) {
	// The base's store, asked before the first fix: the fixes' rows and the row of the run stand in one database.
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return 0, err
	}
	wrote, err := s.applyFixes(ctx, tok, slug, planned)
	if err != nil {
		return wrote, err
	}
	paths := make([]string, len(planned))
	for i, p := range planned {
		paths[i] = p.fixed.Path
	}
	s.auditNote(ctx, repo, tok.ID, tok.Name, store.ActionBundleLintFix, b.ID, "", map[string]any{"fixed": len(planned), "paths": paths})
	s.logger.Info("capsa: bundle fixed", "bundle", slug, "concepts", len(planned), "actor", tok.Name)
	return wrote, nil
}

// plannedFix is one fix a run will store: what the run answers for the concept, the concept, its
// fixed file, and the version the listing read the concept at.
type plannedFix struct {
	fixed   FixedConcept
	concept *okf.Concept
	content string
	version int
}

// applyFixes stores each planned fix as a new version under the token, and the version it wrote
// goes on the fix. A write carries the version the listing read the concept at, so a concept
// written since then is not written over: the store refuses it, and the run ends there, naming
// it. Each write carries the concept's own links in its request, so there is nothing to rebuild
// at the end. When a write fails, the concepts before it stand.
func (s *Service) applyFixes(ctx context.Context, tok *store.Token, slug string, planned []plannedFix) (int, error) {
	wrote := 0
	for i, p := range planned {
		v, _, err := s.PutConcept(ctx, tok, slug, p.concept.ID, p.content, ExpectVersion(p.version))
		if err != nil {
			return wrote, fixErr(p.concept.ID, err)
		}
		planned[i].fixed.Version = v.Version
		wrote++
	}
	return wrote, nil
}

// fixedConcepts is what a run answers for its fixes: each as it stands, with the version a write
// gave it. The list is empty, not nil, when there is none.
func fixedConcepts(planned []plannedFix) []FixedConcept {
	fixed := make([]FixedConcept, len(planned))
	for i, p := range planned {
		fixed[i] = p.fixed
	}
	return fixed
}

// FixConcept applies the linter's safe fixes to one stored concept: a dry run (apply false)
// returns what would change and writes nothing; apply stores the fixed file as a new version through
// PutConcept, under the calling token, which takes the write scope.
func (s *Service) fixConcept(ctx context.Context, tok *store.Token, slug, conceptPath string, apply bool) ([]string, error) {
	if apply {
		if err := mayWrite(tok); err != nil {
			return nil, err
		}
	}
	p, c, err := s.storedConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	content, applied, err := fixedContent(p, path.Dir(p), []byte(c.Content))
	if err != nil {
		return nil, err
	}
	if !apply || len(applied) == 0 {
		return applied, nil
	}
	if _, _, err := s.PutConcept(ctx, tok, slug, p, string(content), ExpectVersion(c.Version)); err != nil {
		return nil, err
	}
	return applied, nil
}

// storedConcept is the one stored concept a fix names: its path normalised
// and validated, a bundle the token may read, the concept read.
func (s *Service) storedConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (p string, c *store.Concept, err error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return "", nil, err
	}
	if err := visible(tok, b); err != nil {
		return "", nil, err
	}
	p = NormalizePath(conceptPath)
	if err := validatePath(p); err != nil {
		return "", nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return "", nil, err
	}
	c, err = repo.GetConcept(ctx, b.ID, p)
	if err != nil {
		return "", nil, fmt.Errorf("fix %s: %w", p, err)
	}
	return p, c, nil
}

// LintContent is the inline check before a memory_store: the rules of one
// file, without the bundle. conceptPath is what memory_store would take.
func (s *Service) LintContent(conceptPath, content string, opts okf.LintOptions) []okf.Finding {
	p := NormalizePath(conceptPath)
	return okf.LintContent(p, path.Dir(p), []byte(content), opts)
}

// storedBundle resolves the slug, checks the token and reads the bundle the
// way the linter needs it: every concept with its content, parsed — and beside the scan the listing's
// rows, whose versions a fix's writes expect.
func (s *Service) storedBundle(ctx context.Context, tok *store.Token, slug string) (b *store.Bundle, scan *okf.Bundle, rows []store.ConceptContent, err error) {
	if b, err = s.bundle(ctx, slug); err != nil {
		return nil, nil, nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, nil, nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, nil, err
	}
	rows, err = repo.ListConceptContents(ctx, b.Slug)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("lint bundle %s: %w", slug, err)
	}
	scan = &okf.Bundle{Version: b.OKFVersion, Manifest: bundleManifest(b)}
	for _, r := range rows {
		c, err := okf.ParseConcept(r.Path, path.Dir(r.Path), []byte(r.Content))
		switch {
		case errors.Is(err, okf.ErrNotConcept):
			continue // stored, but not a concept: it has no rules to break
		case err != nil:
			scan.FileErrors = append(scan.FileErrors, okf.FileError{Path: r.Path + ".md", Err: err, Content: []byte(r.Content)})
		default:
			scan.Concepts = append(scan.Concepts, c)
		}
	}
	return b, scan, rows, nil
}

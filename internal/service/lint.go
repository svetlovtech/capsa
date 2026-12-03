package service

import (
	"context"
	"errors"
	"fmt"
	"path"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// LintSourceStored marks a report over stored concepts: the rules that need
// the files capsa does not keep did not run (index.md, log.md, assets, the
// plain .md files), and a link to such a file reads as broken.
const LintSourceStored = "stored"

// LintSourceDirectory marks a report over a bundle directory, where every
// file of the bundle is there to be linted.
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

// LintBundle lints a stored bundle: every concept, with the neighbors it
// has in the store. A bundle the token may not read answers ErrNoBundle,
// exactly like an unknown one.
func (s *Service) LintBundle(ctx context.Context, tok *store.Token, slug string, opts okf.LintOptions) (*LintReport, error) {
	b, scan, err := s.storedBundle(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	rep, err := okf.LintBundle(scan, opts)
	if err != nil {
		return nil, fmt.Errorf("lint bundle %s: %w", slug, err)
	}
	return &LintReport{Bundle: b.Slug, OKFVersion: scan.Version, Source: LintSourceStored, LintReport: *rep}, nil
}

// LintBundleAs is LintBundle on the CLI's behalf: no calling token, so
// every bundle is visible.
func (s *Service) LintBundleAs(ctx context.Context, slug string, opts okf.LintOptions) (*LintReport, error) {
	return s.LintBundle(ctx, &store.Token{Name: "cli"}, slug, opts)
}

// FixBundle applies the safe fixes to a stored bundle: a dry run returns
// what would change and writes nothing; apply stores each fixed concept as
// a new version through PutConcept, under the calling token, and audits
// bundle.lint_fix. The report is the one after the run: what a dry run
// shows is what apply would leave. Applying takes the write scope, as every
// write does (a Skill among the fixed concepts takes `skills`, as always);
// the service checks it.
func (s *Service) FixBundle(ctx context.Context, tok *store.Token, slug string, apply bool) (*LintReport, []FixedConcept, error) {
	return s.fixBundleWith(ctx, tok, slug, apply)
}

// FixBundleAs is FixBundle on the CLI's behalf: no calling token, an actor
// name for the versions and the audit trail.
func (s *Service) FixBundleAs(ctx context.Context, actor, slug string, apply bool) (*LintReport, []FixedConcept, error) {
	return s.fixBundleWith(ctx, systemToken(actor), slug, apply)
}

func (s *Service) fixBundleWith(ctx context.Context, tok *store.Token, slug string, apply bool) (*LintReport, []FixedConcept, error) {
	if apply {
		if err := mayWrite(tok); err != nil {
			return nil, nil, err
		}
	}
	b, scan, err := s.storedBundle(ctx, tok, slug)
	if err != nil {
		return nil, nil, err
	}
	// Nothing is written until every fix is known to apply: a token that may
	// not write one concept of the bundle (a Skill without `skills`) changes
	// nothing — rather than the concepts before it, and no row for the run.
	fixed, planned := []FixedConcept{}, []plannedFix{}
	for _, r := range scan.Concepts {
		content, applied, err := okf.FixContent(r.ID, r.Dir, []byte(r.Content), okf.LintOptions{})
		if err != nil {
			return nil, nil, fmt.Errorf("fix %s: %w", r.ID, err)
		}
		if len(applied) == 0 {
			continue
		}
		if apply {
			if err := mayPutType(tok, r.Type); err != nil {
				return nil, nil, fmt.Errorf("fix %s: nothing was written, the run stops here: %w", r.ID, err)
			}
		}
		fixed = append(fixed, FixedConcept{Path: r.ID, Applied: applied})
		planned = append(planned, plannedFix{concept: r, content: string(content)})
	}
	if apply {
		wrote, err := s.applyFixes(ctx, tok, slug, b.ID, planned, fixed)
		if err != nil {
			return nil, fixed[:wrote], err
		}
		paths := make([]string, len(fixed))
		for i, f := range fixed {
			paths[i] = f.Path
		}
		s.audit(ctx, tok.ID, tok.Name, "bundle.lint_fix", b.ID, "", map[string]any{"fixed": len(fixed), "paths": paths})
		s.logger.Info("capsa: bundle fixed", "bundle", slug, "concepts", len(fixed), "actor", tok.Name)
	}
	report, err := s.LintBundle(ctx, tok, slug, okf.LintOptions{})
	if err != nil {
		return nil, nil, err
	}
	return report, fixed, nil
}

// plannedFix is one fix a run will store: the concept and its fixed file.
type plannedFix struct {
	concept *okf.Concept
	content string
}

// applyFixes stores each planned fix as a new version under the token, and
// rebuilds the edges of the bundle once at the end: a write of a concept
// otherwise recomputes the links of the whole bundle, and a fix run cost
// the bundle's size per fixed concept. When a write fails, the concepts
// before it stand (each a complete version of itself) and the graph follows
// them. It returns how many were written.
func (s *Service) applyFixes(ctx context.Context, tok *store.Token, slug, bundleID string, planned []plannedFix, fixed []FixedConcept) (int, error) {
	wrote := 0
	for i, p := range planned {
		v, _, err := s.PutConcept(ctx, tok, slug, p.concept.ID, p.content, withoutEdges())
		if err != nil {
			if _, e := s.rebuildEdgesNow(context.WithoutCancel(ctx), bundleID); e != nil {
				s.logger.Warn("capsa: fixed concepts stored, their links are rebuilt by the next write", "error", e)
			}
			return wrote, fmt.Errorf("fix %s: %w", p.concept.ID, err)
		}
		fixed[i].Version = v.Version
		wrote++
	}
	if wrote > 0 {
		if _, err := s.rebuildEdgesNow(ctx, bundleID); err != nil {
			return wrote, fmt.Errorf("fix bundle %s: %w", slug, err)
		}
	}
	return wrote, nil
}

// rebuildEdgesNow is the rebuild of a bundle's edges in a transaction of
// its own: the bundle's lock, the read, the write. (On the pool the lock
// would be released with the statement that took it.)
func (s *Service) rebuildEdgesNow(ctx context.Context, bundleID string) (int, error) {
	var n int
	err := s.repo.InTx(ctx, func(tx *store.Repo) error {
		var err error
		n, err = s.rebuildEdges(ctx, tx, bundleID, nil)
		return err
	})
	return n, err //nolint:wrapcheck // worded inside, by the rebuild
}

// FixConcept applies the linter's safe fixes to one stored concept: a dry
// run (apply false) returns what would change and writes nothing; apply
// stores the fixed file as a new version through PutConcept, under the
// calling token — which takes the write scope, and `skills` for a Skill.
// An empty answer means the concept needs no fix.
func (s *Service) FixConcept(ctx context.Context, tok *store.Token, slug, conceptPath string, apply bool) ([]string, error) {
	if apply {
		if err := mayWrite(tok); err != nil {
			return nil, err
		}
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	p := NormalizePath(conceptPath)
	if err := ValidatePath(p); err != nil {
		return nil, err
	}
	c, err := s.repo.GetConcept(ctx, b.ID, p)
	if err != nil {
		return nil, fmt.Errorf("fix %s: %w", p, err)
	}
	if apply {
		if err := mayPutType(tok, c.Type); err != nil {
			return nil, err
		}
	}
	content, applied, err := okf.FixContent(p, path.Dir(p), []byte(c.Content), okf.LintOptions{})
	if err != nil {
		return nil, fmt.Errorf("fix %s: %w", p, err)
	}
	if !apply || len(applied) == 0 {
		return applied, nil
	}
	if _, _, err := s.PutConcept(ctx, tok, slug, p, string(content), ExpectVersion(c.Version)); err != nil {
		return nil, err
	}
	return applied, nil
}

// LintContent is the inline check before a memory_put: the rules of one
// file, without the bundle. conceptPath is what memory_put would take.
func (s *Service) LintContent(conceptPath, content string, opts okf.LintOptions) []okf.Finding {
	p := NormalizePath(conceptPath)
	return okf.LintContent(p, path.Dir(p), []byte(content), opts)
}

// storedBundle resolves the slug, checks the token and reads the bundle the
// way the linter needs it: every concept with its content, parsed.
func (s *Service) storedBundle(ctx context.Context, tok *store.Token, slug string) (b *store.Bundle, scan *okf.Bundle, err error) {
	if b, err = s.bundle(ctx, slug); err != nil {
		return nil, nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, nil, err
	}
	rows, err := s.repo.ListConceptContents(ctx, b.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("lint bundle %s: %w", slug, err)
	}
	scan = &okf.Bundle{Version: b.OKFVersion}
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
	return b, scan, nil
}

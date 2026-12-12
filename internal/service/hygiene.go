package service

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// HygieneGroup is one row of a by-dimension table of a hygiene summary: the
// concepts of one folder, type or writer and their signals — okf's, as
// every route answers the same one.
type HygieneGroup = okf.HygieneGroup

// HygieneKey is an unknown frontmatter key and how many concepts carry it: okf's, as every route answers the same one.
type HygieneKey = okf.HygieneKey

// Hygiene says where the mess of a stored bundle is: not a finding a line,
// but the counts — of the whole bundle, then by folder, by type and by
// writer. The counts and the rows are okf.HygieneSummary's, made by
// okf.HygieneOf as a directory's are.
// Counts and identifiers only leave the service: no body, no title, no description.
type Hygiene struct {
	okf.HygieneSummary
}

// Hygiene summarizes the hygiene of a stored bundle: one lint of it, as
// LintBundle makes it, and the frontmatter of its concepts. A bundle the
// token may not read answers ErrNoBundle, like an unknown one.
func (s *Service) Hygiene(ctx context.Context, tok *store.Token, slug string) (*Hygiene, error) {
	_, h, err := s.lintWithHygiene(ctx, tok, slug)
	return h, err
}

// LintHygieneAs is LintBundleAs and the hygiene of the bundle in one read
// of its concepts, on the CLI's behalf: no calling token, so every bundle is
// visible.
func (s *Service) LintHygieneAs(ctx context.Context, slug string) (*LintReport, *Hygiene, error) {
	return s.lintWithHygiene(ctx, &store.Token{Name: "cli"}, slug)
}

// lintWithHygiene is the one read behind Hygiene: the bundle linted once, and the summary built over
// the report and the concepts by the one grouping both make (okf.HygieneOf).
func (s *Service) lintWithHygiene(ctx context.Context, tok *store.Token, slug string) (*LintReport, *Hygiene, error) {
	b, scan, report, err := s.lintStored(ctx, tok, slug)
	if err != nil {
		return nil, nil, err
	}
	return report, &Hygiene{HygieneSummary: *okf.HygieneOf(b.Slug, &report.LintReport, okf.FactsOf(scan.Concepts))}, nil
}

// lintStored is the one read and the one lint behind the hygiene and the review: the bundle resolved and
// visible to the token, its concepts read and linted once. The scan is returned for what the lint saw of
// the concepts, and the bundle for the store the base's rows are read from.
func (s *Service) lintStored(ctx context.Context, tok *store.Token, slug string) (b *store.Bundle, scan *okf.Bundle, report *LintReport, err error) {
	if b, scan, err = s.storedBundle(ctx, tok, slug); err != nil {
		return nil, nil, nil, err
	}
	rep, err := okf.LintBundle(scan, okf.LintOptions{})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("lint bundle %s: %w", slug, err)
	}
	return b, scan, &LintReport{Bundle: b.Slug, OKFVersion: scan.Version, Source: LintSourceStored, LintReport: *rep}, nil
}

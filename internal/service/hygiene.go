package service

import (
	"context"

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
// okf.HygieneOf over the concepts as one lint of the bundle read them: made
// once between two of its writes.
// Counts and identifiers only leave the service: no body, no title, no description.
type Hygiene struct {
	okf.HygieneSummary
}

// Hygiene answers the bundle's Hygiene from the lint made after its last
// write. A bundle the token may not read answers ErrNoBundle, like an
// unknown one.
func (s *Service) Hygiene(ctx context.Context, tok *store.Token, slug string) (*Hygiene, error) {
	snap, err := s.lintSnapshotOf(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	return snap.lintHygiene(), nil
}

// LintHygieneAs is LintBundleAs and the hygiene of the bundle in one read
// of its concepts, on the CLI's behalf: no calling token, so every bundle is
// visible.
func (s *Service) LintHygieneAs(ctx context.Context, slug string) (*LintReport, *Hygiene, error) {
	snap, err := s.lintSnapshotOf(ctx, systemToken("cli"), slug)
	if err != nil {
		return nil, nil, err
	}
	return snap.lintReport(), snap.lintHygiene(), nil
}

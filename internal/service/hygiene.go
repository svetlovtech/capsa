package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// HygieneGroup is one row of a by-dimension table of a hygiene summary: the
// concepts of one folder, type or writer and their signals. The row is
// okf's, as a directory and a stored bundle answer the same one.
type HygieneGroup = okf.HygieneGroup

// HygieneKey is an unknown frontmatter key and how many concepts carry it:
// okf's, as every door answers the same one.
type HygieneKey = okf.HygieneKey

// HygieneBacklog is the bundle's consolidation queue, read without a page
// of notes: how many episodes wait and when the oldest of them happened.
// A directory has none: the queue is the store's.
type HygieneBacklog struct {
	EpisodesWaiting int        `json:"episodes_waiting"`
	OldestAt        *time.Time `json:"oldest_at,omitempty"`
}

// Hygiene says where the mess of a stored bundle is: not a finding a line,
// but the counts — of the whole bundle, then by folder, by type and by
// writer — which is what tells whose template forgets links, and the
// backlog. The counts and the rows are okf.HygieneSummary's, made by
// okf.HygieneOf over the bundle's report and its concepts — the one
// grouping a directory goes through too; the backlog is the service's, the
// queue being the store's. Counts and identifiers only leave the service:
// no body, no title, no description (a folder, a type, a key's name and a
// writer are identifiers, as the change feed's are).
type Hygiene struct {
	okf.HygieneSummary
	Backlog HygieneBacklog `json:"backlog"`
}

// MarshalJSON is the document as the service first answered it: the
// summary's keys in their order, the backlog last. Left to the encoder
// alone, the keys of an embedded struct come after the outer type's own,
// and the backlog would lead.
func (h Hygiene) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value, as the route's view holds one
	head, err := json.Marshal(h.HygieneSummary)
	if err != nil {
		return nil, fmt.Errorf("the hygiene of a bundle as JSON: %w", err)
	}
	tail, err := json.Marshal(h.Backlog)
	if err != nil {
		return nil, fmt.Errorf("a backlog as JSON: %w", err)
	}
	out := make([]byte, 0, len(head)+len(tail)+len(`,"backlog":`)+1)
	out = append(out, head[:len(head)-1]...)
	out = append(out, `,"backlog":`...)
	out = append(out, tail...)
	return append(out, '}'), nil
}

// Hygiene summarizes the hygiene of a stored bundle: one lint of it, as
// LintBundle makes it, and the frontmatter of its concepts. A bundle the
// token may not read answers ErrNoBundle, exactly like an unknown one.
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

// lintWithHygiene is the one read behind Hygiene: the bundle as the linter
// needs it — every concept with its content, parsed — linted once, and the
// summary built over the report and the concepts by the one grouping both
// doors share (okf.HygieneOf), with the backlog after it.
func (s *Service) lintWithHygiene(ctx context.Context, tok *store.Token, slug string) (*LintReport, *Hygiene, error) {
	b, scan, err := s.storedBundle(ctx, tok, slug)
	if err != nil {
		return nil, nil, err
	}
	rep, err := okf.LintBundle(scan, okf.LintOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("lint bundle %s: %w", slug, err)
	}
	waiting, oldest, err := s.repo.CountEpisodeQueue(ctx, b.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("hygiene bundle %s: %w", slug, err)
	}
	report := &LintReport{Bundle: b.Slug, OKFVersion: scan.Version, Source: LintSourceStored, LintReport: *rep}
	backlog := HygieneBacklog{EpisodesWaiting: waiting}
	if !oldest.IsZero() {
		at := oldest.UTC()
		backlog.OldestAt = &at
	}
	return report, &Hygiene{HygieneSummary: *okf.HygieneOf(b.Slug, rep, okf.FactsOf(scan.Concepts)), Backlog: backlog}, nil
}

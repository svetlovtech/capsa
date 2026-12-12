package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ReviewReason names why a concept is a candidate of a bundle's review.
type ReviewReason string

// The reasons of a review, and the word that asks for every one.
const (
	ReviewStale             ReviewReason = "stale"
	ReviewSharedTitle       ReviewReason = "shared_title"
	ReviewSupersededLoop    ReviewReason = "superseded_loop"
	ReviewLinksToDeprecated ReviewReason = "links_to_deprecated"
	ReviewIsland            ReviewReason = "island"
	ReviewDanglingLink      ReviewReason = "dangling_link"

	// ReviewAll asks for the candidates of every reason.
	ReviewAll = "all"
)

// reviewRuleLoop is the linter's rule of a supersession loop (OKF-W024): its finding stands on a deprecated
// concept alone.
const reviewRuleLoop = "OKF-W024"

// reviewRule is one reason of a review with the rule of the linter whose finding makes a candidate.
type reviewRule struct {
	reason ReviewReason
	rule   string
}

// reviewReasons are the reasons of a review in their order: the rare and the grave first, the numerous last
// (docs/mcp.md). A candidate is placed by the first of them it carries, and its reasons follow in this order.
// A Task that depends on a deprecated one is none of them: its finding is CAPSA-W003's, and nothing but the
// message tells it from the rule's two other cases.
var reviewReasons = []reviewRule{
	{ReviewStale, "OKF-I005"},
	{ReviewSharedTitle, "CAPSA-I017"},
	{ReviewSupersededLoop, reviewRuleLoop},
	{ReviewLinksToDeprecated, "OKF-I015"},
	{ReviewIsland, "CAPSA-I015"},
	{ReviewDanglingLink, "OKF-I007"},
}

// ErrUnknownReview refuses a review that names no reason of reviewReasons and is not all.
var ErrUnknownReview = errors.New("unknown review")

// KnownReview tells whether review names a reason of a review, or all.
func KnownReview(review string) bool {
	return review == ReviewAll || reviewReasonOf(review) != nil
}

// reviewReasonOf is the reason review names; nil for all, and for a name that is none.
func reviewReasonOf(review string) *reviewRule {
	if i := slices.IndexFunc(reviewReasons, func(r reviewRule) bool { return string(r.reason) == review }); i >= 0 {
		return &reviewReasons[i]
	}
	return nil
}

// ReviewFigure is what a finding carries as numbers: identifiers and figures alone leave the service.
type ReviewFigure struct {
	// AgeDays is the days since the concept's last write: a number to sort and compare by, never a verdict —
	// no period and no threshold stands behind it (docs/design.md).
	AgeDays int `json:"age_days"`
	// Findings is how many findings of the rule the concept carries, said from two on.
	Findings int `json:"findings,omitempty"`
}

// ReviewFinding is one reason a candidate carries: the rule of the linter and its figures.
type ReviewFinding struct {
	Rule    string       `json:"rule"`
	Figures ReviewFigure `json:"figures"`
}

// ReviewCandidate is one concept of a review: identifiers and figures — no title, no description, no line
// of a body.
type ReviewCandidate struct {
	Path    string          `json:"path"`
	Type    string          `json:"type"`
	Status  string          `json:"status"`
	Version int             `json:"version"`
	Reasons []ReviewFinding `json:"reasons"`
}

// Review is a bundle's review: its candidates ranked by the first reason's place in reviewReasons, then by
// path; Total is how many the review asked for; ByReason counts the candidates a reason, of the bundle — a
// candidate with two reasons is counted under both, whatever the review asked for.
type Review struct {
	Total      int                  `json:"total"`
	ByReason   map[ReviewReason]int `json:"by_reason"`
	Candidates []ReviewCandidate    `json:"candidates"`
}

// ReviewHygiene answers the hygiene and the review of a stored bundle from one lint — the one Hygiene
// makes — and one read of each candidate after it (reviewRows). review names a reason of the review,
// or all: the candidates are then those that carry it, in the order of all. A bundle the token may not
// read answers ErrNoBundle, like an unknown one. Nothing is written.
func (s *Service) ReviewHygiene(ctx context.Context, tok *store.Token, slug, review string) (*Hygiene, *Review, error) {
	if !KnownReview(review) {
		return nil, nil, fmt.Errorf("%w: %q", ErrUnknownReview, review)
	}
	b, scan, report, err := s.lintStored(ctx, tok, slug)
	if err != nil {
		return nil, nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, err
	}
	rows, err := reviewRows(ctx, repo, b, &report.LintReport, scan.Concepts)
	if err != nil {
		return nil, nil, fmt.Errorf("review bundle %s: %w", slug, err)
	}
	h := &Hygiene{HygieneSummary: *okf.HygieneOf(b.Slug, &report.LintReport, okf.FactsOf(scan.Concepts))}
	return h, reviewOf(&report.LintReport, scan.Concepts, rows, review, s.now()), nil
}

// reviewRows reads the row of every candidate — its version and its last write — in one read with
// its content, after the lint. The lint read the bundle's files and a listing answers their versions
// in another: between the two a write can repair a concept, and a finding of the version before would
// stand labelled with the version after. A candidate's row is the concept as it stands when it is
// read again. One whose content is no longer the one that was linted moved after the lint and is left
// out of this page — the next review, after the write, answers it; one that is gone is none.
func reviewRows(ctx context.Context, repo store.Store, b *store.Bundle, rep *okf.LintReport, concepts []*okf.Concept) ([]store.ConceptSummary, error) {
	found := make(map[string]bool)
	for _, f := range rep.Findings {
		if ReviewPlace(f.Rule) >= 0 {
			found[strings.TrimSuffix(f.Path, ".md")] = true
		}
	}
	rows := make([]store.ConceptSummary, 0, len(found))
	for _, c := range concepts {
		if !found[c.ID] {
			continue
		}
		cur, err := repo.GetConceptOf(ctx, b, c.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			continue
		case err != nil:
			return nil, fmt.Errorf("read candidate %s: %w", c.ID, err)
		}
		// The linter's file is the stored one without its byte order mark (okf.ParseConcept).
		if strings.TrimPrefix(cur.Content, "\ufeff") != c.Content {
			continue
		}
		rows = append(rows, store.ConceptSummary{Path: c.ID, Type: c.Type, Status: c.Status, Version: cur.Version, UpdatedAt: cur.UpdatedAt})
	}
	return rows, nil
}

// reviewOf ranks the candidates of a lint report. concepts are the bundle's as the read that was linted
// parsed them, and rows the candidates' as reviewRows read them. A concept is a candidate when it carries
// a finding of a reason's rule (carriesReason) and its row stands. review names one reason, or all.
func reviewOf(rep *okf.LintReport, concepts []*okf.Concept, rows []store.ConceptSummary, review string, now time.Time) *Review {
	byID := make(map[string]*okf.Concept, len(concepts))
	for _, c := range concepts {
		byID[c.ID] = c
	}
	listed := make(map[string]store.ConceptSummary, len(rows))
	for i := range rows {
		listed[rows[i].Path] = rows[i]
	}
	var (
		carries = map[string]*ReviewCandidate{}
		order   []*ReviewCandidate // by the first reason's place, then by path
	)
	// A reason at a time, and under it the report's order: the candidates come out by their first
	// reason's place.
	for _, r := range reviewReasons {
		for _, f := range rep.Findings {
			if f.Rule != r.rule {
				continue
			}
			c := byID[strings.TrimSuffix(f.Path, ".md")]
			if c == nil || !carriesReason(c, r.rule) {
				continue
			}
			row, ok := listed[c.ID]
			if !ok {
				continue
			}
			cand := carries[c.ID]
			if cand == nil {
				cand = &ReviewCandidate{Path: c.ID, Type: c.Type, Status: c.Status, Version: row.Version}
				carries[c.ID] = cand
				order = append(order, cand)
			}
			if n := len(cand.Reasons); n > 0 && cand.Reasons[n-1].Rule == r.rule {
				cand.Reasons[n-1].Figures.Findings = max(cand.Reasons[n-1].Figures.Findings, 1) + 1 // said from two on
			} else {
				cand.Reasons = append(cand.Reasons, ReviewFinding{Rule: r.rule, Figures: ReviewFigure{AgeDays: ageDays(row.UpdatedAt, now)}})
			}
		}
	}
	// Ranked by the path as it is returned. The report's order is by the stored file — `notes/a-b.md`
	// before `notes/a.md` — and a page's cursor compares the returned paths, where `notes/a` comes
	// first: in the report's order the page after `notes/a-b` would skip `notes/a`.
	slices.SortStableFunc(order, func(a, b *ReviewCandidate) int {
		if c := cmp.Compare(ReviewPlace(a.Reasons[0].Rule), ReviewPlace(b.Reasons[0].Rule)); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	rev := &Review{ByReason: map[ReviewReason]int{}, Candidates: []ReviewCandidate{}}
	for _, r := range reviewReasons {
		rev.ByReason[r.reason] = 0
	}
	for _, cand := range order {
		for _, f := range cand.Reasons {
			rev.ByReason[reviewReasons[ReviewPlace(f.Rule)].reason]++
		}
	}
	wanted := reviewReasonOf(review)
	for _, cand := range order {
		if wanted == nil || carriesRule(cand, wanted.rule) {
			rev.Candidates = append(rev.Candidates, *cand)
		}
	}
	rev.Total = len(rev.Candidates)
	return rev
}

// carriesReason tells whether a finding of the rule makes a candidate of the concept: the concept is not
// deprecated — a Task is one by its rule, its status being its lifecycle — or the rule is OKF-W024, the one
// that only a deprecated concept carries. A deprecated concept's other findings are history's, and no
// candidate's.
func carriesReason(c *okf.Concept, rule string) bool {
	return c.Status != okf.StatusDeprecated || rule == reviewRuleLoop
}

// carriesRule tells whether the candidate carries the rule's reason.
func carriesRule(c *ReviewCandidate, rule string) bool {
	return slices.ContainsFunc(c.Reasons, func(f ReviewFinding) bool { return f.Rule == rule })
}

// ReviewNames is the name of every reason of a review, in their order: the catalog's schema names them.
func ReviewNames() []string {
	names := make([]string, len(reviewReasons))
	for i, r := range reviewReasons {
		names[i] = string(r.reason)
	}
	return names
}

// ReviewPlace is a reason's rule's place in reviewReasons: 0 for the first; -1 for a rule that is none.
// A page of a review is placed by it and by the path — a ranked list is not ordered by the path alone.
func ReviewPlace(rule string) int {
	return slices.IndexFunc(reviewReasons, func(r reviewRule) bool { return r.rule == rule })
}

// ageDays is the whole days between a concept's last write and now; a stamp ahead of the clock is no age.
func ageDays(last, now time.Time) int {
	return max(int(now.Sub(last).Hours()/24), 0)
}

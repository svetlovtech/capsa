package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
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

	// ReviewSourceChanged is the review's seventh reason: a current note whose source of the same base — a link, a
	// source or a resource — was written after the note's last write. No rule of the linter makes it: it is read
	// from the links, the versions and the marks the store holds. It stands outside reviewReasons — memory_health
	// answers the six — and a page of the review places it after them, the numerous last.
	ReviewSourceChanged ReviewReason = "source_changed"

	// ReviewAll asks for the candidates of every reason.
	ReviewAll = "all"
)

// ReviewPageMax is the most candidates a page of the review answers; the lists of the reason source_changed.
const (
	ReviewPageMax = 100

	// ReviewOpen is the list of the candidates a base still asks about; ReviewReviewed, of the reason
	// source_changed alone, its reviewed — the marks that still stand for the revisions their notes are in.
	ReviewOpen     = ""
	ReviewReviewed = "reviewed"
)

// ErrInvalidReview refuses a page whose limit is outside 1 to ReviewPageMax, a list asked of another reason than
// source_changed, and a mark that is not one.
var ErrInvalidReview = errors.New("capsa: invalid review request")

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
// It is memory_health's shape, and it changes in nothing: a page of the review has its own types
// below, so the tool's output schema stands as it was.
type ReviewFigure struct {
	// AgeDays is the days since the concept's last write: a number to sort and compare by, never a verdict —
	// no period and no threshold stands behind it (docs/design.md).
	AgeDays int `json:"age_days"`
	// Findings is how many findings of the rule the concept carries, said from two on.
	Findings int `json:"findings,omitempty"`
}

// ReviewFinding is one reason a candidate carries: the rule of the linter, its name, and its figures.
type ReviewFinding struct {
	Rule string `json:"rule"`
	// Name is the rule's name in the linter's registry — broken-link, concept-island: the word that tells a
	// rule from another of a like id (OKF-I015 and CAPSA-I015 are two), for a reader that has no table of the
	// rules. Absent for the reason that no rule of the linter makes.
	Name    string       `json:"name,omitempty"`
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

// Review is a bundle's review as memory_health answers it: its candidates ranked by the first reason's place
// in reviewReasons, then by path; Total is how many the review asked for; ByReason counts the candidates a
// reason, of the bundle — a candidate with two reasons is counted under both, whatever the review asked for.
type Review struct {
	Total      int                  `json:"total"`
	ByReason   map[ReviewReason]int `json:"by_reason"`
	Candidates []ReviewCandidate    `json:"candidates"`
}

// ReviewPageFigure is a finding's figures on a page of the review: the six's as memory_health answers
// them, and the seventh's own — how many of the note's sources changed, the days since the oldest of those
// writes, whether the link history is certain, and the sources as they stand.
type ReviewPageFigure struct {
	ReviewFigure
	// SourcesChanged is how many of the note's sources were written after it: the reason source_changed alone.
	SourcesChanged int `json:"sources_changed,omitempty"`
	// OldestChangeDays is the whole days since the oldest of those writes.
	OldestChangeDays int `json:"oldest_change_days,omitempty"`
	// Certain says the versions reach the note's version below the one that stands, and that version already
	// linked to a source that changed — the note was written against the old rule. False is a link history
	// incomplete: no version below the one that stands, or a link newer than it. Nil for the six.
	Certain *bool `json:"certain,omitempty"`
	// Sources are the sources that changed, each its path and version as it stands, and Digest is
	// store.ReviewDigest of them: what the mark of this candidate carries back, in place of the list.
	Sources []store.ReviewSource `json:"sources,omitempty"`
	Digest  string               `json:"digest,omitempty"`
}

// ReviewPageFinding is one reason a candidate of a page carries: the rule, or the seventh's key, its name, and
// its figures.
type ReviewPageFinding struct {
	Rule    string           `json:"rule"`
	Name    string           `json:"name,omitempty"`
	Figures ReviewPageFigure `json:"figures"`
}

// ReviewPageCandidate is one concept of a page of the review: identifiers and figures, as ReviewCandidate,
// and — on the reviewed list of the reason source_changed — the reviewer's mark; absent on a candidate a
// base still asks about.
type ReviewPageCandidate struct {
	Path     string              `json:"path"`
	Type     string              `json:"type"`
	Status   string              `json:"status"`
	Version  int                 `json:"version"`
	Reasons  []ReviewPageFinding `json:"reasons"`
	Mark     string              `json:"mark,omitempty"`
	MarkedBy string              `json:"marked_by,omitempty"`
	MarkedAt *time.Time          `json:"marked_at,omitempty"`
}

// ReviewPageOut is one page of the review of the seven reasons: the shape of Review, with the candidates of
// the page — the seventh's among them, where Review is memory_health's and answers the six alone.
type ReviewPageOut struct {
	Total      int                   `json:"total"`
	ByReason   map[ReviewReason]int  `json:"by_reason"`
	Candidates []ReviewPageCandidate `json:"candidates"`
}

// pageCandidate is a candidate of the six as a page answers it.
func pageCandidate(c *ReviewCandidate) ReviewPageCandidate {
	out := ReviewPageCandidate{Path: c.Path, Type: c.Type, Status: c.Status, Version: c.Version}
	for _, f := range c.Reasons {
		out.Reasons = append(out.Reasons, ReviewPageFinding{Rule: f.Rule, Name: f.Name, Figures: ReviewPageFigure{ReviewFigure: f.Figures}})
	}
	return out
}

// ReviewHygiene answers the hygiene and the review of a stored bundle from one lint — the one Hygiene
// answers, made once between two of the bundle's writes — and the versions that listing answered with the
// content it linted. review names a reason of the review, or all: the candidates are then those that
// carry it, in the order of all. A bundle the token may not read answers ErrNoBundle, like an unknown
// one. Nothing is written.
func (s *Service) ReviewHygiene(ctx context.Context, tok *store.Token, slug, review string) (*Hygiene, *Review, error) {
	if !KnownReview(review) {
		return nil, nil, fmt.Errorf("%w: %q", ErrUnknownReview, review)
	}
	snap, err := s.lintSnapshotOf(ctx, tok, slug)
	if err != nil {
		return nil, nil, err
	}
	return snap.lintHygiene(), reviewOf(&snap.report.LintReport, snap.concepts, snap.rows, review, s.now()), nil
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
				cand.Reasons = append(cand.Reasons, ReviewFinding{Rule: r.rule, Name: ruleName(r.rule), Figures: ReviewFigure{AgeDays: ageDays(row.UpdatedAt, now)}})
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

// ruleName is a rule's name in the linter's registry; "" for an id the registry does not hold.
func ruleName(rule string) string {
	if r, ok := okf.RuleByID(rule); ok {
		return r.Name
	}
	return ""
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

// ReviewPlace is a reason's rule's place in reviewReasons: 0 for the first; -1 for a rule that is none.
// A page of a review is placed by it and by the path — a ranked list is not ordered by the path alone.
func ReviewPlace(rule string) int {
	return slices.IndexFunc(reviewReasons, func(r reviewRule) bool { return r.rule == rule })
}

// ageDays is the whole days between a concept's last write and now; a stamp ahead of the clock is no age.
func ageDays(last, now time.Time) int {
	return max(int(now.Sub(last).Hours()/24), 0)
}

// sourceChangedPlace is the place of the seventh reason in the order of a page: after the six.
var sourceChangedPlace = len(reviewReasons)

// ReviewAfter is where a page of the review opens: behind the candidate at Place — a reason's place in the
// order of a page — whose path is After.
type ReviewAfter struct {
	Place int    `json:"place"`
	After string `json:"after"`
}

// ReviewPlaceOf is a reason's rule's place in the order of a page of the review: the six by ReviewPlace, the
// seventh after them; -1 for a rule that is none.
func ReviewPlaceOf(rule string) int {
	if rule == string(ReviewSourceChanged) {
		return sourceChangedPlace
	}
	return ReviewPlace(rule)
}

// ReviewPage answers one page of a stored bundle's review behind at — nil from the first — of at most limit
// candidates, and where the page that follows opens, nil when none does. review names one reason of the seven,
// or all: the six as ReviewHygiene ranks them, and source_changed after them by path — in all, nothing
// interleaves. Total and ByReason are the bundle's, of the seven reasons, whatever the review asked for; in all
// a note that is a candidate of the six and of the seventh stands in both lists, and Total counts it twice.
// list names the list of source_changed alone: the candidates the base still asks about (the default), or its
// reviewed — the marks that still stand, each with its mark — until a source is written after the note or a
// changed source is deleted; its Total is how many marks stand. A bundle the token may not read answers
// ErrNoBundle, like an unknown one.
// Nothing is written.
func (s *Service) ReviewPage(ctx context.Context, tok *store.Token, slug, review, list string, at *ReviewAfter, limit int) (*ReviewPageOut, *ReviewAfter, error) {
	if !KnownReview(review) && review != string(ReviewSourceChanged) {
		return nil, nil, fmt.Errorf("%w: %q", ErrUnknownReview, review)
	}
	if limit < 1 || limit > ReviewPageMax {
		return nil, nil, fmt.Errorf("%w: limit must be from 1 to %d", ErrInvalidReview, ReviewPageMax)
	}
	if list != ReviewOpen && (list != ReviewReviewed || review != string(ReviewSourceChanged)) {
		return nil, nil, fmt.Errorf("%w: the reviewed list is of the reason %s alone", ErrInvalidReview, ReviewSourceChanged)
	}
	// A bundle that left its slug while its files were listed has no page: its lint was another's. The page is
	// read again under the bundle that stands; after lintReads the bundle is answered as unknown.
	for range lintReads {
		rev, next, err := s.reviewPageOnce(ctx, tok, slug, review, list, at, limit)
		if !errors.Is(err, errBundleLeft) {
			return rev, next, err
		}
	}
	return nil, nil, errBundleLeft
}

// reviewPageOnce is one reading of a page. The base is resolved once, and admitted once: the six's part of the page
// and the seventh's read the same bundle, whatever is made under its slug while the page is read — until the
// lint finds that the bundle left it, and answers errBundleLeft.
func (s *Service) reviewPageOnce(ctx context.Context, tok *store.Token, slug, review, list string, at *ReviewAfter, limit int) (*ReviewPageOut, *ReviewAfter, error) {
	now := s.now()
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, nil, err
	}
	snap, err := s.lintSnapshotBase(ctx, b)
	if err != nil {
		return nil, nil, err
	}
	six := reviewOf(&snap.report.LintReport, snap.concepts, snap.rows, review, now)
	// Candidates is an empty slice: a page with no candidate answers `[]`, as the six's page always did, never
	// `null`.
	rev := &ReviewPageOut{ByReason: map[ReviewReason]int{}, Candidates: []ReviewPageCandidate{}}
	for i := range reviewReasons {
		rev.ByReason[reviewReasons[i].reason] = six.ByReason[reviewReasons[i].reason]
	}
	var next *ReviewAfter
	if review != string(ReviewSourceChanged) {
		rev.Total = six.Total
		rows, more := pageOfSix(six, at, limit)
		for i := range rows {
			rev.Candidates = append(rev.Candidates, pageCandidate(&rows[i]))
		}
		if more {
			next = &ReviewAfter{Place: ReviewPlace(rows[len(rows)-1].Reasons[0].Rule), After: rows[len(rows)-1].Path}
		}
		limit -= len(rows) // the room the seventh has on this page
	}
	// The seventh is read for its count whatever the review asked for; its rows are a page's on source_changed
	// and on all alone.
	wanted := review == ReviewAll || review == string(ReviewSourceChanged)
	if !wanted {
		limit = 0
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, err
	}
	var after string
	if at != nil && at.Place >= sourceChangedPlace {
		after = at.After
	}
	read := repo.ReviewSourceChanged
	if list == ReviewReviewed {
		read = repo.ReviewMarkedStanding
	}
	// A row more than the page has room for says that more follow; both counts are read with them, of the base.
	page, counts, err := read(ctx, b.ID, after, limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("review bundle %s: %w", slug, err)
	}
	rev.ByReason[ReviewSourceChanged] = counts.Open
	switch {
	case list == ReviewReviewed:
		rev.Total = counts.Standing
	case review == string(ReviewSourceChanged):
		rev.Total = counts.Open
	case review == ReviewAll:
		rev.Total += counts.Open
	}
	if wanted && len(page) > limit {
		switch {
		case next != nil:
			// The six have more: the page that follows opens behind their last candidate.
		case limit > 0:
			next = &ReviewAfter{Place: sourceChangedPlace, After: page[limit-1].Path}
		default:
			// The six filled the page and have no more: the page that follows opens behind their last candidate,
			// and the seventh's rows come from the first.
			last := rev.Candidates[len(rev.Candidates)-1]
			next = &ReviewAfter{Place: ReviewPlace(last.Reasons[0].Rule), After: last.Path}
		}
		page = page[:limit]
	} else {
		page = page[:min(len(page), limit)]
	}
	for i := range page {
		rev.Candidates = append(rev.Candidates, sourceChangedCandidate(&page[i], now))
	}
	return rev, next, nil
}

// pageOfSix is the part of a page the six reasons fill behind at: at most limit candidates of their order, and
// whether more of them follow. A candidate stands at the place of its first reason and by its path.
func pageOfSix(rev *Review, at *ReviewAfter, limit int) ([]ReviewCandidate, bool) {
	rows := make([]ReviewCandidate, 0, min(limit, len(rev.Candidates)))
	for i := range rev.Candidates {
		c := rev.Candidates[i]
		place := ReviewPlace(c.Reasons[0].Rule)
		if at != nil && (place < at.Place || (place == at.Place && c.Path <= at.After)) {
			continue
		}
		if len(rows) == limit {
			return rows, true
		}
		rows = append(rows, c)
	}
	return rows, false
}

// sourceChangedCandidate is one candidate of the reason source_changed as the review answers it: the note as it
// stands, its sources that changed and their figures, and its mark where the row is of the reviewed.
func sourceChangedCandidate(c *store.ReviewSourceChange, now time.Time) ReviewPageCandidate {
	certain := priorLinked(c)
	cand := ReviewPageCandidate{Path: c.Path, Type: c.Type, Status: c.Status, Version: c.Version,
		Reasons: []ReviewPageFinding{{Rule: string(ReviewSourceChanged), Figures: ReviewPageFigure{
			ReviewFigure: ReviewFigure{AgeDays: ageDays(c.UpdatedAt, now)}, SourcesChanged: len(c.Sources), OldestChangeDays: ageDays(c.OldestChangeAt, now),
			Certain: &certain, Sources: c.Sources, Digest: c.Digest,
		}}}}
	if c.Mark != "" {
		cand.Mark, cand.MarkedBy, cand.MarkedAt = c.Mark, c.MarkedBy, &c.MarkedAt
	}
	return cand
}

// priorLinked tells whether the note's version below the one that stands — the one the store read, the newest an
// import did not write — already linked to a source that has changed since. It is the figure certain: the note
// was written against the old rule. False when the versions reach no such version, when it is not read as a
// concept, or when its link is younger: nothing is inferred from a title or a body. The links are that
// revision's own, read from its text: an edge the manifest maps from a field today is none of them, for no
// mapping of a revision is kept, and that version was not written under today's.
func priorLinked(c *store.ReviewSourceChange) bool {
	if c.PriorVersion < 1 || c.PriorContent == "" {
		return false
	}
	prior, err := okf.ParseConcept(c.Path, path.Dir(c.Path), []byte(c.PriorContent))
	if err != nil {
		return false
	}
	changed := make(map[string]bool, len(c.Sources))
	for _, src := range c.Sources {
		changed[src.Path] = true
	}
	for _, l := range linkInputs(prior, okf.Manifest{}) { // no mapping of the manifest: the revision's own links
		if changed[l.Path] && slices.Contains(reviewEdgeKinds, l.Kind) {
			return true
		}
	}
	return false
}

// reviewEdgeKinds are the links the reason reads: the three edges the store joins a note's sources by.
var reviewEdgeKinds = []string{okf.EdgeLink, okf.EdgeSource, okf.EdgeResource}

// ReviewMarkRequest is a reviewer's mark as a route takes it: the note's path and version, the digest of its
// changed sources as the candidate's answer carried it, and the word — confirmed, or dismissed; absent is
// confirmed. The sources are not sent: a note's links are bounded by nothing, and the store reads them again.
type ReviewMarkRequest struct {
	Path    string `json:"path"`
	Version int    `json:"version"`
	Mark    string `json:"mark"`
	Digest  string `json:"digest"`
}

// reviewDigestLen is a digest's length in hexadecimal characters (store.ReviewDigest: SHA-256).
const reviewDigestLen = 64

// MarkReview leaves a reviewer's mark on one candidate of the reason source_changed of a stored bundle, for the
// revisions the request names alone: the note's version and the digest of its changed sources as it stands. The
// same revisions keep the candidate out of the open list and in the reviewed; a source written after the note
// stands it again, and the note written takes it out of the review. No concept is written: a mark changes no
// knowledge, and its audit row is written with it. The admin scope alone — a token without it is refused before anything is read — and a bundle the
// token may not read answers ErrNoBundle, like an unknown one; a read-only bundle is refused like any write.
func (s *Service) MarkReview(ctx context.Context, tok *store.Token, slug string, in ReviewMarkRequest) error {
	if err := reviewAdmin(tok); err != nil {
		return err
	}
	// The base is found and the token's right to it is checked before the mark is read: a bundle the token may
	// not read answers as an unknown one, whatever the request names.
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return err
	}
	if err := visible(tok, b); err != nil {
		return err
	}
	if err := writable(b); err != nil {
		return err
	}
	word := in.Mark
	if word == "" {
		word = store.ReviewMarkConfirmed
	}
	switch {
	case ValidatePath(in.Path) != nil, in.Version < 1:
		return fmt.Errorf("%w: a mark names a concept's path and its version, 1 or more", ErrInvalidReview)
	case word != store.ReviewMarkConfirmed && word != store.ReviewMarkDismissed:
		return fmt.Errorf("%w: a mark is %s or %s", ErrInvalidReview, store.ReviewMarkConfirmed, store.ReviewMarkDismissed)
	case !validReviewDigest(in.Digest):
		return fmt.Errorf("%w: a mark carries the candidate's digest, %d hexadecimal characters", ErrInvalidReview, reviewDigestLen)
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return err
	}
	m := &store.ReviewMark{BundleID: b.ID, Path: in.Path, Version: in.Version, Mark: word, Digest: in.Digest, MarkedBy: tok.Name, MarkedAt: s.now()}
	audit := store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: store.ActionReviewSeen}
	leave := func(_ context.Context, repo store.Store) error {
		return wrap("review mark", repo.SetReviewMark(ctx, m, audit))
	}
	err = leave(ctx, repo)
	if errors.Is(err, store.ErrMoved) {
		_, err = onMoved(ctx, s, b, func(ctx context.Context, _ *store.Bundle, repo store.Store) (struct{}, error) {
			return struct{}{}, leave(ctx, repo)
		})
	}
	return err
}

// UnmarkReview clears the reviewer's mark on the note's path in a stored bundle, and writes its audit row. The
// scope, the bundle and its policy are MarkReview's, and the base is found before the path is read; a mark that
// stands in no row is store.ErrNotFound. A mark and its clearing that waited for a move of the base are made
// again in the database the registry names.
func (s *Service) UnmarkReview(ctx context.Context, tok *store.Token, slug, conceptPath string) error {
	if err := reviewAdmin(tok); err != nil {
		return err
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return err
	}
	if err := visible(tok, b); err != nil {
		return err
	}
	if err := writable(b); err != nil {
		return err
	}
	if conceptPath == "" {
		return fmt.Errorf("%w: path is required: the note's path", ErrInvalidReview)
	}
	if err := ValidatePath(conceptPath); err != nil {
		return fmt.Errorf("%w: a mark names a concept's path", ErrInvalidReview)
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return err
	}
	audit := store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: store.ActionReviewUnseen}
	erase := func(_ context.Context, repo store.Store) error {
		return wrap("review unmark", repo.ClearReviewMark(ctx, b.ID, conceptPath, audit))
	}
	err = erase(ctx, repo)
	if errors.Is(err, store.ErrMoved) {
		_, err = onMoved(ctx, s, b, func(ctx context.Context, _ *store.Bundle, repo store.Store) (struct{}, error) {
			return struct{}{}, erase(ctx, repo)
		})
	}
	return err
}

// validReviewDigest tells whether s is a digest as the review answers one: reviewDigestLen hexadecimal
// characters.
func validReviewDigest(s string) bool {
	if len(s) != reviewDigestLen {
		return false
	}
	for _, c := range []byte(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// reviewAdmin is the review's mark: the admin scope alone.
func reviewAdmin(tok *store.Token) error {
	if tok.HasScope(store.ScopeAdmin) {
		return nil
	}
	return &policyError{
		reason: fmt.Sprintf("this token (%s) has no %q scope", tok.Name, store.ScopeAdmin),
		cause:  ErrForbidden,
	}
}

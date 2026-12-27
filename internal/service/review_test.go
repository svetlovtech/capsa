package service

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// reviewFiles is the bundle a review is read on, in path order: every reason at least once, and what is no
// candidate — a deprecated concept's other findings, a Task whose dependency is deprecated.
var reviewFiles = []struct{ path, content string }{
	// Stale and linked: a candidate by stale alone.
	{"services/joy.md", "---\ntype: Service\ntitle: The joy of the service\ndescription: What it feels like\nstale_after: 2020-01-01\n---\n# joy\n\nSee [bridge](chat.md).\n"},
	// Links to a deprecated concept that is in no loop.
	{"services/chat.md", "---\ntype: Service\ntitle: The bridge\ndescription: How they talk\n---\n# chat\n\nSee [retired](../old/retired.md) and [joy](joy.md).\n"},
	// Deprecated, with a successor and a dangling link: history, and no candidate.
	{"old/retired.md", "---\ntype: Service\ntitle: Retired quietly\ndescription: Was here once\nstatus: deprecated\nsuperseded_by: /services/chat.md\n---\n# retired\n\nSee [gone](gone.md).\n"},
	// A loop: two deprecated concepts, each the other's successor.
	{"old/first.md", "---\ntype: Note\ntitle: First turn\ndescription: Half a loop\nstatus: deprecated\nsuperseded_by: /old/second.md\n---\n# first\n"},
	{"old/second.md", "---\ntype: Note\ntitle: Second turn\ndescription: The other half\nstatus: deprecated\nsuperseded_by: /old/first.md\n---\n# second\n"},
	// Two islands that share a title.
	{"run/notes.md", "---\ntype: How-to\ntitle: Field notes\ndescription: Taken alone\n---\n# notes\n"},
	{"run/other-notes.md", "---\ntype: How-to\ntitle: field notes\ndescription: Taken alone too\n---\n# other\n"},
	// Two dangling links, and one link that resolves: no island.
	{"run/deploy.md", "---\ntype: How-to\ntitle: Deploy\ndescription: How to\n---\n# deploy\n\nSee [gone](gone.md), [missing](missing.md) and [joy](../services/joy.md).\n"},
	// A stale Task is a candidate by its rule; a Task that depends on a deprecated one is none — its finding
	// is CAPSA-W003's, and nothing but the message tells its cases apart.
	{"tasks/stale.md", "---\ntype: Task\ntitle: An old task\ndescription: Never closed\nstatus: open\nstale_after: 2020-01-01\n---\n# stale\n"},
	{"tasks/blocked.md", "---\ntype: Task\ntitle: A blocked task\ndescription: Waits for ever\nstatus: open\nx-capsa-depends-on: /tasks/retired.md\n---\n# blocked\n"},
	{"tasks/retired.md", "---\ntype: Task\ntitle: A retired task\ndescription: Gone\nstatus: deprecated\n---\n# retired\n"},
	// An island alone.
	{"notes/orphan.md", "---\ntype: Note\ntitle: An orphan\ndescription: Linked by nobody\n---\n# Orphan\n\nAlone in the dark.\n"},
}

// reviewSecrets are what a review must never carry: titles, descriptions, the words of a body, a finding's message.
var reviewSecrets = []string{
	"The joy of the service", "What it feels like", "The bridge", "How they talk", "Retired quietly", "Was here once",
	"First turn", "Second turn", "Taken alone", "Deploy", "Never closed", "Alone in the dark", "an island", "is not in the bundle",
}

// reviewNow is the clock a review's ages are read against.
var reviewNow = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

// reviewLitter lints reviewFiles as the service's read would and lists its concepts: every file written
// daysAgo days before reviewNow, at the version its place gives.
func reviewLitter(t *testing.T, daysAgo int) (*okf.LintReport, []*okf.Concept, []store.ConceptSummary) {
	t.Helper()
	b := &okf.Bundle{}
	for _, f := range reviewFiles {
		c, err := okf.ParseConcept(strings.TrimSuffix(f.path, ".md"), path.Dir(f.path), []byte(f.content))
		require.NoError(t, err, f.path)
		b.Concepts = append(b.Concepts, c)
	}
	rep, err := okf.LintBundle(b, okf.LintOptions{})
	require.NoError(t, err)
	rows := make([]store.ConceptSummary, len(reviewFiles))
	for i, f := range reviewFiles {
		rows[i] = store.ConceptSummary{Path: strings.TrimSuffix(f.path, ".md"), Status: "stable", Version: i + 1,
			UpdatedAt: reviewNow.AddDate(0, 0, -daysAgo)}
	}
	return rep, b.Concepts, rows
}

// The reasons of a review are a named order: the rare and the grave first, the numerous last.
func TestReviewReasonsAreOrdered(t *testing.T) {
	got := make([]ReviewReason, len(reviewReasons))
	for i, r := range reviewReasons {
		got[i] = r.reason
	}
	assert.Equal(t, []ReviewReason{"stale", "shared_title", "superseded_loop", "links_to_deprecated", "island", "dangling_link"}, got)
	assert.Equal(t, []string{"OKF-I005", "CAPSA-I017", "OKF-W024", "OKF-I015", "CAPSA-I015", "OKF-I007"},
		[]string{reviewReasons[0].rule, reviewReasons[1].rule, reviewReasons[2].rule, reviewReasons[3].rule, reviewReasons[4].rule, reviewReasons[5].rule},
		"each reason is the linter's rule")
	assert.False(t, knownReview(""), "no review is not all")
	assert.False(t, knownReview("near"), "a reason not built is refused")
	assert.True(t, knownReview(ReviewAll))
	assert.True(t, knownReview("dangling_link"))
}

// A review is a list and never a verdict: the candidates ranked by the first reason's place and then by
// path, each with the rule and the figures — and identifiers alone leave the service.
func TestReviewRanksTheCandidatesByReason(t *testing.T) {
	rep, concepts, rows := reviewLitter(t, 10)
	rev := reviewOf(rep, concepts, rows, ReviewAll, reviewNow)

	paths := func(rev *Review) []string {
		out := make([]string, len(rev.Candidates))
		for i, c := range rev.Candidates {
			out[i] = c.Path
		}
		return out
	}
	assert.Equal(t, []string{
		"services/joy", "tasks/stale", // stale
		"run/notes", "run/other-notes", // a shared title, though islands too
		"old/first", "old/second", // the loop, on its deprecated concepts alone
		"services/chat", // a link to the deprecated
		"notes/orphan",  // an island
		"run/deploy",    // dangling links, the most numerous reason last
	}, paths(rev), "the rare and the grave first, the numerous last; a tie in path order")
	assert.Equal(t, 9, rev.Total)
	assert.Equal(t, map[ReviewReason]int{"stale": 2, "shared_title": 2, "superseded_loop": 2, "links_to_deprecated": 1, "island": 3, "dangling_link": 1},
		rev.ByReason, "a count a reason: a candidate with two reasons is under both")

	joy := rev.Candidates[0]
	assert.Equal(t, ReviewCandidate{Path: "services/joy", Type: "Service", Status: "stable", Version: 1,
		Reasons: []ReviewFinding{{Rule: "OKF-I005", Name: "stale", Figures: reviewFigure{AgeDays: 10}}}}, joy, "one finding: no count")
	notes := rev.Candidates[2]
	assert.Equal(t, []string{"CAPSA-I017", "CAPSA-I015"}, []string{notes.Reasons[0].Rule, notes.Reasons[1].Rule},
		"a candidate's reasons follow the order of the reasons")
	// The name beside the id tells two rules of one number apart, for a reader that has no table of the rules.
	assert.Equal(t, []string{"title-repeated", "concept-island"}, []string{notes.Reasons[0].Name, notes.Reasons[1].Name})
	var toDeprecated string
	for _, c := range rev.Candidates {
		for _, r := range c.Reasons {
			if r.Rule == "OKF-I015" {
				toDeprecated = r.Name
			}
		}
	}
	assert.Equal(t, "link-to-deprecated", toDeprecated, "OKF-I015, and not the island's CAPSA-I015")
	assert.Equal(t, "deprecated", rev.Candidates[4].Status, "a loop's candidates are its deprecated concepts")
	assert.Equal(t, "OKF-W024", rev.Candidates[4].Reasons[0].Rule)
	assert.Equal(t, "Task", rev.Candidates[1].Type, "a Task is a candidate by its rule")
	deploy := rev.Candidates[8]
	assert.Equal(t, ReviewFinding{Rule: "OKF-I007", Name: "broken-link", Figures: reviewFigure{AgeDays: 10, Findings: 2}}, deploy.Reasons[0], "a count on the concept, said from two on")

	// Nothing of a title, a description or a body is in the object.
	raw, err := json.Marshal(rev)
	require.NoError(t, err)
	for _, secret := range reviewSecrets {
		assert.NotContains(t, string(raw), secret)
	}
}

// A page's cursor compares the paths the review returns, so the candidates are ranked by them. The
// linter's own order is by the stored file — `notes/a-b.md` before `notes/a.md` — and in that order
// the page after `notes/a-b` would skip `notes/a`, with the bundle never changing.
func TestReviewRanksByThePathItReturns(t *testing.T) {
	b := &okf.Bundle{}
	for _, p := range []string{"notes/a", "notes/a-b"} {
		c, err := okf.ParseConcept(p, "notes", []byte("---\ntype: Note\ntitle: "+p+"\ndescription: Unlinked\n---\n# "+p+"\n"))
		require.NoError(t, err)
		b.Concepts = append(b.Concepts, c)
	}
	rep, err := okf.LintBundle(b, okf.LintOptions{})
	require.NoError(t, err)
	var stored []string
	for _, f := range rep.Findings {
		if f.Rule == "CAPSA-I015" {
			stored = append(stored, f.Path)
		}
	}
	require.Equal(t, []string{"notes/a-b.md", "notes/a.md"}, stored, "the premise: the linter's order is by the stored file")
	rows := []store.ConceptSummary{{Path: "notes/a", Version: 1}, {Path: "notes/a-b", Version: 1}}
	for _, review := range []string{ReviewAll, "island"} {
		rev := reviewOf(rep, b.Concepts, rows, review, reviewNow)
		got := make([]string, len(rev.Candidates))
		for i, c := range rev.Candidates {
			got[i] = c.Path
		}
		assert.Equal(t, []string{"notes/a", "notes/a-b"}, got, review+": ranked by the path as it is returned")
	}
}

// A review that names one reason keeps the candidates that carry it, in the order of all; the figures stay
// the bundle's.
func TestReviewNamesOneReason(t *testing.T) {
	rep, concepts, rows := reviewLitter(t, 10)
	all := reviewOf(rep, concepts, rows, ReviewAll, reviewNow)
	for _, tc := range []struct {
		review string
		want   []string
	}{
		{"island", []string{"run/notes", "run/other-notes", "notes/orphan"}},
		{"stale", []string{"services/joy", "tasks/stale"}},
		{"dangling_link", []string{"run/deploy"}},
		{"shared_title", []string{"run/notes", "run/other-notes"}},
		{"superseded_loop", []string{"old/first", "old/second"}},
		{"links_to_deprecated", []string{"services/chat"}},
	} {
		rev := reviewOf(rep, concepts, rows, tc.review, reviewNow)
		got := make([]string, len(rev.Candidates))
		for i, c := range rev.Candidates {
			got[i] = c.Path
		}
		assert.Equal(t, tc.want, got, tc.review)
		assert.Equal(t, len(tc.want), rev.Total, tc.review)
		assert.Equal(t, all.ByReason, rev.ByReason, tc.review+": a count of the bundle, not of the page")
		for _, c := range all.Candidates {
			if c.Path == got[0] {
				assert.Equal(t, c.Reasons, rev.Candidates[0].Reasons, tc.review+": a candidate keeps every reason it carries")
			}
		}
	}
}

// A deprecated concept is no candidate by the rules a live one carries, a Task that depends on a deprecated
// one is none, and a concept the listing no longer holds went between the reads.
func TestReviewLeavesOutWhatIsNoCandidate(t *testing.T) {
	rep, concepts, rows := reviewLitter(t, 10)
	rev := reviewOf(rep, concepts, rows, "dangling_link", reviewNow)
	for _, c := range rev.Candidates {
		assert.NotEqual(t, "old/retired", c.Path, "a deprecated concept's dangling link is history's")
		assert.NotEqual(t, "tasks/blocked", c.Path, "CAPSA-W003 is none of the reasons")
	}
	var kept []store.ConceptSummary
	for _, r := range rows {
		if r.Path != "notes/orphan" {
			kept = append(kept, r)
		}
	}
	gone := reviewOf(rep, concepts, kept, ReviewAll, reviewNow)
	assert.Equal(t, 8, gone.Total, "a concept between the two reads is none")
	assert.Equal(t, 2, gone.ByReason["island"])
}

// The figure of age is the whole days since the concept's last write — a number to compare by: no period
// and no threshold is read from it, and a stamp ahead of the clock is no age.
func TestReviewAgeIsAFigure(t *testing.T) {
	rep, concepts, rows := reviewLitter(t, 0)
	for _, tc := range []struct {
		last time.Time
		days int
	}{
		{reviewNow.AddDate(0, 0, -400), 400},
		{reviewNow.Add(-23 * time.Hour), 0},
		{reviewNow.Add(-47 * time.Hour), 1},
		{reviewNow.Add(time.Hour), 0},
	} {
		rows[0].UpdatedAt = tc.last
		// The finding is the linter's own, read on the litter; the listing's stamp is the test's.
		rev := reviewOf(rep, concepts, rows, "stale", reviewNow)
		require.Len(t, rev.Candidates, 2)
		assert.Equal(t, "services/joy", rev.Candidates[0].Path)
		assert.Equal(t, tc.days, rev.Candidates[0].Reasons[0].Figures.AgeDays, tc.last)
	}
}

// The hygiene and the review of a stored bundle come from one lint, and an unknown review is refused before
// anything is read.
func TestReviewHygieneRefusesAnUnknownReview(t *testing.T) {
	svc := &Service{}
	_, _, err := svc.ReviewHygiene(t.Context(), &store.Token{Name: "cli"}, "kb", "near")
	require.ErrorIs(t, err, ErrUnknownReview)
}

// reviewPlaceOf is a reason's rule's place in the order of a page of the review: the six by ReviewPlace, the
// seventh after them; -1 for a rule that is none. The tests are its door: no page of production asks it.
func reviewPlaceOf(rule string) int {
	if rule == string(reviewSourceChanged) {
		return sourceChangedPlace
	}
	return ReviewPlace(rule)
}

// The seventh reason is no finding of the linter: the six keep their order, the tool's review names the six or
// all and is refused it as to-day, and a page of the review places it after them. A candidate of the six
// marshals as before: no figure of the seventh stands on it.
func TestReviewSourceChangedStandsOutsideTheSix(t *testing.T) {
	assert.False(t, knownReview(string(reviewSourceChanged)), "memory_health's review names the six or all")
	assert.Equal(t, -1, ReviewPlace(string(reviewSourceChanged)), "no page of memory_health places it")
	assert.Equal(t, len(reviewReasons), reviewPlaceOf(string(reviewSourceChanged)), "a page of the review places it after the six")
	assert.Equal(t, ReviewPlace("OKF-I005"), reviewPlaceOf("OKF-I005"))
	svc := &Service{}
	_, _, err := svc.ReviewHygiene(t.Context(), &store.Token{Name: "cli"}, "kb", string(reviewSourceChanged))
	require.ErrorIs(t, err, ErrUnknownReview, "the tool's review is refused a reason it does not answer")
	rep, concepts, rows := reviewLitter(t, 10)
	six := reviewOf(rep, concepts, rows, ReviewAll, reviewNow)
	assert.NotContains(t, six.ByReason, reviewSourceChanged, "the six's figures are the six's")
	raw, err := json.Marshal(ReviewCandidate{Path: "notes/a", Type: "Note", Status: "stable", Version: 1, Reasons: []ReviewFinding{{Rule: "OKF-I005"}}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"path":"notes/a","type":"Note","status":"stable","version":1,"reasons":[{"rule":"OKF-I005","figures":{"age_days":0}}]}`, string(raw))
}

// reviewPolicy is a note's source as the tests below write it; reviewNote links a note to a path of the base.
const reviewPolicy = "---\ntype: Policy\ntitle: Refund quietly\ndescription: The old rule\n---\n# Refund\n\nFourteen days, no questions.\n"

func reviewNote(links ...string) string {
	var body strings.Builder
	body.WriteString("---\ntype: Note\ntitle: A summary\ndescription: What the rule says\n---\n# Summary\n\n")
	for _, l := range links {
		body.WriteString("See [the rule](" + l + ").\n")
	}
	return body.String()
}

// The link history is read from the prior revision's own links: a literal link to the changed source makes it
// certain; a field that a manifest maps to an edge does not, for no mapping of a revision is kept.
func TestReviewPriorLinkIsTheRevisionOwn(t *testing.T) {
	c := &store.ReviewSourceChange{Path: "notes/summary", PriorVersion: 1, Sources: []store.ReviewSource{{Path: "policy/refunds", Version: 2}}}
	c.PriorContent = "---\ntype: Note\ntitle: Mapped\ndescription: What the rule says\nabout: ../policy/refunds.md\n---\n# Mapped\n"
	assert.False(t, priorLinked(c), "a field the manifest maps from is not a link of that revision")
	c.PriorContent = reviewNote("../policy/refunds.md")
	assert.True(t, priorLinked(c), "a literal link is")
}

// aReviewBase seeds through the service a base of one changed source and returns it with its service: a source
// written before four notes that link to it, and written again after them.
func aReviewBase(t *testing.T) (svc *Service, admin, reader *store.Token) {
	t.Helper()
	st := teststore.Store(t)
	svc = New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	svc.now = func() time.Time { return time.Now().Add(time.Hour) } // an hour ahead of the clock: every age is 0 days
	admin = token(t, svc, store.ScopeAdmin)
	reader = token(t, svc, store.ScopeRead)
	put := func(at, content string) {
		t.Helper()
		_, _, err := svc.PutConcept(t.Context(), admin, "kb", at, content)
		require.NoError(t, err, at)
	}
	for _, p := range []string{"policy/refunds", "policy/still"} {
		put(p, reviewPolicy)
	}
	// One note written twice, the link on both: certain. One whose link is younger than its first version: the
	// history reaches a version, and that version did not carry the link.
	put("notes/old", reviewNote("../policy/refunds.md"))
	put("notes/old", reviewNote("../policy/refunds.md")+"Written again, the link kept.\n")
	put("notes/young", reviewNote())
	put("notes/young", reviewNote("../policy/refunds.md"))
	put("notes/alone", reviewNote("../policy/still.md"))
	put("notes/self", reviewNote("self.md"))
	put("notes/gone", reviewNote("../policy/nowhere.md"))
	time.Sleep(2 * time.Millisecond)
	put("policy/refunds", strings.Replace(reviewPolicy, "Fourteen", "Thirty", 1))
	return svc, admin, reader
}

func theirPaths(rev *ReviewPageOut) []string {
	out := make([]string, len(rev.Candidates))
	for i, c := range rev.Candidates {
		out[i] = c.Path
	}
	return out
}

// sixPaths is the paths of the six's candidates, as ReviewHygiene answers them, in their order.
func sixPaths(rev *Review) []string {
	out := make([]string, len(rev.Candidates))
	for i, c := range rev.Candidates {
		out[i] = c.Path
	}
	return out
}

// The seventh reason is read through the service from the links and the versions: a note whose source was
// written after it is one candidate, with the figures and its certainty — identifiers and figures alone. An
// unchanged source, a self-link and a target that is gone make none.
func TestReviewPageReadsSourceChanged(t *testing.T) {
	svc, _, reader := aReviewBase(t)
	rev, next, err := svc.ReviewPage(t.Context(), reader, "kb", string(reviewSourceChanged), reviewOpen, nil, 50)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/old", "notes/young"}, theirPaths(rev), "by path")
	assert.Nil(t, next, "a page that holds them all opens no next one")
	assert.Equal(t, 2, rev.Total)
	assert.Len(t, rev.ByReason, 7, "seven counts of the base, whatever the review asked for")
	assert.Equal(t, 2, rev.ByReason[reviewSourceChanged])
	_, six, err := svc.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	for reason, n := range six.ByReason {
		assert.Equal(t, n, rev.ByReason[reason], "the six's counts as ReviewHygiene answers them: %s", reason)
	}

	old := rev.Candidates[0]
	rule, sources := string(reviewSourceChanged), []store.ReviewSource{{Path: "policy/refunds", Version: 2}}
	assert.Equal(t, reviewPageCandidate{Path: "notes/old", Type: "Note", Status: "stable", Version: 2, Reasons: []reviewPageFinding{{Rule: rule,
		Figures: reviewPageFigure{SourcesChanged: 1, OldestChangeDays: 0, Certain: new(true), Sources: sources, Digest: store.ReviewDigest(sources)}}}}, old,
		"the version below the one that stands carried the link: certain")
	young := rev.Candidates[1]
	require.Len(t, young.Reasons, 1)
	assert.Equal(t, reviewPageFigure{SourcesChanged: 1, OldestChangeDays: 0, Certain: new(false), Sources: sources, Digest: store.ReviewDigest(sources)}, young.Reasons[0].Figures,
		"the link is younger than the version below: link history incomplete")
	assert.Equal(t, 2, young.Version)
	for _, secret := range []string{"Refund quietly", "The old rule", "A summary", "What the rule says", "Fourteen days", "the rule"} {
		raw, err := json.Marshal(rev)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), secret)
	}

	// A page is bounded, and the next opens behind its last candidate.
	first, next, err := svc.ReviewPage(t.Context(), reader, "kb", string(reviewSourceChanged), reviewOpen, nil, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/old"}, theirPaths(first))
	assert.Equal(t, &ReviewAfter{Place: len(reviewReasons), After: "notes/old"}, next)
	second, next, err := svc.ReviewPage(t.Context(), reader, "kb", string(reviewSourceChanged), reviewOpen, next, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/young"}, theirPaths(second))
	assert.Nil(t, next)

	// In all the six come first as ReviewHygiene ranks them, the seventh after them, and nothing interleaves.
	all, next, err := svc.ReviewPage(t.Context(), reader, "kb", ReviewAll, reviewOpen, nil, 100)
	require.NoError(t, err)
	assert.Nil(t, next)
	assert.Equal(t, sixPaths(six), theirPaths(all)[:len(six.Candidates)], "the six's page first")
	assert.Equal(t, []string{"notes/old", "notes/young"}, theirPaths(all)[len(six.Candidates):], "then the seventh's rows")
	assert.Equal(t, six.Total+2, all.Total)
	assert.Equal(t, 2, all.ByReason[reviewSourceChanged])
	// A reason of the six keeps its page and figures; the seventh's count is answered beside them.
	one, _, err := svc.ReviewPage(t.Context(), reader, "kb", "dangling_link", reviewOpen, nil, 50)
	require.NoError(t, err)
	for _, c := range one.Candidates {
		assert.Nil(t, c.Reasons[0].Figures.Certain)
	}
	assert.Equal(t, 2, one.ByReason[reviewSourceChanged])
	assert.Equal(t, one.Total, six.ByReason[ReviewDanglingLink])

	_, _, err = svc.ReviewPage(t.Context(), reader, "kb", "near", reviewOpen, nil, 50)
	assert.ErrorIs(t, err, ErrUnknownReview)
	for _, tc := range []struct {
		review, list string
		limit        int
	}{
		{ReviewAll, reviewOpen, 0}, {ReviewAll, reviewOpen, ReviewPageMax + 1}, {ReviewAll, reviewReviewed, 50}, {string(reviewSourceChanged), "marks", 50},
	} {
		_, _, err := svc.ReviewPage(t.Context(), reader, "kb", tc.review, tc.list, nil, tc.limit)
		assert.ErrorIs(t, err, ErrInvalidReview, fmt.Sprintf("%s %s %d", tc.review, tc.list, tc.limit))
	}
}

// A large fan-out is bounded by every page: a source linked by a thousand notes is a thousand candidates over
// ten pages of a hundred, each read measured on the test server of this host.
func TestReviewPageFanOut(t *testing.T) {
	svc, admin, reader := aReviewBase(t)
	for i := range 1000 {
		_, _, err := svc.PutConcept(t.Context(), admin, "kb", fmt.Sprintf("notes/fan-%04d", i), reviewNote("../policy/fan.md"))
		require.NoError(t, err)
	}
	_, _, err := svc.PutConcept(t.Context(), admin, "kb", "policy/fan", reviewPolicy)
	require.NoError(t, err)
	time.Sleep(2 * time.Millisecond)
	_, _, err = svc.PutConcept(t.Context(), admin, "kb", "policy/fan", strings.Replace(reviewPolicy, "Fourteen", "Thirty", 1))
	require.NoError(t, err)

	seen, slowest, first := 0, time.Duration(0), time.Duration(0)
	var at *ReviewAfter
	for pages := 1; ; pages++ {
		started := time.Now()
		rev, next, err := svc.ReviewPage(t.Context(), reader, "kb", string(reviewSourceChanged), reviewOpen, at, 100)
		require.NoError(t, err)
		if pages == 1 {
			first = time.Since(started) // the base's lint is made here, once between two of its writes
		} else {
			slowest = max(slowest, time.Since(started))
		}
		seen += len(rev.Candidates)
		if next == nil {
			require.Equal(t, 11, pages, "ten pages of a hundred and two, and the last one behind them")
			break
		}
		require.Len(t, rev.Candidates, 100, "a page is never more than its limit")
		assert.Equal(t, 1002, rev.Total, "the count is the base's on every page")
		at = next
	}
	assert.Equal(t, 1002, seen, "every candidate once")
	t.Logf("a page of a hundred among a thousand and two candidates through the service: the first %s (the base's lint made there), the slowest of the rest %s", first, slowest)
}

// The mark stands for the reviewed revisions alone: the same revisions keep the candidate out of the open list
// and in the reviewed, a later write of the source or of the note stands it again, and each mark writes its
// audit row. The admin scope alone leaves and clears it; the token's restriction answers a foreign base as an
// unknown one on the page, the mark and its clearing.
func TestReviewMarkStandsForTheRevisionsAlone(t *testing.T) {
	svc, admin, reader := aReviewBase(t)
	st := svc.repo
	open := func(t *testing.T) *ReviewPageOut {
		t.Helper()
		rev, _, err := svc.ReviewPage(t.Context(), reader, "kb", string(reviewSourceChanged), reviewOpen, nil, 50)
		require.NoError(t, err)
		return rev
	}
	reviewed := func(t *testing.T, tok *store.Token) *ReviewPageOut {
		t.Helper()
		rev, _, err := svc.ReviewPage(t.Context(), tok, "kb", string(reviewSourceChanged), reviewReviewed, nil, 50)
		require.NoError(t, err)
		return rev
	}
	// digestOf is the digest the open page carries for the note: what the console sends back as the mark's.
	digestOf := func(t *testing.T, notePath string) string {
		t.Helper()
		for _, c := range open(t).Candidates {
			if c.Path == notePath {
				require.Len(t, c.Reasons, 1)
				return c.Reasons[0].Figures.Digest
			}
		}
		require.FailNow(t, "no open candidate", notePath)
		return ""
	}
	assert.Len(t, digestOf(t, "notes/old"), 64, "the page carries the digest of its sources")
	assert.Equal(t, store.ReviewDigest([]store.ReviewSource{{Path: "policy/refunds", Version: 2}}), digestOf(t, "notes/old"))
	mark := ReviewMarkRequest{Path: "notes/old", Version: 2, Digest: digestOf(t, "notes/old")}

	err := svc.MarkReview(t.Context(), reader, "kb", mark)
	require.ErrorIs(t, err, ErrForbidden, "the read scope leaves no mark")
	assert.Len(t, reviewed(t, reader).Candidates, 0)
	require.NoError(t, svc.MarkReview(t.Context(), admin, "kb", mark))
	assert.Equal(t, []string{"notes/young"}, theirPaths(open(t)), "the same revisions keep the marked candidate out")
	assert.Equal(t, map[ReviewReason]int{"source_changed": 1}[reviewSourceChanged], open(t).ByReason[reviewSourceChanged])
	seen := reviewed(t, reader)
	require.Len(t, seen.Candidates, 1, "shown apart: the reviewed list")
	assert.Equal(t, 1, seen.Total)
	c := seen.Candidates[0]
	assert.Equal(t, "notes/old", c.Path)
	assert.Equal(t, store.ReviewMarkConfirmed, c.Mark, "absent, the word is confirmed")
	assert.Equal(t, admin.Name, c.MarkedBy)
	assert.False(t, c.MarkedAt.IsZero())
	require.Len(t, c.Reasons, 1)
	assert.Equal(t, new(true), c.Reasons[0].Figures.Certain, "the reviewed candidate keeps its figures")

	entries, err := st.AuditAfter(t.Context(), 0, 20)
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	last := entries[len(entries)-1]
	assert.Equal(t, store.ActionReviewSeen, last.Action)
	assert.Equal(t, admin.Name, last.Actor)
	assert.Equal(t, "notes/old", last.Path)
	assert.JSONEq(t, `{"version":2,"mark":"confirmed","sources":1}`, string(last.Detail), "identifiers alone")

	// A source written since stands the candidate again, and the mark is the old revisions': out of the reviewed.
	_, _, err = svc.PutConcept(t.Context(), admin, "kb", "policy/refunds", strings.Replace(reviewPolicy, "Fourteen", "Sixty", 1))
	require.NoError(t, err)
	again := open(t)
	require.Len(t, again.Candidates, 2)
	assert.Equal(t, []store.ReviewSource{{Path: "policy/refunds", Version: 3}}, again.Candidates[0].Reasons[0].Figures.Sources, "notes/old, by path first")
	assert.Empty(t, reviewed(t, reader).Candidates)

	// Marked for these revisions, a note written since is no candidate while its source stands; a source written
	// after the note stands it again at the note's new version — the one the mark was not left on.
	// The digest of the candidate as it stands again — the source at its new version.
	stale := mark
	mark.Digest = digestOf(t, "notes/old")
	require.NotEqual(t, stale.Digest, mark.Digest, "another version of a source digests differently")
	require.NoError(t, svc.MarkReview(t.Context(), admin, "kb", mark))
	assert.Equal(t, []string{"notes/young"}, theirPaths(open(t)))
	_, _, err = svc.PutConcept(t.Context(), admin, "kb", "notes/old", reviewNote("../policy/refunds.md")+"A third write.\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/young"}, theirPaths(open(t)), "the note was written after its source's change")
	_, _, err = svc.PutConcept(t.Context(), admin, "kb", "policy/refunds", strings.Replace(reviewPolicy, "Fourteen", "Ninety", 1))
	require.NoError(t, err)
	again = open(t)
	require.Len(t, again.Candidates, 2)
	assert.Equal(t, 3, again.Candidates[0].Version, "a later write of the note stands the candidate again at its new version")

	// Cleared with its row; a mark gone meanwhile is not found.
	require.NoError(t, svc.UnmarkReview(t.Context(), admin, "kb", "notes/old"))
	assert.Empty(t, reviewed(t, reader).Candidates)
	entries, err = st.AuditAfter(t.Context(), 0, 30)
	require.NoError(t, err)
	assert.Equal(t, store.ActionReviewUnseen, entries[len(entries)-1].Action)
	assert.JSONEq(t, `{}`, string(entries[len(entries)-1].Detail))
	require.ErrorIs(t, svc.UnmarkReview(t.Context(), admin, "kb", "notes/old"), store.ErrNotFound)
	require.ErrorIs(t, svc.UnmarkReview(t.Context(), reader, "kb", "notes/young"), ErrForbidden)

	// What is not a mark, and what is not this base's.
	mark.Digest = digestOf(t, "notes/old")
	// A digest that is not the candidate's — the one of a source's version before — is the 409 of a moved
	// revision; the mark that stood is left as it was. The note's version is the one that stands: the refusal is
	// the digest's alone, and would stand were the version never compared.
	stale.Version = 3
	require.ErrorIs(t, svc.MarkReview(t.Context(), admin, "kb", stale), store.ErrVersionConflict, "a digest of another set of sources")
	for _, bad := range []ReviewMarkRequest{
		{Path: "notes/old", Version: 0, Digest: mark.Digest},
		{Path: "/notes/old.md", Version: 3, Digest: mark.Digest},
		{Path: "notes/old", Version: 3, Mark: "maybe", Digest: mark.Digest},
		{Path: "notes/old", Version: 3, Digest: ""},
		{Path: "notes/old", Version: 3, Digest: "abc"},
		{Path: "notes/old", Version: 3, Digest: mark.Digest[:63] + "g"},
	} {
		assert.ErrorIs(t, svc.MarkReview(t.Context(), admin, "kb", bad), ErrInvalidReview, fmt.Sprintf("%+v", bad.Mark))
	}
	assert.ErrorIs(t, svc.UnmarkReview(t.Context(), admin, "kb", "/notes/old.md"), ErrInvalidReview)
	_, _, err = svc.PutConcept(t.Context(), admin, "other", "notes/elsewhere", reviewPolicy)
	require.NoError(t, err)
	_, stranger, err := svc.tokens.CreateToken(t.Context(), "agent", "stranger", []string{store.ScopeAdmin}, []string{"other"})
	require.NoError(t, err)
	for _, slug := range []string{"kb", "nowhere"} {
		_, _, err := svc.ReviewPage(t.Context(), stranger, slug, string(reviewSourceChanged), reviewOpen, nil, 50)
		assert.ErrorIs(t, err, ErrNoBundle, slug+": a foreign base answers as an unknown one")
		assert.ErrorIs(t, svc.MarkReview(t.Context(), stranger, slug, mark), ErrNoBundle, slug)
		assert.ErrorIs(t, svc.UnmarkReview(t.Context(), stranger, slug, "notes/old"), ErrNoBundle, slug)
	}
}

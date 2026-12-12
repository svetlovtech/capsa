package service

import (
	"encoding/json"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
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
	assert.False(t, KnownReview(""), "no review is not all")
	assert.False(t, KnownReview("near"), "a reason not built is refused")
	assert.True(t, KnownReview(ReviewAll))
	assert.True(t, KnownReview("dangling_link"))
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
		Reasons: []ReviewFinding{{Rule: "OKF-I005", Figures: ReviewFigure{AgeDays: 10}}}}, joy, "one finding: no count")
	notes := rev.Candidates[2]
	assert.Equal(t, []string{"CAPSA-I017", "CAPSA-I015"}, []string{notes.Reasons[0].Rule, notes.Reasons[1].Rule},
		"a candidate's reasons follow the order of the reasons")
	assert.Equal(t, "deprecated", rev.Candidates[4].Status, "a loop's candidates are its deprecated concepts")
	assert.Equal(t, "OKF-W024", rev.Candidates[4].Reasons[0].Rule)
	assert.Equal(t, "Task", rev.Candidates[1].Type, "a Task is a candidate by its rule")
	deploy := rev.Candidates[8]
	assert.Equal(t, ReviewFinding{Rule: "OKF-I007", Figures: ReviewFigure{AgeDays: 10, Findings: 2}}, deploy.Reasons[0], "a count on the concept, said from two on")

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

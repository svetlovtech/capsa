package mcp

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
)

// The fitting of a review's answer, with no server: the answer is built as the handler builds it and
// fitted by the handler's own two steps.

// longPaths is four candidates' paths, 497, 300, 7 and 497 bytes long: a page whose prefixes are not
// ordered by their size — the cursor of a prefix holds its last path.
var longPaths = []string{
	"notes/" + strings.Repeat("a", 491),
	"notes/" + strings.Repeat("b", 294),
	"notes/c",
	"notes/" + strings.Repeat("d", 491),
}

// longReview is the four as an island's review, a page of one window.
func longReview(t *testing.T) (*service.Review, *healthInput, reviewWindow) {
	t.Helper()
	rev := &service.Review{Total: 4, ByReason: map[service.ReviewReason]int{"island": 4}, Candidates: []service.ReviewCandidate{}}
	for _, p := range longPaths {
		rev.Candidates = append(rev.Candidates, service.ReviewCandidate{Path: p, Type: "Note", Status: "stable", Version: 1,
			Reasons: []service.ReviewFinding{{Rule: "CAPSA-I015"}}})
	}
	in := &healthInput{Bundle: "ops", Review: "island", Limit: 100}
	return rev, in, reviewWindowOf(in, rev, nil)
}

// A page is fitted by the size of the answer it encodes. The cursor holds the last path kept, so a
// longer prefix can be the shorter answer: a search that takes the answer for growing with the row
// count finds one and two candidates over the budget, skips the three that fit, and refuses the page.
func TestHealthReviewFitsByTheEncodedAnswer(t *testing.T) {
	rev, in, w := longReview(t)
	page := func(n int) *healthOutput {
		o := &healthOutput{Hygiene: &service.Hygiene{HygieneSummary: okf.HygieneSummary{Bundle: "ops"}},
			Review: reviewPageOf(rev, w.rows[:n], true, in)}
		o.fitSummary(New(nil, Options{Version: testVersion, MaxResultBytes: 1}))
		return o
	}
	sizes := make([]int, 5)
	for n := range 5 {
		sizes[n] = jsonBytes(page(n))
	}
	// The premise: the three candidates are the smallest answer that holds any, and the one and the
	// two beside them are over a budget the three fits.
	for _, n := range []int{1, 2, 4} {
		require.Greater(t, sizes[n], sizes[3], "the prefix of %d is larger than the prefix of 3", n)
	}
	s := New(nil, Options{Version: testVersion, MaxResultBytes: sizes[3]})

	out := page(4)
	require.Nil(t, out.fitReview(s, rev, in, w), "the page is never refused where three candidates fit")
	paths := make([]string, len(out.Review.Candidates))
	for i, c := range out.Review.Candidates {
		paths[i] = c.Path
	}
	assert.Equal(t, longPaths[:3], paths, "the page keeps what fits: the most candidates the budget holds")
	assert.LessOrEqual(t, jsonBytes(out), sizes[3])
	at, err := decodeCursor(out.Review.NextCursor)
	require.NoError(t, err)
	assert.Equal(t, longPaths[2], at.After, "the cursor is the one made for the prefix kept")

	// A budget that holds the one and not the three keeps the three: the most candidates, by the
	// size of each answer and not by the count.
	wider := New(nil, Options{Version: testVersion, MaxResultBytes: sizes[1]})
	out = page(4)
	require.Nil(t, out.fitReview(wider, rev, in, w))
	require.Len(t, out.Review.Candidates, 3)
	assert.LessOrEqual(t, jsonBytes(out), sizes[1])
}

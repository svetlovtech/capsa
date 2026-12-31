package tasks

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// fitContext keeps the hits whole and cuts the ones not done first: a
// dependency done loses its place only when the list of the others is gone.
// A context within the bound is returned as it is.
func TestFitContextCutsTheOnesNotDoneFirst(t *testing.T) {
	long := make([]contextTask, 30)
	for i := range long {
		long[i] = contextTask{Path: fmt.Sprintf("tasks/dep-%02d", i), Title: fmt.Sprintf("a step %02d", i), Status: okf.TaskOpen, Ready: true}
	}
	hits := make([]contextHit, 3)
	for i := range hits {
		hits[i] = contextHit{Bundle: "kb", Path: fmt.Sprintf("notes/%d", i), Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"}
	}

	// Two done, thirty not: the not done are cut, the done stay whole.
	c := &taskContextView{Mode: "vector", Related: hits, DependsOn: long[:2], BlockedBy: slices.Clone(long)}
	got := fitContext(c)
	assert.True(t, got.Truncated)
	require.Len(t, got.Related, 3, "the hits stay whole")
	assert.Len(t, got.DependsOn, 2, "the ones done stay while the others can go")
	blocked := len(got.BlockedBy)
	assert.Positive(t, blocked)
	assert.Less(t, blocked, 30, "the ones not done are cut")
	assert.Equal(t, long[:blocked], got.BlockedBy, "the longest prefix that fits")
	assert.LessOrEqual(t, sdk.JSONBytes(got), claimContextBytes)

	// Thirty and thirty: the not done go first, and the done are cut only
	// once they are gone.
	c = &taskContextView{Mode: "vector", Related: hits, DependsOn: slices.Clone(long), BlockedBy: slices.Clone(long)}
	got = fitContext(c)
	assert.True(t, got.Truncated)
	assert.LessOrEqual(t, sdk.JSONBytes(got), claimContextBytes)
	if len(got.DependsOn) < 30 {
		assert.Empty(t, got.BlockedBy, "a done dependency loses its place only when the not done are gone")
	}

	// Within the bound: as it is, and nothing says a cut.
	small := &taskContextView{Mode: "vector", Related: []contextHit{}, DependsOn: long[:2], BlockedBy: []contextTask{}}
	assert.Same(t, small, fitContext(small))
	assert.False(t, small.Truncated)
}

// withPassages keeps the passages whole when the block stands in the room; else it cuts every passage longer
// than one cap to it, all to the same cap — the longest that fits, never through a character — with the marker of
// what was left out, and says so with truncated; a room that holds no marker leaves the passages out.
func TestWithPassagesCutsToOneCapThatFits(t *testing.T) {
	text := strings.Repeat("é", 200) // two bytes a character: a cap is a number of bytes, never through one
	hits := make([]service.Hit, 3)
	rows := make([]contextHit, 3)
	for i := range rows {
		hits[i] = service.Hit{Text: text}
		rows[i] = contextHit{Bundle: "kb", Path: fmt.Sprintf("notes/%d", i), Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"}
	}
	view := func() *taskContextView {
		return &taskContextView{Mode: "hybrid", Related: slices.Clone(rows), DependsOn: []contextTask{}, BlockedBy: []contextTask{}}
	}
	at := func(budget int) *tools { return &tools{door: mcp.New(nil, &mcp.Options{MaxResultBytes: budget})} }

	// A wide budget: the passages stand whole, and nothing says a cut.
	got := at(32<<10).withPassages(view(), hits)
	assert.False(t, got.Truncated)
	for i := range got.Related {
		assert.Equal(t, text, got.Related[i].Passage)
	}

	// A tight budget: the passages are cut to one cap, each ends with its marker, the block fits its room.
	base := sdk.JSONBytes(view())
	got = at(base+claimTaskFloor+600).withPassages(view(), hits)
	assert.True(t, got.Truncated)
	caps := map[int]bool{}
	for i := range got.Related {
		p := got.Related[i].Passage
		assert.Less(t, len(p), len(text))
		assert.True(t, utf8.ValidString(p))
		assert.Contains(t, p, "bytes)", "the marker says what was left out")
		caps[len(p)-len(mcp.CutMarker(len(text)))] = true
	}
	assert.Len(t, caps, 1, "one cap for every passage")
	assert.LessOrEqual(t, sdk.JSONBytes(got), base+600)
	for i := range got.Related {
		got.Related[i].Passage = ""
	}
	assert.Equal(t, rows, got.Related, "the rows' other keys are as they were")

	// A budget that leaves the room no marker: the passages go.
	got = at(base+claimTaskFloor).withPassages(view(), hits)
	assert.True(t, got.Truncated)
	for i := range got.Related {
		assert.Empty(t, got.Related[i].Passage)
	}
	assert.Equal(t, rows, got.Related)
}

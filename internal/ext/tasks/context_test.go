package tasks

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

package sdctest

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/sdk"
)

// A value that does not encode fits nothing under every budget a configuration permits: its measure is
// the largest size there is, over a budget of a gibibyte too.
func TestAnAnswerThatDoesNotEncodeFitsNothingUnderTheLargestBudget(t *testing.T) {
	h := NewHost(nil)
	h.budget = 1 << 30
	require.Greater(t, sdk.JSONBytes(make(chan int)), 1<<30, "the measure is over every budget")
	require.False(t, h.Fit(make(chan int)), "whatever the budget")

	h.budget = sdk.BudgetBytes
	require.True(t, h.Fit(sdk.WriteResult{ID: 1, Version: 1}), "an answer that encodes stands under the budget")

	// The largest budget a configuration permits: no size is over it, and the refusal is the encoding's own.
	h.budget = math.MaxInt
	require.False(t, h.Fit(make(chan int)), "under a budget of math.MaxInt too")
	require.True(t, h.Fit(sdk.WriteResult{ID: 1, Version: 1}), "an answer that encodes stands under it")
}

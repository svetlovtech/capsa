package storetest

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

const (
	pathKept  = "kept"
	slugOther = "other"
)

// Bound is what a store's walk of the query log counts toward the number of rows it is asked for.
type Bound int

const (
	// BoundByRead is a walk bounded by the rows it reads: a row of another bundle is read, not kept, and is of
	// that number.
	BoundByRead Bound = iota
	// BoundByKept is a walk bounded by the rows it keeps: the token's bundles are a filter of its statement, so a
	// row of another bundle costs it nothing.
	BoundByKept
)

// Pulse is the suite of the pulse's walk of the query log: a bundle's rows of a window, the newest first, cut to
// a number of rows — a number bound, says the store.
func Pulse(t *testing.T, newStore Factory, bound Bound) {
	t.Helper()

	// A new store and its two bundles: the one the walk is restricted to, and another.
	stores := func(t *testing.T) (store.Store, *store.Bundle, *store.Bundle) {
		t.Helper()
		r := newStore(t)
		kept, err := r.UpsertBundle(t.Context(), "kb", "", "", "0.3", nil)
		require.NoError(t, err)
		other, err := r.UpsertBundle(t.Context(), slugOther, "", "", "0.3", nil)
		require.NoError(t, err)
		return r, kept, other
	}

	// The walk answers the window's rows of the token's bundle, the newest first, and is cut at the number of
	// rows asked for. A time to come answers nothing. The log holds the bundle's rows alone here: a row of
	// another bundle among them is the next case's, where the stores differ.
	t.Run("the walk answers a bundle's rows, the newest first", func(t *testing.T) {
		r, kept, _ := stores(t)
		ctx := t.Context()
		for i := 1; i <= 3; i++ {
			require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "a search", kept.ID, modeVector, time.Millisecond, i, nil, nil))
		}
		since := time.Now().Add(-time.Hour)

		ticks, cut, err := r.QueryTicks(ctx, since, []string{kept.ID}, 100)
		require.NoError(t, err)
		require.Len(t, ticks, 3)
		assert.Equal(t, []int{3, 2, 1}, resultsOf(ticks), "the newest first, by the count of results")
		assert.False(t, cut, "the window was read whole")
		ticks, cut, err = r.QueryTicks(ctx, since, []string{kept.ID}, 2)
		require.NoError(t, err)
		assert.Equal(t, []int{3, 2}, resultsOf(ticks))
		assert.True(t, cut, "cut at the number of rows")
		ticks, _, err = r.QueryTicks(ctx, time.Now().Add(time.Hour), []string{kept.ID}, 100)
		require.NoError(t, err)
		assert.Empty(t, ticks, "nothing at or since a time to come")
	})

	// The bundle's one row in the log is answered when the log is read to its end. What a number smaller than
	// the rows of other bundles does is the store's bound.
	t.Run("a bundle's one row among others", func(t *testing.T) {
		r, kept, other := stores(t)
		ctx := t.Context()
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, pathKept, kept.ID, modeVector, time.Millisecond, 1, nil, nil))
		for i := range 4 { // newer than the kept row, every one
			require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "q"+strconv.Itoa(i), other.ID, modeVector, time.Millisecond, 1, nil, nil))
		}
		since := time.Now().Add(-time.Hour)

		ticks, cut, err := r.QueryTicks(ctx, since, []string{kept.ID}, 100)
		require.NoError(t, err)
		require.Len(t, ticks, 1, "the bundle's search alone, once the log is read to its end")
		assert.False(t, cut)

		ticks, cut, err = r.QueryTicks(ctx, since, []string{kept.ID}, 3)
		require.NoError(t, err)
		if bound == BoundByRead {
			assert.Empty(t, ticks, "three rows of another bundle were all the walk read")
			assert.True(t, cut, "rows were left unread")
			return
		}
		require.Len(t, ticks, 1, "a row of another bundle costs the walk nothing: the bundle's search is answered")
		assert.False(t, cut, "the bound was not met by the rows kept")
	})
}

// resultsOf is the count of results of the ticks, in their order: what tells two ticks of one bundle apart.
func resultsOf(ticks []store.QueryTick) []int {
	out := make([]int, len(ticks))
	for i := range ticks {
		out[i] = ticks[i].Results
	}
	return out
}

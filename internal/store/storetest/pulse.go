package storetest

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Pulse is the suite of the pulse — the query log's walk — through the store: bounded by what it reads, and a
// tick carrying the row's bundle and the token that searched ("" when the row has none), never the text.
func Pulse(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("the query log's walk is bounded by what it reads", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kept, err := r.UpsertBundle(ctx, "kb", "", "", "0.3", nil)
		require.NoError(t, err)
		other, err := r.UpsertBundle(ctx, slugOther, "", "", "0.3", nil)
		require.NoError(t, err)
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, pathKept, kept.ID, modeVector, time.Millisecond, 1, nil, nil, nil))
		for i := range 4 { // newer than the kept row, every one
			require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "q"+strconv.Itoa(i), other.ID, modeVector, time.Millisecond, 1, nil, nil, nil))
		}
		since := time.Now().Add(-time.Hour)

		ticks, cut, err := r.QueryTicks(ctx, since, []string{kept.ID}, 100)
		require.NoError(t, err)
		require.Len(t, ticks, 1, "the bundle's search alone, once the log is read to its end")
		assert.False(t, cut)

		ticks, cut, err = r.QueryTicks(ctx, since, []string{kept.ID}, 3)
		require.NoError(t, err)
		assert.Empty(t, ticks, "three rows of another bundle were all the walk read")
		assert.True(t, cut, "rows were left unread")
	})

	t.Run("a tick carries the token that searched, and an empty one where the row has none", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kept, err := r.UpsertBundle(ctx, "kb", "", "", "0.3", nil)
		require.NoError(t, err)
		require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, pathKept, kept.ID, modeVector, time.Millisecond, 1, nil, nil, nil))
		require.NoError(t, r.QueryLog(ctx, tokenTok, toolMemorySearch, pathKept, kept.ID, modeVector, time.Millisecond, 1, nil, nil, nil))

		ticks, _, err := r.QueryTicks(ctx, time.Now().Add(-time.Hour), nil, 10)
		require.NoError(t, err)
		require.Len(t, ticks, 2)
		assert.Equal(t, tokenTok, ticks[0].TokenID, "the newest first: the row that carries a token")
		assert.Equal(t, kept.ID, ticks[0].BundleID)
		assert.Equal(t, "", ticks[1].TokenID, "a row that carries none: empty, never a null")
		assert.Equal(t, kept.ID, ticks[1].BundleID)
	})
}

package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A renumber writes the rank of every task it is given, and a claimed task is its holder's alone to write: under the
// lease rule of a put, a move onto a task another token's lease holds — live or ran out — refuses the renumber whole.
// Nothing stands, not even the moves before it; the refusal is ErrLeaseHeld naming the holder, the end and the task.
// The caller's own lease refuses nothing, and once the lease is gone the same moves land.
func TestRenumberIsRefusedWholeUnderAnotherTokensLease(t *testing.T) {
	cases := []struct {
		name   string
		lease  time.Duration
		holder string
	}{
		{name: "live", lease: time.Minute, holder: "tok2"},
		{name: "ran out", lease: 0, holder: "tok2"},
		{name: "the caller's own", lease: time.Minute, holder: "tok1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newEmptyStore(t)
			ctx := t.Context()
			b, err := r.UpsertBundle(ctx, "kb", "KB", "", "0.3", nil)
			require.NoError(t, err)
			paths := []string{"a", "b", "c"}
			moves := make([]store.TaskRank, len(paths))
			for i, path := range paths {
				id := seedTask(t, r, b, path, "open").ID
				was := int64(10 * (i + 1))
				require.NoError(t, r.SetTaskRank(ctx, id, was, "tok1", store.AuditRow{TokenID: "tok1"}, b, path))
				moves[i] = store.TaskRank{ID: id, Path: path, Was: &was, Becomes: int64(i+1) * 10_000}
			}
			_, ok, err := r.ClaimTaskRowBy(ctx, moves[1].ID, c.holder, claimant("holder-b"), c.lease)
			require.NoError(t, err)
			require.True(t, ok)
			ranks := func() []int64 {
				out := make([]int64, len(paths))
				for i, path := range paths {
					got, err := r.GetConceptOf(ctx, b, path)
					require.NoError(t, err)
					require.NotNil(t, got.Rank, path)
					out[i] = *got.Rank
				}
				return out
			}

			written, err := r.RenumberTaskRanks(ctx, "tok1", moves)
			if c.holder == "tok1" {
				// The only lease in the column is the caller's own: every rank is written.
				require.NoError(t, err)
				assert.Equal(t, 3, written)
				assert.Equal(t, []int64{10_000, 20_000, 30_000}, ranks())
				return
			}

			// b comes after a in the moves: a's rank was written before the refusal, and stands as it was.
			require.ErrorIs(t, err, store.ErrLeaseHeld)
			var held *store.LeaseHeldError
			require.ErrorAs(t, err, &held, "the refusal names the lease")
			assert.Equal(t, "holder-b", held.Holder)
			assert.Equal(t, "b", held.Path)
			assert.Zero(t, written)
			if c.lease > 0 {
				assert.True(t, held.Until.After(time.Now()), "the end of a live lease is ahead")
			}
			assert.Equal(t, []int64{10, 20, 30}, ranks(), "nothing is written")

			// Once the lease is gone the same moves land.
			released, err := r.ReleaseTaskLease(ctx, b.ID, moves[1].ID, c.holder)
			require.NoError(t, err)
			require.True(t, released)
			written, err = r.RenumberTaskRanks(ctx, "tok1", moves)
			require.NoError(t, err)
			assert.Equal(t, 3, written)
			assert.Equal(t, []int64{10_000, 20_000, 30_000}, ranks())
		})
	}
}

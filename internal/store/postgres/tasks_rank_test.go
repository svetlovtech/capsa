package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A renumber writes the rank of every task of a column, and a claimed task is its holder's alone to write: under the
// lease rule of a put, a move onto a task another token's lease holds — live or ran out — lands on nothing. Its rank
// stands, the answer leaves it out of the count, and the holder's own renumber writes it.
func TestRenumberLeavesALeasedTaskAlone(t *testing.T) {
	leases := []struct {
		name  string
		lease time.Duration
	}{{name: "live", lease: time.Minute}, {name: "ran out", lease: 0}}
	for _, l := range leases {
		t.Run(l.name, func(t *testing.T) {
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
			_, ok, err := r.ClaimTaskRowBy(ctx, moves[1].ID, "tok2", claimant("holder-2"), l.lease)
			require.NoError(t, err)
			require.True(t, ok, "tok2 holds b")
			rank := func(path string) int64 {
				c, err := r.GetConceptOf(ctx, b, path)
				require.NoError(t, err)
				require.NotNil(t, c.Rank, path)
				return *c.Rank
			}

			// Another token's renumber: a and c take their ranks, b keeps its own.
			written, err := r.RenumberTaskRanks(ctx, "tok1", moves)
			require.NoError(t, err)
			assert.Equal(t, 2, written, "b is left out of the count")
			assert.Equal(t, []int64{10_000, 20, 30_000}, []int64{rank(paths[0]), rank(paths[1]), rank(paths[2])})

			// The holder's own renumber writes it.
			written, err = r.RenumberTaskRanks(ctx, "tok2", moves[1:2])
			require.NoError(t, err)
			assert.Equal(t, 1, written)
			assert.Equal(t, int64(20_000), rank(paths[1]))
		})
	}
}

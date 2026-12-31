package postgres_test

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A renumber writes the rank of every task it is given, and a claimed task is its holder's alone to write: under the
// lease rule of a put, judged on the rows before the first write, a task another token's lease holds — live or ran
// out — refuses the renumber whole. Nothing is written; the refusal is ErrLeaseHeld naming the holder, the end and the
// task. The caller's own lease refuses nothing, and once the lease is gone the same moves land.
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

			// b is not the first move, and no move is written: the lease is judged before the first of them.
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

// lockGaveUp is the SQLSTATE of a statement that gave up its wait for a lock (lock_timeout).
const lockGaveUp = "55P03"

// A renumber judges the lease on rows it holds FOR UPDATE from its first statement to its end, so a release that
// lands while it runs cannot clear the lease it judged and pass the task over. The test holds the column's last row:
// parked on it, after it has taken the leased task's, the renumber stands while tok2 gives the lease back — and the
// release bounces off the lock. Let go, the renumber ends as it judged, refused whole with no rank changed and the
// holder named; the release and the same moves land after it.
func TestAReleaseDuringARenumberDoesNotPassTheLeasedTaskOver(t *testing.T) {
	r, db := storeWithItsDatabase(t)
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
	_, ok, err := r.ClaimTaskRowBy(ctx, moves[1].ID, "tok2", claimant("holder-b"), time.Minute)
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

	// The last row of the column is the test's: parked on it, the renumber holds a and b.
	park := lockTask(t, db, moves[2].ID)
	type outcome struct {
		written int
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		n, err := r.RenumberTaskRanks(ctx, "tok1", moves)
		done <- outcome{n, err}
	}()
	// The renumber reaches the held row, or ends first: one that ends here took no row to wait on.
	every := time.NewTicker(20 * time.Millisecond)
	defer every.Stop()
	deadline := time.Now().Add(30 * time.Second)
	for waiting := false; !waiting; {
		select {
		case got := <-done:
			t.Fatalf("the renumber ended (%v) while the test held the column's last row: it waits for no row", got.err)
		case <-every.C:
		}
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE NOT l.granted AND a.datname = current_database()`).Scan(&waiting))
		require.True(t, time.Now().Before(deadline), "the renumber never reached the held row")
	}

	// tok2 gives the lease back meanwhile: the row is the renumber's until it ends, and the release does not land.
	release, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = release.Rollback() }() // before any assertion can end the test with the transaction open
	_, err = release.ExecContext(ctx, `SET LOCAL lock_timeout = '2s'`)
	require.NoError(t, err)
	_, err = release.ExecContext(ctx, `UPDATE concepts SET lease_token = NULL WHERE id = $1 AND lease_token = $2`, moves[1].ID, "tok2")
	require.Error(t, err, "the release waits for the renumber")
	var driver *pgconn.PgError
	require.True(t, errors.As(err, &driver) && driver.Code == lockGaveUp, "and gives its wait up on lock_timeout: %v", err)

	// Let go: the renumber ends as it judged — refused whole, nothing written, the holder named.
	require.NoError(t, park.Commit())
	got := <-done
	require.ErrorIs(t, got.err, store.ErrLeaseHeld)
	var held *store.LeaseHeldError
	require.ErrorAs(t, got.err, &held)
	assert.Equal(t, "holder-b", held.Holder)
	assert.Equal(t, "b", held.Path)
	assert.Zero(t, got.written)
	assert.Equal(t, []int64{10, 20, 30}, ranks(), "no rank is written")

	// The release lands now, and the same moves land with it.
	released, err := r.ReleaseTaskLease(ctx, b.ID, moves[1].ID, "tok2")
	require.NoError(t, err)
	require.True(t, released)
	written, err := r.RenumberTaskRanks(ctx, "tok1", moves)
	require.NoError(t, err)
	assert.Equal(t, 3, written)
	assert.Equal(t, []int64{10_000, 20_000, 30_000}, ranks())
}

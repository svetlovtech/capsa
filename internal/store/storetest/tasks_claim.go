package storetest

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// testLease is the length of a claim in the tasks' tests.
const testLease = 15 * time.Minute

// leaseHeldBy claims the task for the token, as a worker does, and demands that it took it.
func leaseHeldBy(t *testing.T, r store.Store, task int64, token, holder string, lease time.Duration) {
	t.Helper()
	_, ok, err := r.ClaimTaskRowBy(t.Context(), task, token, store.Claimant{Holder: holder}, lease)
	require.NoError(t, err)
	require.True(t, ok, "the claim took the task")
}

// leaseRanOut makes the lease that ran out: a claim of no length. It is read and not live, and it names its holder
// until it is cleared.
func leaseRanOut(t *testing.T, r store.Store, task int64, token, holder string) {
	t.Helper()
	leaseHeldBy(t, r, task, token, holder, 0)
}

// leaseOf is the task's lease, read through the store.
func leaseOf(t *testing.T, r store.Store, task int64) store.TaskLease {
	t.Helper()
	lease, ok, err := r.GetTaskLease(t.Context(), task)
	require.NoError(t, err)
	require.True(t, ok, "the task holds a lease")
	return lease
}

// Eight workers claim the same task at once: exactly one gets the lease. The store decides, not the scheduling.
func claimRace(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "race")
	task := seedTask(t, r, b, "tasks/one")

	const workers = 8
	start := make(chan struct{})
	results := make(chan bool, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			<-start
			_, ok, err := r.ClaimTaskRowBy(t.Context(), task, tokenID(i), store.Claimant{Holder: fmt.Sprintf("worker-%d", i)}, testLease)
			assert.NoError(t, err)
			results <- ok
		})
	}
	close(start)
	wg.Wait()
	close(results)
	wins := 0
	for ok := range results {
		if ok {
			wins++
		}
	}
	assert.Equal(t, 1, wins, "exactly one worker holds the task")

	lease, ok, err := r.GetTaskLease(t.Context(), task)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Regexp(t, `^00000000-0000-0000-0000-\d{12}$`, lease.TokenID, "one of the racers")
	assert.Regexp(t, `^worker-\d$`, lease.Holder)
	assert.True(t, lease.Live)
	assert.WithinDuration(t, time.Now().Add(testLease), lease.LeaseUntil, time.Minute)
}

// The lease's two times are the server's: taken and extended in one request, one clock — the difference is the
// lease's length, to the millisecond.
func leaseTimesAreTheServers(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "clock")
	task := seedTask(t, r, b, "tasks/one")

	row, ok, err := r.ClaimTaskRowBy(t.Context(), task, tokenID(1), store.Claimant{Holder: ""}, testLease)
	lease := row.TaskLease
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, testLease, lease.LeaseUntil.Sub(lease.ClaimedAt), "the length asked, not a clock's rounding")
	assert.WithinDuration(t, time.Now(), lease.ClaimedAt, time.Minute, "and not this process's clock by hours")
	renewed, ok, err := r.RenewTaskLease(t.Context(), b.ID, task, tokenID(1), 2*testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, renewed.ClaimedAt.Equal(lease.ClaimedAt), "a renewal keeps the claim time")
	assert.WithinDuration(t, time.Now().Add(2*testLease), renewed.LeaseUntil, time.Minute, "and moves the end to now + the new length")
}

// The lifecycle of a claim: a closed task and an unknown id are not claimed; the first claim wins and a second
// loses; the renewal is the holder's alone while the lease is live; a lease that ran out is not renewed and leaves
// the task free for anybody; a task in progress without a lease is claimable; the release is the holder's alone.
func claimLifecycle(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	open := seedTask(t, r, b, "tasks/open")
	ranOut := seedTask(t, r, b, "tasks/ran-out")
	inProgress := seedTaskStatus(t, r, b, "tasks/stale", okf.TaskInProgress)
	done := seedTaskStatus(t, r, b, "tasks/done", okf.TaskDone)
	leaseRanOut(t, r, ranOut, tokenID(1), "")

	// A task that is not claimable (closed): no lease, no error.
	_, ok, err := r.ClaimTaskRowBy(ctx, done, tokenID(1), store.Claimant{Holder: ""}, testLease)
	require.NoError(t, err)
	assert.False(t, ok, "a done task is not claimable")
	_, ok, err = r.ClaimTaskRowBy(ctx, goneID, tokenID(1), store.Claimant{Holder: ""}, testLease)
	require.NoError(t, err)
	assert.False(t, ok, "an unknown id")

	// First claim wins, holder defaults to "".
	row, ok, err := r.ClaimTaskRowBy(ctx, open, tokenID(1), store.Claimant{Holder: ""}, testLease)
	lease := row.TaskLease
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, open, lease.ConceptID)
	assert.Equal(t, tokenID(1), lease.TokenID)
	assert.Empty(t, lease.Holder)
	assert.True(t, lease.Live)

	// A live lease is not overwritten: the second claim loses.
	_, ok, err = r.ClaimTaskRowBy(ctx, open, tokenID(2), store.Claimant{Holder: "worker-2"}, testLease)
	require.NoError(t, err)
	assert.False(t, ok, "a live lease is held")
	got, ok, err := r.GetTaskLease(ctx, open)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, tokenID(1), got.TokenID, "the holder did not change")

	// Renewal: only the holder's token, and only while the lease is live.
	_, ok, err = r.RenewTaskLease(ctx, b.ID, open, tokenID(2), testLease)
	require.NoError(t, err)
	assert.False(t, ok, "another token cannot renew")
	renewed, ok, err := r.RenewTaskLease(ctx, b.ID, open, tokenID(1), 2*testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, tokenID(1), renewed.TokenID)
	assert.WithinDuration(t, time.Now().Add(2*testLease), renewed.LeaseUntil, time.Minute)

	// A lease that ran out is not renewed — the holder has to claim again — and the task is free, for anybody.
	_, ok, err = r.RenewTaskLease(ctx, b.ID, ranOut, tokenID(1), testLease)
	require.NoError(t, err)
	assert.False(t, ok, "a lease that ran out is not renewed")
	got, ok, err = r.GetTaskLease(ctx, ranOut)
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, got.Live, "the lease is still there, and it is not live")
	row, ok, err = r.ClaimTaskRowBy(ctx, ranOut, tokenID(2), store.Claimant{Holder: "worker-2"}, testLease)
	lease = row.TaskLease
	require.NoError(t, err)
	require.True(t, ok, "a lease that ran out leaves the task free")
	assert.Equal(t, tokenID(2), lease.TokenID)
	assert.Equal(t, "worker-2", lease.Holder)
	assert.WithinDuration(t, time.Now(), lease.ClaimedAt, time.Minute)

	// An in_progress task with no lease (its worker died before the status write, or after a janitor pass) is
	// claimable too.
	_, ok, err = r.ClaimTaskRowBy(ctx, inProgress, tokenID(3), store.Claimant{Holder: "worker-3"}, testLease)
	require.NoError(t, err)
	assert.True(t, ok, "an in_progress task without a live lease is claimable")

	// The listing of a bundle's leases, by id: the done task never had one.
	leases, err := r.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, leases, 3)
	assert.Equal(t, open, leases[0].ConceptID)
	assert.Equal(t, tokenID(1), leases[0].TokenID)
	assert.True(t, leases[0].Live)
	assert.Equal(t, ranOut, leases[1].ConceptID)
	assert.Equal(t, tokenID(2), leases[1].TokenID)

	// Release: only the holder's token removes the lease.
	ok, err = r.ReleaseTaskLease(ctx, b.ID, ranOut, tokenID(1))
	require.NoError(t, err)
	assert.False(t, ok, "not this token's lease")
	ok, err = r.ReleaseTaskLease(ctx, b.ID, ranOut, tokenID(2))
	require.NoError(t, err)
	assert.True(t, ok)
	_, ok, err = r.GetTaskLease(ctx, ranOut)
	require.NoError(t, err)
	assert.False(t, ok, "released")
	ok, err = r.ReleaseTaskLease(ctx, b.ID, ranOut, tokenID(2))
	require.NoError(t, err)
	assert.False(t, ok, "released already: nothing to release")
}

// Another token renews nothing and releases nothing — the lease that is not its own stays exactly as it was, ran out
// or not.
func renewAndReleaseAreTheHolders(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "holders")
	live := seedTask(t, r, b, "tasks/live")
	ranOut := seedTask(t, r, b, "tasks/ran-out")
	leaseHeldBy(t, r, live, "owner", "the holder", time.Minute)
	leaseRanOut(t, r, ranOut, "owner", "the holder")
	before := leaseOf(t, r, live).LeaseUntil

	_, ok, err := r.RenewTaskLease(t.Context(), b.ID, live, "rival", time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "another token cannot renew")
	assert.Equal(t, before, leaseOf(t, r, live).LeaseUntil, "and its request wrote nothing")
	ok, err = r.ReleaseTaskLease(t.Context(), b.ID, live, "rival")
	require.NoError(t, err)
	assert.False(t, ok, "another token cannot release")
	got := leaseOf(t, r, live)
	assert.Equal(t, "owner", got.TokenID)
	assert.Equal(t, "the holder", got.Holder)

	// A ran-out lease still names its holder, and only that holder releases it.
	ok, err = r.ReleaseTaskLease(t.Context(), b.ID, ranOut, "rival")
	require.NoError(t, err)
	assert.False(t, ok)
	got = leaseOf(t, r, ranOut)
	assert.False(t, got.Live)
	assert.Equal(t, "the holder", got.Holder, "a lease that ran out names its holder")
	ok, err = r.ReleaseTaskLease(t.Context(), b.ID, ranOut, "owner")
	require.NoError(t, err)
	assert.True(t, ok, "a ran-out lease is its holder's to release")
}

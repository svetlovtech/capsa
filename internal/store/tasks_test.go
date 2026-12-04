package store

import (
	"fmt"
	"sync"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

const testLease = 15 * time.Minute

// tokenID is a deterministic uuid for a synthetic token: no Token node is
// needed, a lease only records the id.
func tokenID(i int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", i) }

// seedTaskStatus stores a Task concept with the status, as the service
// stores one, and gives its id.
func seedTaskStatus(t *testing.T, r *Repo, b *Bundle, path, status string) int64 {
	t.Helper()
	id, key := seedTask(t, r, b, path)
	if status == okf.TaskOpen {
		return id
	}
	w := newWrite("seed_task_status")
	w.Lookup("c", helixdb.LabelConcept, "key", w.Str("_key", key))
	w.Set("s", "c", "c", helix.Props{helix.Prop("status", w.Str("_status", status))})
	mustSend(t, r, w)
	return id
}

// setStatus rewrites a task's status, as a transition's status write would.
func setStatus(t *testing.T, r *Repo, id int64, status string) {
	t.Helper()
	w := newWrite("set_task_status")
	w.Bind("t", taskNode(id))
	w.Set("s", "t", "t", helix.Props{helix.Prop("status", w.Str("_status", status))})
	mustSend(t, r, w)
}

// expireLease moves a task's lease into the past, as time passing would —
// its token and its holder stay.
func expireLease(t *testing.T, r *Repo, id int64) {
	t.Helper()
	w := newWrite("expire_lease")
	w.Bind("t", taskNode(id))
	w.Set("s", "t", "t", helix.Props{helix.Prop(leaseUntil, now().Add(helix.ExprVal(int64(-3_600_000))))})
	mustSend(t, r, w)
}

// leaseUntilOf reads the raw `lease_until` of the task — what a move into
// the past left.
func leaseUntilOf(t *testing.T, r *Repo, id int64) time.Time {
	t.Helper()
	row, found, err := r.One(t.Context(), helixdb.LabelConcept, "$id", id, leaseUntil)
	require.NoError(t, err)
	require.True(t, found)
	return row.Time(leaseUntil)
}

// N workers claim the same task at once: exactly one gets the lease. The
// request decides, not the scheduling — whatever the interleaving.
func TestClaimTaskRace(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "race")
	task, _ := seedTask(t, r, b, "tasks/one")

	const workers = 8
	start := make(chan struct{})
	results := make(chan bool, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			<-start
			_, ok, err := r.ClaimTask(t.Context(), task, tokenID(i), fmt.Sprintf("worker-%d", i), testLease)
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

// The lease's two times are the server's: taken and extended in one request,
// one clock — the difference is the lease's length, to the millisecond.
func TestLeaseTimesAreTheServers(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "clock")
	task, _ := seedTask(t, r, b, "tasks/one")

	lease, ok, err := r.ClaimTask(t.Context(), task, tokenID(1), "", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, testLease, lease.LeaseUntil.Sub(lease.ClaimedAt), "the length asked, not a clock's rounding")
	assert.WithinDuration(t, time.Now(), lease.ClaimedAt, time.Minute, "and not this process's clock by hours")
	renewed, ok, err := r.RenewTaskLease(t.Context(), task, tokenID(1), 2*testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, renewed.ClaimedAt.Equal(lease.ClaimedAt), "a renewal keeps the claim time")
	assert.WithinDuration(t, time.Now().Add(2*testLease), renewed.LeaseUntil, time.Minute, "and moves the end to now + the new length")
}

func TestClaimTaskLifecycle(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	open := seedTaskStatus(t, r, b, "tasks/open", okf.TaskOpen)
	inProgress := seedTaskStatus(t, r, b, "tasks/stale", okf.TaskInProgress)
	done := seedTaskStatus(t, r, b, "tasks/done", okf.TaskDone)

	// A task that is not claimable (closed): no lease, no error.
	_, ok, err := r.ClaimTask(ctx, done, tokenID(1), "", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "a done task is not claimable")
	_, ok, err = r.ClaimTask(ctx, 9999, tokenID(1), "", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "an unknown id")

	// First claim wins, holder defaults to "".
	lease, ok, err := r.ClaimTask(ctx, open, tokenID(1), "", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, open, lease.ConceptID)
	assert.Equal(t, tokenID(1), lease.TokenID)
	assert.Empty(t, lease.Holder)
	assert.True(t, lease.Live)

	// A live lease is not overwritten: the second claim loses.
	_, ok, err = r.ClaimTask(ctx, open, tokenID(2), "worker-2", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "a live lease is held")
	got, ok, err := r.GetTaskLease(ctx, open)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, tokenID(1), got.TokenID, "the holder did not change")

	// Renewal: only the holder's token, and only while the lease is live.
	_, ok, err = r.RenewTaskLease(ctx, open, tokenID(2), testLease)
	require.NoError(t, err)
	assert.False(t, ok, "another token cannot renew")
	renewed, ok, err := r.RenewTaskLease(ctx, open, tokenID(1), 2*testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, tokenID(1), renewed.TokenID)
	assert.WithinDuration(t, time.Now().Add(2*testLease), renewed.LeaseUntil, time.Minute)

	// The lease runs out: the claim is free again, for anyone — the holder
	// itself cannot renew a lease it lost, it has to claim again.
	expireLease(t, r, open)
	_, ok, err = r.RenewTaskLease(ctx, open, tokenID(1), testLease)
	require.NoError(t, err)
	assert.False(t, ok, "an expired lease is not renewed")
	got, ok, err = r.GetTaskLease(ctx, open)
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, got.Live, "the lease is still there, and it is not live")
	lease, ok, err = r.ClaimTask(ctx, open, tokenID(2), "worker-2", testLease)
	require.NoError(t, err)
	require.True(t, ok, "an expired lease is free")
	assert.Equal(t, tokenID(2), lease.TokenID)
	assert.Equal(t, "worker-2", lease.Holder)
	assert.WithinDuration(t, time.Now(), lease.ClaimedAt, time.Minute)

	// An in_progress task with no lease (its worker died before the status
	// write, or after a janitor pass) is claimable too.
	_, ok, err = r.ClaimTask(ctx, inProgress, tokenID(3), "worker-3", testLease)
	require.NoError(t, err)
	assert.True(t, ok, "an in_progress task without a live lease is claimable")

	// The listing of a bundle's leases.
	leases, err := r.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, leases, 2, "the done task never had one")
	assert.Equal(t, open, leases[0].ConceptID)
	assert.Equal(t, tokenID(2), leases[0].TokenID)
	assert.True(t, leases[0].Live)

	// Release: only the holder's token removes the lease.
	ok, err = r.ReleaseTaskLease(ctx, open, tokenID(1))
	require.NoError(t, err)
	assert.False(t, ok, "not this token's lease")
	ok, err = r.ReleaseTaskLease(ctx, open, tokenID(2))
	require.NoError(t, err)
	assert.True(t, ok)
	_, ok, err = r.GetTaskLease(ctx, open)
	require.NoError(t, err)
	assert.False(t, ok, "released")
	ok, err = r.ReleaseTaskLease(ctx, open, tokenID(2))
	require.NoError(t, err)
	assert.False(t, ok, "released already: nothing to release")
}

// Another token renews nothing and releases nothing — the lease it is not
// its own stays exactly as it was, ran out or not.
func TestRenewAndReleaseAreTheHolders(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "holders")
	live, _ := seedTask(t, r, b, "tasks/live")
	ranOut, _ := seedTask(t, r, b, "tasks/ran-out")
	lease(t, r, live, "owner", 60_000)
	lease(t, r, ranOut, "owner", -60_000) // into the past: no sleep, no timing
	before := leaseUntilOf(t, r, live)

	_, ok, err := r.RenewTaskLease(ctx, live, "rival", time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "another token cannot renew")
	assert.Equal(t, before, leaseUntilOf(t, r, live), "and its request wrote nothing")
	ok, err = r.ReleaseTaskLease(ctx, live, "rival")
	require.NoError(t, err)
	assert.False(t, ok, "another token cannot release")
	got, has, err := r.GetTaskLease(ctx, live)
	require.NoError(t, err)
	require.True(t, has, "the lease is still there")
	assert.Equal(t, "owner", got.TokenID)
	assert.Equal(t, "holder", got.Holder)

	// A ran-out lease still names its holder, and only that holder releases it.
	ok, err = r.ReleaseTaskLease(ctx, ranOut, "rival")
	require.NoError(t, err)
	assert.False(t, ok)
	ok, err = r.ReleaseTaskLease(ctx, ranOut, "owner")
	require.NoError(t, err)
	assert.True(t, ok, "a ran-out lease is its holder's to release")
}

// setContent stores a task's file on its node, as a concept write does.
func setContent(t *testing.T, r *Repo, id int64, content string) {
	t.Helper()
	w := newWrite("seed_task_content")
	w.Bind("t", taskNode(id))
	w.Set("s", "t", "t", helix.Props{helix.Prop("content", w.Str("_content", content))})
	mustSend(t, r, w)
}

// Only live leases are listed as held: a lease that ran out is not held —
// the task is free — nor an open task with no lease, nor another bundle's.
func TestListHeldTasks(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	held := seedTaskStatus(t, r, b, "tasks/held", okf.TaskInProgress)
	ranOut := seedTaskStatus(t, r, b, "tasks/ran-out", okf.TaskInProgress)
	lease(t, r, held, "worker", 60_000)
	lease(t, r, ranOut, "worker", -60_000)
	seedTaskStatus(t, r, b, "tasks/open", okf.TaskOpen)
	setContent(t, r, held, "---\ntype: Task\nstatus: in_progress\n---\nthe work\n")
	setContent(t, r, ranOut, "---\ntype: Task\nstatus: in_progress\n---\nthe work\n")

	tasks, err := r.ListHeldTasks(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, []HeldTask{{ID: held, Path: "tasks/held", Content: "---\ntype: Task\nstatus: in_progress\n---\nthe work\n"}}, tasks,
		"a live lease with the stored file; a ran-out one is free")
	other := seedBundle(t, r, "other")
	tasks, err = r.ListHeldTasks(ctx, other.ID)
	require.NoError(t, err)
	assert.Empty(t, tasks, "another bundle's held task is not this bundle's")
	tasks, err = r.ListHeldTasks(ctx, "00000000-0000-0000-0000-000000000000")
	require.NoError(t, err)
	assert.Empty(t, tasks, "an unknown bundle is an empty list")
}

// pathsOf lists the tasks of the janitor's answer.
func pathsOf(stale []StaleTask) []string {
	out := make([]string, len(stale))
	for i, s := range stale {
		out[i] = s.Path
	}
	return out
}

// The janitor: an in_progress task whose lease ran out, or that has none,
// is returned once its lease is cleared; a live lease is left alone; a
// ran-out lease on a task that is not in_progress is cleared and not
// returned; a task is returned on every pass until its status is written.
func TestExpireTaskLeases(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	dead := seedTaskStatus(t, r, b, "tasks/dead", okf.TaskInProgress)
	zombie := seedTaskStatus(t, r, b, "tasks/zombie", okf.TaskInProgress)
	alive := seedTaskStatus(t, r, b, "tasks/alive", okf.TaskInProgress)
	finished := seedTaskStatus(t, r, b, "tasks/finished", okf.TaskInProgress)
	for i, id := range []int64{dead, zombie, alive, finished} {
		lease(t, r, id, tokenID(i), 60_000)
	}

	stale, err := r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.Empty(t, stale, "every lease is live")

	// The worker of "dead" died and its lease ran out; "zombie" lost its
	// lease altogether; "finished" was completed but its lease was not
	// released, and that lease ran out too.
	expireLease(t, r, dead)
	ok, err := r.ReleaseTaskLease(ctx, zombie, tokenID(1))
	require.NoError(t, err)
	require.True(t, ok)
	setStatus(t, r, finished, okf.TaskDone)
	expireLease(t, r, finished)

	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.ElementsMatch(t, []StaleTask{
		{ConceptID: dead, BundleID: b.ID, Slug: "kb", Path: "tasks/dead", Holder: "holder"},
		{ConceptID: zombie, BundleID: b.ID, Slug: "kb", Path: "tasks/zombie", Holder: ""},
	}, stale)
	_, has, err := r.GetTaskLease(ctx, dead)
	require.NoError(t, err)
	assert.False(t, has, "the expired lease is gone")
	_, has, err = r.GetTaskLease(ctx, alive)
	require.NoError(t, err)
	assert.True(t, has, "a live lease is left alone")
	_, has, err = r.GetTaskLease(ctx, finished)
	require.NoError(t, err)
	assert.False(t, has, "the expired lease of a task that is not in_progress is cleared, not returned")

	// A returned task is stale on every call until the service writes it
	// back to open (dead has no lease now, as the zombie never had).
	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"tasks/dead", "tasks/zombie"}, pathsOf(stale), "again, until the status is written")
	for _, s := range stale {
		setStatus(t, r, s.ConceptID, okf.TaskOpen)
	}
	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.Empty(t, stale, "written back to open, they are no one's to release")

	// Limit: one task per call once two have expired; the lower id first.
	setStatus(t, r, dead, okf.TaskInProgress)
	_, ok, err = r.ClaimTask(ctx, dead, tokenID(7), "again", testLease)
	require.NoError(t, err)
	require.True(t, ok, "dead has no lease: it is claimable")
	expireLease(t, r, dead)
	expireLease(t, r, alive)
	stale, err = r.ExpireTaskLeases(ctx, 1)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	assert.Equal(t, "tasks/dead", stale[0].Path)
	assert.Equal(t, "again", stale[0].Holder, "the holder of the lost lease")
	setStatus(t, r, dead, okf.TaskOpen)
	stale, err = r.ExpireTaskLeases(ctx, 1)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	assert.Equal(t, "tasks/alive", stale[0].Path)
	assert.Equal(t, "holder", stale[0].Holder)
	setStatus(t, r, alive, okf.TaskOpen)
	stale, err = r.ExpireTaskLeases(ctx, 1)
	require.NoError(t, err)
	assert.Empty(t, stale, "nothing left")
}

// The janitor's clear is guarded: a claim that lands on a stale candidate
// between the read and the clear keeps its lease, and the task is not
// returned — the janitor never writes `open` over a live claim.
func TestExpireTaskLeasesSeesATakeover(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	task := seedTaskStatus(t, r, b, "tasks/dead", okf.TaskInProgress)
	lease(t, r, task, "dead-worker", 60_000)
	expireLease(t, r, task)

	read, err := r.staleTasks(ctx, 100)
	require.NoError(t, err)
	require.Len(t, read.ran, 1)
	_, ok, err := r.ClaimTask(ctx, task, "new-worker", "new", time.Minute)
	require.NoError(t, err)
	require.True(t, ok, "an in_progress task whose lease ran out is claimable")

	cleared, err := r.clearLease(ctx, &read.ran[0], okf.TaskInProgress)
	require.NoError(t, err)
	assert.False(t, cleared, "the lease changed since the read: nothing is cleared")
	got, has, err := r.GetTaskLease(ctx, task)
	require.NoError(t, err)
	require.True(t, has)
	assert.Equal(t, "new-worker", got.TokenID, "the new claimer keeps its lease")
	assert.True(t, got.Live)

	// And after a full pass: the task is in_progress with a live lease — not stale.
	stale, err := r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.Empty(t, stale)
}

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
	return seedTyped(t, r, b, path, okf.TaskType, status)
}

// seedTyped stores a concept of any type with the status — a Playbook
// where the tasks are, a task with no status ("stable") — and gives its id.
func seedTyped(t *testing.T, r *Repo, b *Bundle, path, typ, status string) int64 {
	t.Helper()
	id, key := seedTask(t, r, b, path)
	if typ == okf.TaskType && status == okf.TaskOpen {
		return id
	}
	w := newWrite("seed_concept_as")
	w.Lookup("c", helixdb.LabelConcept, "key", w.Str("_key", key))
	w.Set("s", "c", "c", helix.Props{helix.Prop("type", w.Str("_type", typ)), helix.Prop("status", w.Str("_status", status))})
	mustSend(t, r, w)
	return id
}

// link makes a LINKS edge of the kind from one concept to another, as a
// concept write resolves a link to a stored target.
func link(t *testing.T, r *Repo, from, to int64, kind string) {
	t.Helper()
	w := newWrite("seed_link")
	w.Bind("a", taskNode(from))
	w.Bind("b", taskNode(to))
	w.Edge("e", "a", "a", helixdb.EdgeLinks, "b", helix.Props{helix.Prop("kind", w.Str("_kind", kind))})
	mustSend(t, r, w)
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

// The queue: path order; blocked, busy, in_progress, another type and
// another bundle skipped; the prefix narrows it; a task with no status is
// open; a dependency done makes the next one ready; a lease that ran out
// makes its task ready again.
func TestClaimNextReadyTask(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "queue")
	other := seedBundle(t, r, "elsewhere")
	seedTyped(t, r, b, "tasks/not-a-task", "Playbook", "") // a Playbook in the tasks directory
	dep := seedTaskStatus(t, r, b, "tasks/00-dependency", okf.TaskInProgress)
	blockedTask := seedTaskStatus(t, r, b, "tasks/01-blocked", okf.TaskOpen)
	readyA := seedTaskStatus(t, r, b, "tasks/02-ready", okf.TaskOpen)
	seedTaskStatus(t, r, b, "work/03-ready", okf.TaskOpen)
	busy := seedTaskStatus(t, r, b, "tasks/04-busy", okf.TaskOpen)
	seedTaskStatus(t, r, b, "tasks/05-in-progress", okf.TaskInProgress)
	seedTaskStatus(t, r, other, "tasks/06-other-bundle", okf.TaskOpen)
	seedTyped(t, r, b, "tasks/07-no-status", okf.TaskType, okf.StatusStable) // no status at all: open
	link(t, r, blockedTask, dep, okf.EdgeDependsOn)
	_, ok, err := r.ClaimTask(ctx, busy, tokenID(9), "busy", testLease)
	require.NoError(t, err)
	require.True(t, ok)

	got, ok, err := r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/02-ready", got.Path, "the first ready task in path order")
	assert.Equal(t, readyA, got.ConceptID, "with the lease that was just created")
	assert.Equal(t, tokenID(1), got.TokenID)
	assert.Equal(t, "w1", got.Holder)
	assert.True(t, got.Live)
	assert.Equal(t, 1, got.Version, "the version the claim's request read")
	assert.WithinDuration(t, time.Now().Add(testLease), got.LeaseUntil, time.Minute)

	got, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "work", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "work/03-ready", got.Path, "the prefix narrows the queue to work/")
	_, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "work", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "nothing left under the prefix")
	got, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/07-no-status", got.Path, "the task that has no status at all is open")

	setStatus(t, r, dep, okf.TaskDone) // the dependency is done: the blocked task becomes ready
	got, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/01-blocked", got.Path)

	expireLease(t, r, busy) // a lease that ran out makes its task ready again
	got, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(2), "w2", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/04-busy", got.Path, "an open task whose lease ran out is claimable")
	lease, _, err := r.GetTaskLease(ctx, busy)
	require.NoError(t, err)
	assert.Equal(t, tokenID(2), lease.TokenID, "and the new claimer holds it")

	_, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "the in_progress task is not the queue's to hand out, and the other bundle is not this one")
	_, ok, err = r.ClaimNextReadyTask(ctx, other.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	assert.True(t, ok, "each bundle is its own queue")
	_, ok, err = r.ClaimNextReadyTask(ctx, "00000000-0000-0000-0000-000000000000", "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "an unknown bundle: nothing ready, no error")
}

// Three workers pull from the queue at once and get three different tasks:
// each claim is the guarded request, so a worker that lost a race moves to
// the next candidate — what SKIP LOCKED gave, without a lock.
func TestClaimNextReadyTaskConcurrently(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "queue")
	for _, p := range []string{"tasks/a", "tasks/b", "tasks/c"} {
		seedTaskStatus(t, r, b, p, okf.TaskOpen)
	}
	const workers = 3
	start := make(chan struct{})
	paths := make(chan string, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			<-start
			got, ok, err := r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(i), fmt.Sprintf("w%d", i), testLease)
			assert.NoError(t, err)
			if ok {
				paths <- got.Path
			}
		})
	}
	close(start)
	wg.Wait()
	close(paths)
	var got []string
	for p := range paths {
		got = append(got, p)
	}
	assert.ElementsMatch(t, []string{"tasks/a", "tasks/b", "tasks/c"}, got, "every worker got a task, no two the same")
	leases, err := r.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	assert.Len(t, leases, 3)
}

// A queue of N tasks and M workers pulling until nothing is ready: none
// left, none taken twice.
func TestClaimNextReadyTaskDrainsTheQueue(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "drain")
	want := make([]string, 0, 12)
	for i := range 12 {
		p := fmt.Sprintf("tasks/t-%02d", i)
		want = append(want, p)
		seedTaskStatus(t, r, b, p, okf.TaskOpen)
	}
	const workers = 4
	var mu sync.Mutex
	taken := map[string]int{}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range workers {
		wg.Go(func() {
			<-start
			for {
				got, ok, err := r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(i), "", testLease)
				assert.NoError(t, err)
				if !ok {
					return
				}
				mu.Lock()
				taken[got.Path]++
				mu.Unlock()
			}
		})
	}
	close(start)
	wg.Wait()
	assert.Len(t, taken, 12, "every task was taken")
	for _, p := range want {
		assert.Equal(t, 1, taken[p], "%s was taken once", p)
	}
	leases, err := r.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	assert.Len(t, leases, 12)
}

// More candidates than one page, the first page all blocked: the queue
// walks its pages in key order and takes the first ready one. A claimed
// task is written in_progress as the service writes it, so it leaves the
// candidates for good.
func TestClaimNextReadyTaskAcrossPages(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "pages")
	gate := seedTaskStatus(t, r, b, "tasks/gate", okf.TaskInProgress) // not the queue's while it blocks
	for i := range candidatePage + 10 {
		id := seedTaskStatus(t, r, b, fmt.Sprintf("tasks/a-%03d", i), okf.TaskOpen)
		link(t, r, id, gate, okf.EdgeDependsOn) // blocked: every one waits for the gate
	}
	want := make([]string, 0, 70)
	for i := range 70 {
		p := fmt.Sprintf("tasks/b-%03d", i)
		want = append(want, p)
		seedTaskStatus(t, r, b, p, okf.TaskOpen)
	}
	var got []string
	for {
		next, ok, err := r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(1), "", testLease)
		require.NoError(t, err)
		if !ok {
			break
		}
		got = append(got, next.Path)
		setStatus(t, r, next.ConceptID, okf.TaskInProgress)
	}
	assert.Equal(t, want, got, "the ready ones behind two pages of blocked ones, in key order")
	setStatus(t, r, gate, okf.TaskDone) // the gate is done: the blocked ones are ready, behind the rest
	for range 3 {
		next, ok, err := r.ClaimNextReadyTask(ctx, b.ID, "tasks/a-00", tokenID(2), "", testLease)
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, fmt.Sprintf("tasks/a-%03d", len(got)-70), next.Path, "under a prefix, in order")
		got = append(got, next.Path)
		setStatus(t, r, next.ConceptID, okf.TaskInProgress)
	}
}

// Only the depends_on edges that leave the concepts, with each target's
// status, in (source, target) order; nothing for no ids.
func TestListDependsOn(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	a := seedTaskStatus(t, r, b, "tasks/a", okf.TaskInProgress)
	taskB := seedTaskStatus(t, r, b, "tasks/b", okf.TaskOpen)
	c := seedTaskStatus(t, r, b, "tasks/c", okf.TaskDone)
	d := seedTaskStatus(t, r, b, "tasks/d", okf.TaskOpen)
	other := seedBundle(t, r, "elsewhere")
	foreign := seedTaskStatus(t, r, other, "tasks/foreign", okf.TaskOpen)
	link(t, r, a, taskB, okf.EdgeDependsOn)
	link(t, r, a, c, okf.EdgeDependsOn)
	link(t, r, taskB, a, "blocks") // another kind: not a dependency
	link(t, r, d, foreign, okf.EdgeDependsOn)

	deps, err := r.ListDependsOn(ctx, b.ID, []int64{a, taskB})
	require.NoError(t, err)
	assert.Equal(t, []DependencyEdge{
		{SrcPath: "tasks/a", DstPath: "tasks/b", DstStatus: okf.TaskOpen},
		{SrcPath: "tasks/a", DstPath: "tasks/c", DstStatus: okf.TaskDone},
	}, deps, "only the depends_on edges, with the status of each dependency")
	deps, err = r.ListDependsOn(ctx, b.ID, []int64{a, taskB, d})
	require.NoError(t, err)
	require.Len(t, deps, 3)
	assert.Equal(t, DependencyEdge{SrcPath: "tasks/d", DstPath: "tasks/foreign", DstStatus: okf.TaskOpen}, deps[2], "an edge is read whatever bundle its target is of")
	deps, err = r.ListDependsOn(ctx, b.ID, nil)
	require.NoError(t, err)
	assert.Empty(t, deps)
	deps, err = r.ListDependsOn(ctx, b.ID, []int64{9999})
	require.NoError(t, err)
	assert.Empty(t, deps, "an unknown id is no row")
}

// describe stores on a concept node what a listing reads: the title, the
// description and the frontmatter, as a concept write does.
func describe(t *testing.T, r *Repo, id int64, title, description, frontmatter string) {
	t.Helper()
	w := newWrite("seed_concept_describe")
	w.Bind("t", taskNode(id))
	w.Set("s", "t", "t", helix.Props{
		helix.Prop("title", w.Str("_title", title)),
		helix.Prop("description", w.Str("_description", description)),
		helix.Prop("frontmatter", w.Str("_frontmatter", frontmatter)),
		helix.Prop("updated_at", helix.ExprTimestamp()),
	})
	mustSend(t, r, w)
}

// The listing of one type: every status of it in path order, with the
// status filter, the prefix and the cursor; nothing of other types.
func TestListConceptsByType(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	seedTaskStatus(t, r, b, "tasks/b", okf.TaskOpen)
	a := seedTaskStatus(t, r, b, "tasks/a", okf.TaskInProgress)
	seedTaskStatus(t, r, b, "tasks/c", okf.TaskDone)
	describe(t, r, a, "tasks/a", "", `{"type": "Task", "status": "in_progress"}`)
	skill := seedTyped(t, r, b, "skills/x", okf.SkillType, okf.StatusStable)
	describe(t, r, skill, "deploy", "when deploying", `{"type": "Skill", "name": "deploy"}`)
	seedTyped(t, r, b, "notes/playbook", "Playbook", okf.StatusStable)

	tasks, err := r.ListConceptsByType(ctx, b.ID, okf.TaskType, TypedQuery{})
	require.NoError(t, err)
	require.Len(t, tasks, 3)
	assert.Equal(t, "tasks/a", tasks[0].Path)
	assert.Equal(t, okf.TaskInProgress, tasks[0].Status)
	assert.Equal(t, 1, tasks[0].Version)
	assert.Equal(t, a, tasks[0].ID)
	assert.Equal(t, okf.TaskType, tasks[0].Type)
	assert.Equal(t, "tasks/a", tasks[0].Title)
	assert.JSONEq(t, `{"type": "Task", "status": "in_progress"}`, string(tasks[0].Frontmatter))
	assert.False(t, tasks[0].UpdatedAt.IsZero(), "the server's clock, read back")

	tasks, err = r.ListConceptsByType(ctx, b.ID, okf.TaskType, TypedQuery{Statuses: []string{okf.TaskOpen, okf.StatusStable}})
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, "tasks/b", tasks[0].Path)
	tasks, err = r.ListConceptsByType(ctx, b.ID, okf.TaskType, TypedQuery{Prefix: "tasks", Limit: 2})
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	tasks, err = r.ListConceptsByType(ctx, b.ID, okf.TaskType, TypedQuery{Prefix: "tasks", Limit: 2, After: "tasks/b"})
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, "tasks/c", tasks[0].Path, "the page after the cursor")
	tasks, err = r.ListConceptsByType(ctx, b.ID, okf.TaskType, TypedQuery{Prefix: "tasks/a"})
	require.NoError(t, err)
	require.Len(t, tasks, 1, "the path prefix is literal: tasks/a, not tasks/anything")

	skills, err := r.ListConceptsByType(ctx, b.ID, okf.SkillType, TypedQuery{})
	require.NoError(t, err)
	require.Len(t, skills, 1)
	assert.Equal(t, "deploy", skills[0].Title)
	assert.Equal(t, "when deploying", skills[0].Description)
	assert.JSONEq(t, `{"type": "Skill", "name": "deploy"}`, string(skills[0].Frontmatter))
	playbooks, err := r.ListConceptsByType(ctx, b.ID, "Playbook", TypedQuery{})
	require.NoError(t, err)
	require.Len(t, playbooks, 1)
	assert.Equal(t, "notes/playbook", playbooks[0].Path, "and only the type asked for")
	tasks, err = r.ListConceptsByType(ctx, "00000000-0000-0000-0000-000000000000", okf.TaskType, TypedQuery{})
	require.NoError(t, err)
	assert.Empty(t, tasks, "an unknown bundle is an empty page")
}

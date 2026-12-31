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

// claimNext claims the first ready task of the bundle under the path prefix, as a worker does.
func claimNext(t *testing.T, r store.Store, b *store.Bundle, prefix, token, holder string) (store.ClaimedTaskRow, bool) {
	t.Helper()
	return claimNextAs(t, r, b, prefix, "", token, holder)
}

// setStatus rewrites a task's status, as a transition's status write would: the body as it stands, the status in
// the file, at the version read.
func setStatus(t *testing.T, r store.Store, b *store.Bundle, path, status string) {
	t.Helper()
	c, err := r.GetConceptOf(t.Context(), b, path)
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(t.Context(), taskConcept(b.ID, path, status, c.Body), b, actorAgent,
		store.WriteOptions{ExpectedVersion: c.Version})
	require.NoError(t, err)
}

// setRank gives a task its rank, as a reorder does.
func setRank(t *testing.T, r store.Store, b *store.Bundle, path string, id, rank int64) {
	t.Helper()
	require.NoError(t, r.SetTaskRank(t.Context(), id, rank, tokenID(1),
		store.AuditRow{TokenID: tokenID(1), Actor: actorAgent}, b, path))
}

// The queue: path order; blocked, busy, in_progress, another type and another bundle skipped; the prefix narrows
// it; a task with no status is open; a dependency done makes the next one ready; an open task whose lease ran out
// is claimable again.
func claimNextReadyTask(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "queue")
	other := seedBundle(t, r, "elsewhere")
	seedPlain(t, r, b, "tasks/not-a-task") // a Playbook in the tasks directory
	seedTaskStatus(t, r, b, "tasks/00-dependency", okf.TaskInProgress)
	// The blocked task waits for the dependency, by the link its write makes.
	seedTaskWithLinks(t, r, b, "tasks/01-blocked", okf.TaskOpen, okf.EdgeDependsOn, "tasks/00-dependency")
	readyA := seedTaskStatus(t, r, b, "tasks/02-ready", okf.TaskOpen)
	seedTaskStatus(t, r, b, "work/03-ready", okf.TaskOpen)
	busy := seedTaskStatus(t, r, b, "tasks/04-busy", okf.TaskOpen)
	seedTaskStatus(t, r, b, "tasks/05-in-progress", okf.TaskInProgress)
	seedTaskStatus(t, r, other, "tasks/06-other-bundle", okf.TaskOpen)
	seedTaskStatus(t, r, b, "tasks/07-no-status", okf.StatusStable) // no status at all: open
	ranOut := seedTaskStatus(t, r, b, "tasks/08-ran-out", okf.TaskOpen)
	leaseHeldBy(t, r, busy, tokenID(9), "busy", testLease)
	leaseRanOut(t, r, ranOut, tokenID(8), "ran-out")

	// The count is the queue's rule, read on its own: what the queue would hand out.
	count := func(b *store.Bundle, prefix string) int {
		t.Helper()
		n, err := r.CountReadyTasksIn(t.Context(), b, prefix, "")
		require.NoError(t, err)
		return n
	}
	assert.Equal(t, 4, count(b, ""), "ready and free: 02, work/03, 07 (no status is open) and 08 (its lease ran out)")
	assert.Equal(t, 3, count(b, "tasks/"), "under the prefix")
	assert.Equal(t, 1, count(b, "work"))
	assert.Equal(t, 1, count(other, ""), "each bundle is its own queue: its one ready task is not among the four")
	assert.Equal(t, 0, count(&store.Bundle{ID: "00000000-0000-0000-0000-000000000000"}, ""), "an unknown bundle: none")
	assert.Equal(t, 0, count(nil, ""), "no bundle: none")

	got, ok := claimNext(t, r, b, "", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/02-ready", got.Path, "the first ready task in path order")
	assert.Equal(t, 3, count(b, ""), "a task just claimed has a live lease: the count is what is left after it")
	assert.Equal(t, readyA, got.ConceptID, "with the lease that was just created")
	assert.Equal(t, tokenID(1), got.TokenID)
	assert.Equal(t, "w1", got.Holder)
	assert.True(t, got.Live)
	assert.Equal(t, 1, got.Version, "the version the claim read")
	assert.WithinDuration(t, time.Now().Add(testLease), got.LeaseUntil, time.Minute)

	got, ok = claimNext(t, r, b, "work", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "work/03-ready", got.Path, "the prefix narrows the queue to work/")
	_, ok = claimNext(t, r, b, "work", tokenID(1), "w1")
	assert.False(t, ok, "nothing left under the prefix")
	_, ok = claimNext(t, r, b, "tasks/02-ready", tokenID(1), "w1")
	assert.False(t, ok, "a key the queue already claimed is held, prefix whole or not")
	got, ok = claimNext(t, r, b, "", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/07-no-status", got.Path, "the task that has no status at all is open, and the busy one is skipped")

	setStatus(t, r, b, "tasks/00-dependency", okf.TaskDone) // the dependency is done: the blocked task becomes ready
	assert.Equal(t, 2, count(b, ""), "the blocked one is ready now, with the one whose lease ran out")
	got, ok = claimNext(t, r, b, "", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/01-blocked", got.Path, "ready by its dependency's status")

	got, ok = claimNext(t, r, b, "", tokenID(2), "w2")
	require.True(t, ok)
	assert.Equal(t, "tasks/08-ran-out", got.Path, "an open task whose lease ran out is claimable")
	lease := leaseOf(t, r, ranOut)
	assert.Equal(t, tokenID(2), lease.TokenID, "and the new claimer holds it")

	_, ok = claimNext(t, r, b, "", tokenID(1), "w1")
	assert.False(t, ok, "the in_progress task is not the queue's to hand out, and the busy one is held")
	assert.Equal(t, 0, count(b, ""), "every ready task is held: the count of an empty queue is zero")
	got, ok = claimNext(t, r, other, "tasks/06-other-bundle", tokenID(1), "w1")
	require.True(t, ok, "each bundle is its own queue, and a prefix that names one task whole is its first row")
	assert.Equal(t, "tasks/06-other-bundle", got.Path)
	_, ok = claimNext(t, r, &store.Bundle{ID: "00000000-0000-0000-0000-000000000000"}, "", tokenID(1), "w1")
	assert.False(t, ok, "an unknown bundle: nothing ready, no error")
}

// seedTaskWithLinks stores a Task concept with the status and the links its write makes, and gives its id.
func seedTaskWithLinks(t *testing.T, r store.Store, b *store.Bundle, path, status, kind, to string) int64 {
	t.Helper()
	res, err := r.UpsertConceptIn(t.Context(), taskConcept(b.ID, path, status, "seeded"), b, actorAgent,
		store.WriteOptions{Links: []store.LinkInput{{Kind: kind, Path: to}}})
	require.NoError(t, err)
	require.True(t, res.Created)
	return res.ID
}

// Three workers pull from the queue at once and get three different tasks.
func claimNextReadyTaskConcurrently(t *testing.T, r store.Store) {
	t.Helper()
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
			got, ok, err := r.ClaimNextReadyTaskIn(ctx, b, "", "", tokenID(i), store.Claimant{Holder: fmt.Sprintf("w%d", i)}, testLease)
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

// A queue of N tasks and M workers pulling until nothing is ready: none left, none taken twice.
func claimNextReadyTaskDrainsTheQueue(t *testing.T, r store.Store) {
	t.Helper()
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
	workersDone := make(chan error, workers)
	for i := range workers {
		wg.Go(func() {
			<-start
			for {
				got, ok, err := r.ClaimNextReadyTaskIn(ctx, b, "", "", tokenID(i), store.Claimant{}, testLease)
				if err != nil {
					workersDone <- err
					return
				}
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
	close(workersDone)
	for err := range workersDone {
		assert.NoError(t, err)
	}
	assert.Len(t, taken, 12, "every task was taken")
	for _, p := range want {
		assert.Equal(t, 1, taken[p], "%s was taken once", p)
	}
	leases, err := r.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	assert.Len(t, leases, 12)
}

// The queue is in the board's order: the lowest rank first, whatever the path; a tie is in path order. A negative
// rank is a rank. The prefix still narrows the queue, beside the order.
func claimNextReadyTaskIsTheBoardsOrder(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "board")
	a := seedTaskStatus(t, r, b, "tasks/a", okf.TaskOpen)
	c := seedTaskStatus(t, r, b, "tasks/c", okf.TaskOpen)
	mid := seedTaskStatus(t, r, b, "tasks/b", okf.TaskOpen)
	setRank(t, r, b, "tasks/c", c, 1)
	setRank(t, r, b, "tasks/a", a, 2)
	setRank(t, r, b, "tasks/b", mid, 3)
	got, ok := claimNext(t, r, b, "", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/c", got.Path, "the lowest rank is the queue's first, whatever the path")
	got, ok = claimNext(t, r, b, "", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/a", got.Path)
	got, ok = claimNext(t, r, b, "", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/b", got.Path)

	// A tie: two tasks at one rank come in path order, and before a higher one.
	x := seedTaskStatus(t, r, b, "tasks/x-tie", okf.TaskOpen)
	y := seedTaskStatus(t, r, b, "tasks/y-tie", okf.TaskOpen)
	late := seedTaskStatus(t, r, b, "tasks/a-late", okf.TaskOpen)
	setRank(t, r, b, "tasks/x-tie", x, 10)
	setRank(t, r, b, "tasks/y-tie", y, 10)
	setRank(t, r, b, "tasks/a-late", late, 11)
	for _, p := range []string{"tasks/x-tie", "tasks/y-tie", "tasks/a-late"} {
		got, ok = claimNext(t, r, b, "", tokenID(1), "w1")
		require.True(t, ok)
		assert.Equal(t, p, got.Path)
	}

	// A negative rank is a rank: the lowest comes first.
	low := seedTaskStatus(t, r, b, "tasks/z-below", okf.TaskOpen)
	setRank(t, r, b, "tasks/z-below", low, -5)
	got, ok = claimNext(t, r, b, "", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/z-below", got.Path)

	// The prefix still narrows the queue, to a path prefix of the board.
	p1 := seedTaskStatus(t, r, b, "work/first", okf.TaskOpen)
	p2 := seedTaskStatus(t, r, b, "tasks/under-tasks", okf.TaskOpen)
	setRank(t, r, b, "tasks/under-tasks", p2, -9)
	got, ok = claimNext(t, r, b, "work", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, p1, got.ConceptID, "the prefix is a filter beside the order, not the order itself")
	_, ok = claimNext(t, r, b, "work", tokenID(1), "w1")
	assert.False(t, ok, "nothing left under the prefix, whatever its rank elsewhere")
	got, ok = claimNext(t, r, b, "", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/under-tasks", got.Path)
}

// pathsOf lists the paths of the tasks the janitor returned.
func pathsOf(stale []store.StaleTask) []string {
	paths := make([]string, 0, len(stale))
	for _, s := range stale {
		paths = append(paths, s.Path)
	}
	return paths
}

// hasLease reads whether the task holds a lease.
func hasLease(t *testing.T, r store.Store, task int64) bool {
	t.Helper()
	_, ok, err := r.GetTaskLease(t.Context(), task)
	require.NoError(t, err)
	return ok
}

// The janitor: an in_progress task whose lease ran out, or that has none, is returned once its lease is cleared,
// and on every pass until its status is written; a live lease is left alone; a ran-out lease on a task that is not
// in_progress is cleared and not returned; at most limit a call, the lowest id first; and no row of the feed.
func janitorReturnsWhatRanOut(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	live := make([]int64, 4)
	for i := range live {
		live[i] = seedTaskStatus(t, r, b, fmt.Sprintf("tasks/live-%d", i), okf.TaskInProgress)
		leaseHeldBy(t, r, live[i], tokenID(i), fmt.Sprintf("w%d", i), testLease)
	}

	stale, err := r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.Empty(t, stale, "every lease is live")

	// A worker died and its lease ran out; another lost its lease altogether; a third is alive; a fourth was
	// completed, but its lease was not released and ran out too.
	dead := seedTaskStatus(t, r, b, "tasks/dead", okf.TaskInProgress)
	leaseRanOut(t, r, dead, tokenID(4), "dead-worker")
	zombie := seedTaskStatus(t, r, b, "tasks/zombie", okf.TaskInProgress)
	alive := seedTaskStatus(t, r, b, "tasks/alive", okf.TaskInProgress)
	leaseHeldBy(t, r, alive, tokenID(5), "alive-worker", testLease)
	finished := seedTaskStatus(t, r, b, "tasks/finished", okf.TaskInProgress)
	leaseRanOut(t, r, finished, tokenID(6), "finished-worker")
	setStatus(t, r, b, "tasks/finished", okf.TaskDone)
	rows := len(auditRows(t, r))

	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.ElementsMatch(t, []store.StaleTask{
		{ConceptID: dead, BundleID: b.ID, Slug: "kb", Path: "tasks/dead", Holder: "dead-worker"},
		{ConceptID: zombie, BundleID: b.ID, Slug: "kb", Path: "tasks/zombie", Holder: ""},
	}, stale)
	assert.False(t, hasLease(t, r, dead), "the lease that ran out is gone")
	assert.True(t, hasLease(t, r, alive), "a live lease is left alone")
	assert.False(t, hasLease(t, r, finished), "the ran-out lease of a task that is not in_progress is cleared, not returned")

	// A returned task is stale on every call until the service writes it back to open.
	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"tasks/dead", "tasks/zombie"}, pathsOf(stale), "again, until the status is written")
	setStatus(t, r, b, "tasks/dead", okf.TaskOpen)
	setStatus(t, r, b, "tasks/zombie", okf.TaskOpen)
	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.Empty(t, stale, "written back to open, they are no one's to release")

	// The limit: one task a call once two ran out, the lower id first.
	low := seedTaskStatus(t, r, b, "tasks/low", okf.TaskInProgress)
	leaseRanOut(t, r, low, tokenID(7), "again")
	high := seedTaskStatus(t, r, b, "tasks/high", okf.TaskInProgress)
	leaseRanOut(t, r, high, tokenID(8), "other")
	for _, want := range []struct{ path, holder string }{{"tasks/low", "again"}, {"tasks/high", "other"}} {
		stale, err = r.ExpireTaskLeases(ctx, 1)
		require.NoError(t, err)
		require.Len(t, stale, 1, "at most limit a call")
		assert.Equal(t, want.path, stale[0].Path)
		assert.Equal(t, want.holder, stale[0].Holder, "the holder of the lost lease")
		setStatus(t, r, b, want.path, okf.TaskOpen)
	}
	stale, err = r.ExpireTaskLeases(ctx, 1)
	require.NoError(t, err)
	assert.Empty(t, stale, "nothing left")
	assert.Len(t, auditRows(t, r), rows, "the janitor writes no row")
}

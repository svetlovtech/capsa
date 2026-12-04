package store

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

const testLease = 15 * time.Minute

// tokenID is a deterministic uuid for a synthetic token (no row needed: the
// lease table records the id, there is no foreign key to the tokens).
func tokenID(i int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", i) }

// task is a Task concept with the status, as the service stores one.
func task(bundleID, path, status string) *Concept {
	c := concept(bundleID, path, "do the work")
	c.Type = okf.TaskType
	c.Status = status
	c.Frontmatter = []byte(`{"type": "Task", "status": "` + status + `"}`)
	c.Content = "---\ntype: Task\nstatus: " + status + "\n---\ndo the work"
	c.ContentHash = standInHash(c.Content)
	return c
}

// seedTask stores a Task concept once and returns it with its id.
func seedTask(t *testing.T, r *Repo, bundleID, path, status string) Concept {
	t.Helper()
	c := task(bundleID, path, status)
	res, err := r.UpsertConcept(t.Context(), c, "test")
	require.NoError(t, err)
	c.ID, c.Version = res.ID, res.Version
	return *c
}

// rewrite stores c as the next version of the concept (same id, new status).
func rewrite(t *testing.T, r *Repo, c *Concept) {
	t.Helper()
	res, err := r.UpsertConcept(t.Context(), c, "test")
	require.NoError(t, err)
	c.ID, c.Version = res.ID, res.Version
}

// expire moves a lease into the past, as time passing would.
func expire(t *testing.T, r *Repo, conceptID int64) {
	t.Helper()
	_, err := r.db.Exec(t.Context(), `UPDATE memory_task_leases SET lease_until = now() - interval '1 hour' WHERE concept_id = $1`, conceptID)
	require.NoError(t, err)
}

// The SQL spells the task vocabulary as literals; okf is where it is defined.
func TestTaskVocabulary(t *testing.T) {
	assert.Equal(t, okf.TaskType, taskType)
	assert.Equal(t, okf.EdgeDependsOn, dependsOnKind)
	assert.Equal(t, okf.TaskInProgress, statusLive)
	assert.Equal(t, okf.TaskDone, statusDone)
	assert.Contains(t, statusOpen, okf.TaskOpen)
	assert.Contains(t, statusOpen, okf.StatusStable)
	assert.Contains(t, claimableSQL, okf.TaskOpen)
	assert.Contains(t, claimableSQL, okf.TaskInProgress)
}

// N workers claim the same task at once: exactly one gets the lease. The
// statement decides, not the scheduling — whatever the interleaving.
func TestClaimTaskRace(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "race")
	c := seedTask(t, r, b.ID, "tasks/one", okf.TaskOpen)

	const workers = 8
	start := make(chan struct{})
	results := make(chan bool, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			<-start
			_, ok, err := r.ClaimTask(ctx, c.ID, tokenID(i), fmt.Sprintf("worker-%d", i), testLease)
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

	lease, ok, err := r.GetTaskLease(ctx, c.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Regexp(t, `^00000000-0000-0000-0000-\d{12}$`, lease.TokenID, "one of the racers")
	assert.Regexp(t, `^worker-\d$`, lease.Holder)
	assert.True(t, lease.Live)
	assert.WithinDuration(t, time.Now().Add(testLease), lease.LeaseUntil, time.Minute)
}

func TestClaimTaskLifecycle(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	open := seedTask(t, r, b.ID, "tasks/open", okf.TaskOpen)
	inProgress := seedTask(t, r, b.ID, "tasks/stale", okf.TaskInProgress)
	done := seedTask(t, r, b.ID, "tasks/done", okf.TaskDone)

	// A task that is not claimable (closed): no lease, no error.
	_, ok, err := r.ClaimTask(ctx, done.ID, tokenID(1), "", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "a done task is not claimable")

	// First claim wins, holder defaults to "".
	lease, ok, err := r.ClaimTask(ctx, open.ID, tokenID(1), "", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, tokenID(1), lease.TokenID)
	assert.Empty(t, lease.Holder)
	assert.True(t, lease.Live)

	// A live lease is not overwritten: the second claim loses.
	_, ok, err = r.ClaimTask(ctx, open.ID, tokenID(2), "worker-2", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "a live lease is held")
	got, ok, err := r.GetTaskLease(ctx, open.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, tokenID(1), got.TokenID, "the holder did not change")

	// Renewal: only the holder's token, and only while the lease is live.
	_, ok, err = r.RenewTaskLease(ctx, open.ID, tokenID(2), testLease)
	require.NoError(t, err)
	assert.False(t, ok, "another token cannot renew")
	renewed, ok, err := r.RenewTaskLease(ctx, open.ID, tokenID(1), 2*testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, tokenID(1), renewed.TokenID)
	assert.WithinDuration(t, time.Now().Add(2*testLease), renewed.LeaseUntil, time.Minute)

	// The lease runs out: the claim is free again, for anyone — the holder
	// itself cannot renew a lease it lost, it has to claim again.
	expire(t, r, open.ID)
	_, ok, err = r.RenewTaskLease(ctx, open.ID, tokenID(1), testLease)
	require.NoError(t, err)
	assert.False(t, ok, "an expired lease is not renewed")
	got, ok, err = r.GetTaskLease(ctx, open.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, got.Live, "the row is still there, and it is not live")
	lease, ok, err = r.ClaimTask(ctx, open.ID, tokenID(2), "worker-2", testLease)
	require.NoError(t, err)
	require.True(t, ok, "an expired lease is free")
	assert.Equal(t, tokenID(2), lease.TokenID)
	assert.Equal(t, "worker-2", lease.Holder)
	assert.WithinDuration(t, time.Now(), lease.ClaimedAt, time.Minute)

	// An in_progress task with no lease (its worker died before the status
	// write, or after a janitor pass) is claimable too.
	_, ok, err = r.ClaimTask(ctx, inProgress.ID, tokenID(3), "worker-3", testLease)
	require.NoError(t, err)
	assert.True(t, ok, "an in_progress task without a live lease is claimable")

	// The listing of a bundle's leases.
	leases, err := r.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	assert.Len(t, leases, 2, "the done task never had one")

	// Release: only the holder's token deletes the row.
	ok, err = r.ReleaseTaskLease(ctx, open.ID, tokenID(1))
	require.NoError(t, err)
	assert.False(t, ok, "not this token's lease")
	ok, err = r.ReleaseTaskLease(ctx, open.ID, tokenID(2))
	require.NoError(t, err)
	assert.True(t, ok)
	_, ok, err = r.GetTaskLease(ctx, open.ID)
	require.NoError(t, err)
	assert.False(t, ok, "released")

	// An unknown concept: nothing claimed, no error.
	_, ok, err = r.ClaimTask(ctx, 9999, tokenID(1), "", testLease)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestClaimNextReadyTask(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "queue")
	other := seedBundle(t, r, "elsewhere")
	seedConcept(t, r, b.ID, "tasks/not-a-task", "", nil) // a Playbook in the tasks directory
	seedTask(t, r, b.ID, "tasks/00-dependency", okf.TaskInProgress)
	seedTask(t, r, b.ID, "tasks/01-blocked", okf.TaskOpen)
	readyA := seedTask(t, r, b.ID, "tasks/02-ready", okf.TaskOpen)
	seedTask(t, r, b.ID, "work/03-ready", okf.TaskOpen)
	busy := seedTask(t, r, b.ID, "tasks/04-busy", okf.TaskOpen)
	seedTask(t, r, b.ID, "tasks/05-in-progress", okf.TaskInProgress)
	seedTask(t, r, other.ID, "tasks/06-other-bundle", okf.TaskOpen)
	// A task with no status at all is open, like the spec reads it.
	plain := task(b.ID, "tasks/07-no-status", okf.StatusStable)
	plain.Frontmatter, plain.Content = []byte(`{"type": "Task"}`), "---\ntype: Task\n---\ndo the work"
	plain.ContentHash = standInHash(plain.Content)
	rewrite(t, r, plain)
	require.NoError(t, r.ReplaceEdges(ctx, b.ID, []EdgeInput{{Src: "tasks/01-blocked", Dst: "tasks/00-dependency", Kind: okf.EdgeDependsOn}}))
	_, ok, err := r.ClaimTask(ctx, busy.ID, tokenID(9), "busy", testLease)
	require.NoError(t, err)
	require.True(t, ok)

	// Path order; blocked, busy, in_progress, other-typed and foreign tasks
	// are skipped.
	got, ok, err := r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/02-ready", got.Path, "the first ready task in path order")
	assert.Equal(t, readyA.ID, got.ConceptID, "with the lease that was just created")
	assert.Equal(t, tokenID(1), got.TokenID)
	assert.Equal(t, "w1", got.Holder)
	assert.True(t, got.Live)
	assert.WithinDuration(t, time.Now().Add(testLease), got.LeaseUntil, time.Minute)
	// The prefix narrows the queue to work/.
	got, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "work", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "work/03-ready", got.Path)
	_, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "work", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "nothing left under the prefix")
	// Without a prefix the queue goes on after work/03-ready: the task that
	// has no status at all is open, like the spec reads it.
	got, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/07-no-status", got.Path)

	// The dependency is done: the blocked task becomes ready.
	rewrite(t, r, task(b.ID, "tasks/00-dependency", okf.TaskDone))
	got, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/01-blocked", got.Path)

	// A lease that ran out makes its task ready again.
	expire(t, r, busy.ID)
	got, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(2), "w2", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/04-busy", got.Path, "an open task whose lease ran out is claimable")
	lease, _, err := r.GetTaskLease(ctx, busy.ID)
	require.NoError(t, err)
	assert.Equal(t, tokenID(2), lease.TokenID, "and the new claimer holds it")

	_, ok, err = r.ClaimNextReadyTask(ctx, b.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	assert.False(t, ok, "the in_progress task is not the queue's to hand out, and the other bundle is not this one")
	_, ok, err = r.ClaimNextReadyTask(ctx, other.ID, "", tokenID(1), "w1", testLease)
	require.NoError(t, err)
	assert.True(t, ok, "each bundle is its own queue")
}

func paths(stale []StaleTask) []string {
	out := make([]string, 0, len(stale))
	for _, s := range stale {
		out = append(out, s.Path)
	}
	return out
}

// Two workers pull from the queue at once and get two different tasks: FOR
// UPDATE SKIP LOCKED makes the second one skip the row the first is claiming.
func TestClaimNextReadyTaskConcurrently(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "queue")
	for _, p := range []string{"tasks/a", "tasks/b", "tasks/c"} {
		seedTask(t, r, b.ID, p, okf.TaskOpen)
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

// The tasks a live lease sits on, with the file that is stored: what an
// import reads to leave them alone. A lease that ran out is not listed —
// the task is free — nor an open task with no lease, nor another bundle's.
func TestListHeldTasks(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	held := seedTask(t, r, b.ID, "tasks/held", okf.TaskInProgress)
	_, ok, err := r.ClaimTask(ctx, held.ID, tokenID(1), "worker", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	ranOut := seedTask(t, r, b.ID, "tasks/ran-out", okf.TaskInProgress)
	_, ok, err = r.ClaimTask(ctx, ranOut.ID, tokenID(1), "worker", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	expire(t, r, ranOut.ID)
	seedTask(t, r, b.ID, "tasks/open", okf.TaskOpen)
	seedConcept(t, r, b.ID, "notes/plain", "text", nil)

	tasks, err := r.ListHeldTasks(ctx, b.ID)
	require.NoError(t, err)
	stored, err := r.GetConcept(ctx, b.ID, "tasks/held")
	require.NoError(t, err)
	assert.Equal(t, []HeldTask{{ID: held.ID, Path: "tasks/held", Content: stored.Content}}, tasks)
	other := seedBundle(t, r, "other")
	tasks, err = r.ListHeldTasks(ctx, other.ID)
	require.NoError(t, err)
	assert.Empty(t, tasks, "another bundle's held task is not this bundle's")

	// The same read over a database 0.1.0 left: the file opens with the key.
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	sealAs010(ctx, t, r, box)
	_, err = r.ListHeldTasks(ctx, b.ID)
	require.Error(t, err, "without the key")
	r.SetBox(box)
	tasks, err = r.ListHeldTasks(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, stored.Content, tasks[0].Content, "the stored file, opened")
}

func TestExpireTaskLeases(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	dead := seedTask(t, r, b.ID, "tasks/dead", okf.TaskOpen)
	zombie := seedTask(t, r, b.ID, "tasks/zombie", okf.TaskOpen)
	alive := seedTask(t, r, b.ID, "tasks/alive", okf.TaskOpen)
	finished := seedTask(t, r, b.ID, "tasks/finished", okf.TaskOpen)
	for i, c := range []Concept{dead, zombie, alive, finished} {
		_, ok, err := r.ClaimTask(ctx, c.ID, tokenID(i), fmt.Sprintf("w%d", i), testLease)
		require.NoError(t, err)
		require.True(t, ok)
		rewrite(t, r, task(b.ID, c.Path, okf.TaskInProgress)) // the claim wrote the status
	}

	stale, err := r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.Empty(t, stale, "every lease is live")

	// The worker of "dead" died and its lease ran out; "zombie" lost its
	// lease row altogether; "finished" was completed (status done) but its
	// lease was not released, and that lease ran out too.
	expire(t, r, dead.ID)
	_, err = r.db.Exec(ctx, `DELETE FROM memory_task_leases WHERE concept_id = $1`, zombie.ID)
	require.NoError(t, err)
	rewrite(t, r, task(b.ID, "tasks/finished", okf.TaskDone))
	expire(t, r, finished.ID)

	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.ElementsMatch(t, []StaleTask{
		{ConceptID: dead.ID, BundleID: b.ID, Slug: "kb", Path: "tasks/dead", Holder: "w0"},
		{ConceptID: zombie.ID, BundleID: b.ID, Slug: "kb", Path: "tasks/zombie", Holder: ""},
	}, stale)
	_, ok, err := r.GetTaskLease(ctx, dead.ID)
	require.NoError(t, err)
	assert.False(t, ok, "the expired lease is gone")
	_, ok, err = r.GetTaskLease(ctx, alive.ID)
	require.NoError(t, err)
	assert.True(t, ok, "a live lease is left alone")
	_, ok, err = r.GetTaskLease(ctx, finished.ID)
	require.NoError(t, err)
	assert.False(t, ok, "the expired lease of a task that is not in_progress is deleted, not returned")

	// A returned task is stale on every call until the service writes it back
	// to open (the zombie has no lease row to lose twice).
	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"tasks/dead", "tasks/zombie"}, paths(stale), "again, until the status is written")
	for _, s := range stale {
		rewrite(t, r, task(b.ID, s.Path, okf.TaskOpen))
	}
	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.Empty(t, stale, "written back to open, they are no one's to release")

	// Limit: one task per call once two have expired; the lower id first.
	rewrite(t, r, task(b.ID, dead.Path, okf.TaskInProgress))
	_, ok, err = r.ClaimTask(ctx, dead.ID, tokenID(7), "again", testLease)
	require.NoError(t, err)
	require.True(t, ok, "dead has no lease row: it is claimable")
	expire(t, r, dead.ID)
	expire(t, r, alive.ID)
	stale, err = r.ExpireTaskLeases(ctx, 1)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	assert.Equal(t, "tasks/dead", stale[0].Path)
	assert.Equal(t, "again", stale[0].Holder, "the holder of the lost lease")
	rewrite(t, r, task(b.ID, stale[0].Path, okf.TaskOpen))
	stale, err = r.ExpireTaskLeases(ctx, 1)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	assert.Equal(t, "tasks/alive", stale[0].Path)
	assert.Equal(t, "w2", stale[0].Holder)
	rewrite(t, r, task(b.ID, stale[0].Path, okf.TaskOpen))
	stale, err = r.ExpireTaskLeases(ctx, 1)
	require.NoError(t, err)
	assert.Empty(t, stale, "nothing left")
}

func TestListConceptsByType(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	seedTask(t, r, b.ID, "tasks/b", okf.TaskOpen)
	a := seedTask(t, r, b.ID, "tasks/a", okf.TaskInProgress)
	seedTask(t, r, b.ID, "tasks/c", okf.TaskDone)
	skill := concept(b.ID, "skills/x", "the body")
	skill.Type, skill.Title, skill.Description = okf.SkillType, "deploy", "when deploying"
	skill.Frontmatter = []byte(`{"type": "Skill", "name": "deploy", "description": "when deploying"}`)
	rewrite(t, r, skill)
	seedConcept(t, r, b.ID, "notes/playbook", "", nil)
	require.NoError(t, r.ReplaceEdges(ctx, b.ID, []EdgeInput{
		{Src: "tasks/a", Dst: "tasks/b", Kind: okf.EdgeDependsOn},
		{Src: "tasks/b", Dst: "tasks/a", Kind: okf.EdgeBlocks},
		{Src: "tasks/a", Dst: "tasks/c", Kind: okf.EdgeDependsOn},
	}))

	// Not-current concepts are listed: every status of the type, in path order.
	tasks, err := r.ListConceptsByType(ctx, b.ID, okf.TaskType, TypedQuery{})
	require.NoError(t, err)
	require.Len(t, tasks, 3)
	assert.Equal(t, "tasks/a", tasks[0].Path)
	assert.Equal(t, okf.TaskInProgress, tasks[0].Status)
	assert.Equal(t, 1, tasks[0].Version)
	assert.Equal(t, a.ID, tasks[0].ID)
	assert.Equal(t, okf.TaskType, tasks[0].Type)
	assert.Equal(t, "tasks/a", tasks[0].Title)
	assert.JSONEq(t, `{"type": "Task", "status": "in_progress"}`, string(tasks[0].Frontmatter))

	// Status filter, prefix, and the keyset cursor.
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

	// Another type; nothing of other types.
	skills, err := r.ListConceptsByType(ctx, b.ID, okf.SkillType, TypedQuery{})
	require.NoError(t, err)
	require.Len(t, skills, 1)
	assert.Equal(t, "deploy", skills[0].Title)
	assert.Equal(t, "when deploying", skills[0].Description)
	assert.JSONEq(t, `{"type": "Skill", "name": "deploy", "description": "when deploying"}`, string(skills[0].Frontmatter))
	playbooks, err := r.ListConceptsByType(ctx, b.ID, "Playbook", TypedQuery{})
	require.NoError(t, err)
	require.Len(t, playbooks, 1)
	assert.Equal(t, "notes/playbook", playbooks[0].Path, "and only the type asked for")

	deps, err := r.ListDependsOn(ctx, b.ID, []int64{a.ID})
	require.NoError(t, err)
	assert.Equal(t, []DependencyEdge{
		{SrcPath: "tasks/a", DstPath: "tasks/b", DstStatus: okf.TaskOpen},
		{SrcPath: "tasks/a", DstPath: "tasks/c", DstStatus: okf.TaskDone},
	}, deps, "only the depends_on edges, with the status of each dependency")
	deps, err = r.ListDependsOn(ctx, b.ID, nil)
	require.NoError(t, err)
	assert.Empty(t, deps)

	// The same listing over a database 0.1.0 left: the title, the
	// description and the frontmatter open with the key — the task and the
	// skill listings read content, unlike the lease and the edges.
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	sealAs010(ctx, t, r, box)
	_, err = r.ListConceptsByType(ctx, b.ID, okf.TaskType, TypedQuery{})
	require.Error(t, err, "without the key")
	r.SetBox(box)
	tasks, err = r.ListConceptsByType(ctx, b.ID, okf.TaskType, TypedQuery{})
	require.NoError(t, err)
	assert.Equal(t, "tasks/a", tasks[0].Title)
	assert.JSONEq(t, `{"type": "Task", "status": "in_progress"}`, string(tasks[0].Frontmatter))
	skills, err = r.ListConceptsByType(ctx, b.ID, okf.SkillType, TypedQuery{})
	require.NoError(t, err)
	assert.Equal(t, "when deploying", skills[0].Description)
}

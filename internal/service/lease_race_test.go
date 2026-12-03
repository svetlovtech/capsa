package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The lease races, interleaved by calling the steps of a transition in the
// order that hurts — no goroutines, no timing. A transition is two steps,
// the check (held) and the write (closeHeld), and a claim is two too, the
// lease statement (the repository's) and the status write (claimed). The
// invariant: a claim is one token's at a time, and nobody's write lands over
// somebody else's claim.

// 1. The holder's last check passes, another token takes the lease over,
// the holder writes its result: refused. The write is conditional on the
// lease being the writer's when it lands, not when it was checked.
func TestLeaseRaceHolderWritesAfterAClaimTookOver(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	worker, rival := token(t, svc, store.ScopeWrite), token(t, svc, store.ScopeWrite)
	_, err := svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: "tasks/a", Title: "a"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, f.slug, "tasks/a", "")
	require.NoError(t, err)
	f.expire(t, "tasks/a")

	// The holder's last check: the row is still its own, run out.
	b, c, lease, err := svc.held(t.Context(), worker, f.slug, "tasks/a")
	require.NoError(t, err)
	// Another token takes the lease over.
	again, err := svc.ClaimTask(t.Context(), rival, f.slug, "tasks/a", "")
	require.NoError(t, err)
	assert.Equal(t, rival.Name, again.Holder)

	// The first holder completes: never over the other's claim.
	_, err = svc.closeHeld(t.Context(), worker, b, c, &lease, okf.TaskDone, "", "task.complete")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), rival.Name, "the error says who holds it")
	got := f.get(t, "tasks/a")
	assert.Equal(t, okf.TaskInProgress, got.Status)
	assert.Equal(t, 2, got.Version, "done was not written")
	row, has := f.lease(t, "tasks/a")
	require.True(t, has)
	assert.Equal(t, rival.ID, row.TokenID, "and the other's claim stands")
	// Through the front door, the completion is refused too.
	_, err = svc.CompleteTask(t.Context(), worker, f.slug, "tasks/a", "")
	assert.ErrorIs(t, err, ErrForbidden)
	// The holder of the day completes it.
	_, err = svc.CompleteTask(t.Context(), rival, f.slug, "tasks/a", "")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskDone, f.get(t, "tasks/a").Status)
}

// 2. The janitor released the lease, a token claims the task, the janitor
// writes `open`: refused. The write is conditional on no lease at all.
func TestLeaseRaceJanitorWritesAfterAFreshClaim(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	worker, rival := token(t, svc, store.ScopeWrite), token(t, svc, store.ScopeWrite)
	_, err := svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: "tasks/a", Title: "a"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, f.slug, "tasks/a", "")
	require.NoError(t, err)
	f.expire(t, "tasks/a")

	// The janitor's first step: the lease row goes, the task is returned.
	stale, err := f.repo.ExpireTaskLeases(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	// A token claims the task the janitor just released.
	_, err = svc.ClaimTask(t.Context(), rival, f.slug, "tasks/a", "")
	require.NoError(t, err)
	// The janitor's write.
	ok, err := svc.releaseStale(t.Context(), stale[0])
	require.NoError(t, err)
	assert.False(t, ok, "the janitor did not write over the claim")
	got := f.get(t, "tasks/a")
	assert.Equal(t, okf.TaskInProgress, got.Status)
	assert.Equal(t, 2, got.Version)
	row, has := f.lease(t, "tasks/a")
	require.True(t, has)
	assert.Equal(t, rival.ID, row.TokenID)
	assert.Nil(t, auditOf(auditEntries(t, f.repo), "task.release", "tasks/a"), "nothing was released by the janitor")
}

// 3. A token took the lease, and the task is not as the claim read it when
// the status write comes: closed, or moved by a put — the claim is undone,
// its lease given back. A put that left the status as the claim writes it
// makes the claim's write a no-op: the claim stands.
func TestLeaseRaceClaimIsUndoneWhenTheTaskMoved(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	worker, rival := token(t, svc, store.ScopeWrite), token(t, svc, store.ScopeWrite)
	for _, path := range []string{"tasks/closed", "tasks/changed", "tasks/same"} {
		_, err := svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: path, Title: path})
		require.NoError(t, err)
		_, err = svc.ClaimTask(t.Context(), worker, f.slug, path, "")
		require.NoError(t, err)
		f.expire(t, path)
	}
	b, err := svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)

	// Closed under the claim: the previous holder's result landed after the
	// lease statement (written here as the row, since the holder's own write
	// is refused once the row is another token's).
	closed, ok, err := f.repo.ClaimTask(t.Context(), f.id(t, "tasks/closed"), rival.ID, rival.Name, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	c := f.get(t, "tasks/closed")
	done, err := setFrontmatterKeys(c.Content, map[string]string{"status": okf.TaskDone})
	require.NoError(t, err)
	_, err = f.repo.UpsertConcept(t.Context(), taskRow(b.ID, "tasks/closed", okf.TaskDone, done), "late")
	require.NoError(t, err)
	_, err = svc.claimed(t.Context(), rival, b, "tasks/closed", &closed, c.Version)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrTaskNotReady)
	assert.Contains(t, err.Error(), "done")
	_, has := f.lease(t, "tasks/closed")
	assert.False(t, has, "the claim was undone")
	for _, a := range auditEntries(t, f.repo) {
		if a.Action == "task.claim" && a.Path == "tasks/closed" {
			assert.NotEqual(t, rival.Name, a.Actor, "no transition was recorded for the undone claim")
		}
	}

	// Changed under the claim: a put of the task lands after the lease
	// statement and moves it — back to open; the claim's write expected the
	// version it read, and wants another status than the one stored.
	changed, ok, err := f.repo.ClaimTask(t.Context(), f.id(t, "tasks/changed"), rival.ID, rival.Name, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	before := f.get(t, "tasks/changed")
	reopened, err := setFrontmatterKeys(before.Content, map[string]string{"status": okf.TaskOpen})
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), worker, f.slug, "tasks/changed", reopened)
	require.NoError(t, err)
	_, err = svc.claimed(t.Context(), rival, b, "tasks/changed", &changed, before.Version)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrVersionConflict)
	stored, expected, _ := StoredVersion(err)
	assert.Equal(t, before.Version+1, stored)
	assert.Equal(t, before.Version, expected)
	_, has = f.lease(t, "tasks/changed")
	assert.False(t, has, "the claim was undone; claim it again")
	moved := f.get(t, "tasks/changed")
	assert.Equal(t, before.Version+1, moved.Version, "and the put stands")
	assert.Equal(t, okf.TaskOpen, moved.Status)

	// A put that keeps the status the claim writes: the claim's write is
	// what is stored already — a no-op, not a conflict over a version. The
	// claim stands and so does the put.
	same, ok, err := f.repo.ClaimTask(t.Context(), f.id(t, "tasks/same"), rival.ID, rival.Name, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	before = f.get(t, "tasks/same")
	_, _, err = svc.PutConcept(t.Context(), worker, f.slug, "tasks/same", before.Content+"\nmore work\n")
	require.NoError(t, err)
	_, err = svc.claimed(t.Context(), rival, b, "tasks/same", &same, before.Version)
	require.NoError(t, err)
	row, has := f.lease(t, "tasks/same")
	require.True(t, has, "the claim stands")
	assert.Equal(t, rival.ID, row.TokenID)
	kept := f.get(t, "tasks/same")
	assert.Equal(t, before.Version+1, kept.Version, "the put stands: the claim wrote no version")
	assert.Equal(t, okf.TaskInProgress, kept.Status)
	assert.Contains(t, kept.Content, "more work")
}

// 4. The whole story in its plain order: the holder renews, the lease runs
// out, the janitor writes `open`, another token claims, the first holder
// completes — refused; a late renewal is refused; the new holder completes.
func TestLeaseRaceInPlainOrder(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	worker, rival := token(t, svc, store.ScopeWrite), token(t, svc, store.ScopeWrite)
	_, err := svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: "tasks/a", Title: "a"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, f.slug, "tasks/a", "")
	require.NoError(t, err)
	_, err = svc.RenewTask(t.Context(), worker, f.slug, "tasks/a", "") // the holder's last renewal
	require.NoError(t, err)
	f.expire(t, "tasks/a")

	n, err := svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, 3, f.get(t, "tasks/a").Version)
	_, err = svc.RenewTask(t.Context(), worker, f.slug, "tasks/a", "")
	assert.ErrorIs(t, err, ErrTaskNotClaimed, "the janitor took the lease: renewing it is not possible")

	_, err = svc.ClaimTask(t.Context(), rival, f.slug, "tasks/a", "")
	require.NoError(t, err)
	_, err = svc.CompleteTask(t.Context(), worker, f.slug, "tasks/a", "")
	require.Error(t, err, "the first holder completes after the janitor and a second claim")
	assert.ErrorIs(t, err, ErrForbidden)
	assert.Equal(t, okf.TaskInProgress, f.get(t, "tasks/a").Status)
	assert.Equal(t, 4, f.get(t, "tasks/a").Version)
	_, err = svc.CompleteTask(t.Context(), rival, f.slug, "tasks/a", "")
	require.NoError(t, err)
	assert.Len(t, f.versions(t, "tasks/a"), 5, "create, claim, janitor, claim, complete: one version per change")
}

// taskRow is the stored form of a task with a status, for a write made
// around the service.
func taskRow(bundleID, conceptPath, status, content string) *store.Concept {
	return &store.Concept{BundleID: bundleID, Path: conceptPath, Type: okf.TaskType, Title: conceptPath, Status: status,
		Frontmatter: []byte(`{"type": "Task", "status": "` + status + `"}`), Body: content, Content: content, ContentHash: hash(content)}
}

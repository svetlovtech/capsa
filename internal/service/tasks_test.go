package service

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// serviceFixture is a service over the binary's store on PostgreSQL, bound to
// one bundle slug; the task tests move a lease into the past and a task into a
// status through the database the store serves.
type serviceFixture struct {
	svc  *Service
	repo store.Store
	db   *sql.DB
	slug string
}

func newServiceFixture(t *testing.T) serviceFixture {
	t.Helper()
	return newServiceFixtureIn(t, "kb", Config{})
}

func newServiceFixtureIn(t *testing.T, slug string, cfg Config) serviceFixture { //nolint:gocritic // hugeParam: a fixture's Config by value: the test's own copy
	t.Helper()
	st, db, _ := teststore.StoreOnDB(t)
	return serviceFixture{svc: New(st, nil, slog.New(slog.DiscardHandler), cfg), repo: st, db: db, slug: slug}
}

func (f serviceFixture) id(t *testing.T, conceptPath string) int64 {
	t.Helper()
	b, err := f.svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	c, err := f.repo.GetConcept(t.Context(), b.ID, conceptPath)
	require.NoError(t, err)
	return c.ID
}

// base is the fixture's bundle, as its registry row stands.
func (f serviceFixture) base(t *testing.T) *store.Bundle {
	t.Helper()
	b, err := f.svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	return b
}

// get reads a concept of the bundle.
func (f serviceFixture) get(t *testing.T, conceptPath string) *ConceptView {
	t.Helper()
	return mustGet(t, f.svc, &store.Token{Scopes: []string{store.ScopeRead}}, f.slug, conceptPath)
}

// lease is the task's lease row, and whether it has one.
func (f serviceFixture) lease(t *testing.T, conceptPath string) (store.TaskLease, bool) {
	t.Helper()
	lease, has, err := f.repo.GetTaskLease(t.Context(), f.id(t, conceptPath))
	require.NoError(t, err)
	return lease, has
}

// versions lists a task's versions, newest first.
func (f serviceFixture) versions(t *testing.T, conceptPath string) []store.Version {
	t.Helper()
	vs, err := f.repo.ListVersions(t.Context(), f.id(t, conceptPath))
	require.NoError(t, err)
	return vs
}

// expire moves a task's lease into the past: the server's clock decides a
// lease's end, so a test writes an end an hour back on the server's own clock.
func (f serviceFixture) expire(t *testing.T, conceptPath string) {
	t.Helper()
	_, err := f.db.ExecContext(t.Context(),
		`UPDATE concepts SET lease_until = now() - interval '1 hour' WHERE key = $1`,
		f.slug+"/"+conceptPath)
	require.NoError(t, err)
}

func auditEntries(t *testing.T, repo store.Store) []store.AuditEntry {
	t.Helper()
	audit, err := repo.RecentAudit(t.Context(), 1000)
	require.NoError(t, err)
	return audit
}

// auditOf finds an audit row by action and path, newest first.
func auditOf(audit []store.AuditEntry, action, conceptPath string) *store.AuditEntry {
	for i := range audit {
		if audit[i].Action == action && audit[i].Path == conceptPath {
			return &audit[i]
		}
	}
	return nil
}

func mustAudit(t *testing.T, repo store.Store, action, conceptPath string) store.AuditEntry {
	t.Helper()
	e := auditOf(auditEntries(t, repo), action, conceptPath)
	require.NotNil(t, e, "no audit row %s for %s", action, conceptPath)
	return *e
}

func mustKey(t *testing.T, raw []byte, key string) any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m[key]
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return string(raw)
}

func mustGet(t *testing.T, svc *Service, tok *store.Token, slug, conceptPath string) *ConceptView {
	t.Helper()
	v, err := svc.GetConcept(t.Context(), tok, slug, conceptPath)
	require.NoError(t, err)
	return v
}

func TestTaskCreateAndList(t *testing.T) {
	f := newServiceFixture(t)
	svc, repo := f.svc, f.repo
	writer := token(t, svc, store.ScopeWrite)
	reader := token(t, svc, store.ScopeRead)

	for name, tc := range map[string]struct {
		in   TaskInput
		want error
	}{
		"no title":            {TaskInput{}, ErrInvalidTask},
		"blank title":         {TaskInput{Title: "  "}, ErrInvalidTask},
		"absolute path":       {TaskInput{Title: "x", Path: "/abs"}, ErrInvalidTask},
		"escaping path":       {TaskInput{Title: "x", Path: fixtureDotDotX}, ErrInvalidTask},
		"reserved path":       {TaskInput{Title: "x", Path: fixtureIndex}, ErrInvalidTask},
		"escaping dependency": {TaskInput{Title: "x", DependsOn: []string{fixtureDotDotX}}, ErrInvalidTask},
		"url dependency":      {TaskInput{Title: "x", DependsOn: []string{"https://x.y/a.md"}}, ErrInvalidTask},
		"self dependency":     {TaskInput{Title: "x", DependsOn: []string{"tasks/x"}}, store.ErrNotFound},
		"unknown, no bundle":  {TaskInput{Title: "x", DependsOn: []string{"tasks/ghost"}}, ErrNoBundle},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.TaskCreate(t.Context(), writer, "kb", tc.in)
			assert.ErrorIs(t, err, tc.want)
		})
	}
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	assert.Empty(t, bundles, "a refused task creates no bundle")

	// The path is the slug of the title unless given; a dependency is normalized.
	_, err = svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "dep"})
	require.NoError(t, err)
	a, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "Deploy: the thing", Description: "Once more, with feeling",
		Body: "Run the playbook.", DependsOn: []string{"/tasks/dep.md", taskPathDep}})
	require.NoError(t, err)
	assert.Equal(t, taskPathDeployThing, a.Path)
	assert.Equal(t, 1, a.Version)
	assert.Equal(t, okf.TaskOpen, a.Status)
	assert.Equal(t, okf.TaskType, a.Type)
	assert.Contains(t, a.Content, "title: 'Deploy: the thing'\n", "a colon in a title is quoted")
	assert.Contains(t, a.Content, "x-capsa-depends-on:\n- tasks/dep\n")
	b, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Path: "work/b.md", Title: "b", DependsOn: []string{"/tasks/deploy-the-thing.md", taskPathDeployThing}})
	require.NoError(t, err)
	assert.Equal(t, workPathB, b.Path)
	assert.Contains(t, b.Content, "x-capsa-depends-on:\n- tasks/deploy-the-thing\n")
	_, err = svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "c", DependsOn: []string{workPathB}})
	require.NoError(t, err)

	// The file parses back to what went in.
	parsed, err := okf.ParseConcept(a.Path, "tasks", []byte(a.Content))
	require.NoError(t, err)
	assert.Equal(t, "Deploy: the thing", parsed.Title)
	assert.Equal(t, "Once more, with feeling", parsed.Description)
	assert.Equal(t, []string{taskPathDep}, parsed.DependsOn())
	assert.Equal(t, okf.TaskOpen, parsed.TaskStatus())
	assert.Equal(t, "Run the playbook.", strings.TrimSpace(parsed.Body))
	audit := mustAudit(t, repo, auditTaskCreate, a.Path)
	assert.Equal(t, writer.Name, audit.Actor)
	assert.Equal(t, []any{taskPathDep}, mustKey(t, audit.Detail, "depends_on"), "identifiers only")

	// The same path twice, a self-dependency, a dependency that is not a task.
	_, err = svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Path: "work/b.md", Title: "again"})
	require.ErrorIs(t, err, ErrExists)
	assert.EqualError(t, err, "capsa: already exists: path work/b — task_update it after task_claim, or another path",
		"the refusal names the two ways past an existing path")
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "tasks/notes", "---\ntype: Note\n---\n")
	require.NoError(t, err)
	_, err = svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "self", DependsOn: []string{"tasks/self"}})
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "note", DependsOn: []string{"tasks/notes"}})
	require.ErrorIs(t, err, store.ErrNotFound)

	// A task is not current knowledge: memory_list and memory_search leave it out.
	list, err := svc.ListConcepts(t.Context(), reader, "kb", "", false)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "tasks/notes", list[0].Path, "only the Note is current knowledge")
	res, err := svc.Search(t.Context(), reader, &Query{Text: "playbook", Bundle: "kb"})
	require.NoError(t, err)
	assert.Empty(t, res.Hits, "not current knowledge is not searched")
	res, err = svc.Search(t.Context(), reader, &Query{Text: "playbook", Bundle: "kb", IncludeNotCurrent: true})
	require.NoError(t, err)
	assert.Empty(t, res.Hits, "never a hit: the filter asks the type, the not-current asked for or not")

	tasks, next, err := svc.ListTasks(t.Context(), reader, "kb", TaskFilter{})
	require.NoError(t, err)
	require.Len(t, tasks, 4)
	assert.Empty(t, next)
	byPath := map[string]TaskView{}
	for _, tv := range tasks {
		byPath[tv.Path] = tv
		assert.Nil(t, tv.Lease, "nothing is claimed")
	}
	assert.Equal(t, "Deploy: the thing", byPath[taskPathDeployThing].Title)
	assert.Equal(t, []string{taskPathDep}, byPath[taskPathDeployThing].DependsOn)
	assert.Equal(t, []string{taskPathDep}, byPath[taskPathDeployThing].BlockedBy, "dep is open: a waits for it")
	assert.False(t, byPath[taskPathDeployThing].Ready)
	assert.True(t, byPath[taskPathDep].Ready, "open, nothing to wait for, no lease")
	assert.Equal(t, []string{taskPathDeployThing}, byPath[workPathB].DependsOn)
	assert.Equal(t, []string{taskPathDeployThing}, byPath[workPathB].BlockedBy)
	assert.False(t, byPath[workPathB].Ready)
	// With the board's order: a task whose file named no rank carries the
	// instant of its creation.
	assert.Greater(t, byPath[taskPathC].Rank, int64(1_000_000_000_000), "the default rank is the creation's instant")
	assert.JSONEq(t, `{"path":"tasks/c","title":"c","status":"open","version":1,"rank":`+strconv.FormatInt(byPath[taskPathC].Rank, 10)+`,"depends_on":["work/b"],"blocked_by":["work/b"],"ready":false,"notes":0}`,
		mustJSON(t, byPath[taskPathC]), "depends_on and blocked_by are arrays; the lease is absent when there is none")

	// Filters and the cursor.
	tasks, next, err = svc.ListTasks(t.Context(), reader, "kb", TaskFilter{Status: okf.TaskOpen, Prefix: "work"})
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, workPathB, tasks[0].Path)
	assert.Empty(t, next)
	tasks, _, err = svc.ListTasks(t.Context(), reader, "kb", TaskFilter{Status: okf.TaskDone})
	require.NoError(t, err)
	assert.Empty(t, tasks)
	_, _, err = svc.ListTasks(t.Context(), reader, "kb", TaskFilter{Status: okf.StatusStable})
	require.ErrorIs(t, err, ErrInvalidTask, "the filter is the task vocabulary")
	_, _, err = svc.ListTasks(t.Context(), reader, "kb", TaskFilter{Prefix: fixtureDotDotX})
	require.ErrorIs(t, err, ErrInvalidTask)
	var pages []string
	cursor := ""
	for range 4 {
		tasks, cursor, err = svc.ListTasks(t.Context(), reader, "kb", TaskFilter{Limit: 2, Cursor: cursor})
		require.NoError(t, err)
		for _, tv := range tasks {
			pages = append(pages, tv.Path)
		}
		if cursor == "" {
			break
		}
	}
	assert.Equal(t, []string{taskPathC, taskPathDep, taskPathDeployThing, workPathB}, pages, "path order, two per page, the cursor continues after the last one")

	// The listing: depends_on one way, blocks the other — computed, never stored.
	// A neighbour carries the title and the type of the concept it leads to.
	nbOf := func(path, kind string, out bool) store.Neighbor {
		v := mustGet(t, svc, reader, "kb", path)
		return store.Neighbor{Path: path, Type: v.Type, Title: v.Title, Kind: kind, Out: out}
	}
	assert.ElementsMatch(t, []store.Neighbor{
		nbOf(taskPathDeployThing, okf.EdgeDependsOn, true), // b waits for a
		nbOf(taskPathC, okf.EdgeDependsOn, false),          // c waits for b: b blocks c
	}, mustGet(t, svc, reader, "kb", workPathB).Neighbors)
	assert.ElementsMatch(t, []store.Neighbor{
		nbOf(taskPathDep, okf.EdgeDependsOn, true),
		nbOf(workPathB, okf.EdgeDependsOn, false),
	}, mustGet(t, svc, reader, "kb", taskPathDeployThing).Neighbors)
}

// The transitions, one task at a time: claim, renew, complete, fail,
// release — and every refusal on the way.
func TestTaskLifecycle(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 10 * time.Minute})
	svc, repo := f.svc, f.repo
	worker := token(t, svc, store.ScopeWrite)
	rival := token(t, svc, store.ScopeWrite)
	for _, p := range []string{taskPathA, taskPathB, taskPathC, "tasks/free"} {
		_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: p, Title: p, Body: "do " + p})
		require.NoError(t, err)
	}
	for p, dep := range map[string]string{taskPathB: taskPathA, taskPathC: taskPathB} {
		_, _, err := svc.PutConcept(t.Context(), worker, "kb", p, "---\ntype: Task\ntitle: "+p+"\nstatus: open\nx-capsa-depends-on: "+dep+"\n---\ndo "+p+"\n")
		require.NoError(t, err)
	}

	// A blocked task is not claimable, and the error says why.
	_, err := svc.ClaimTask(t.Context(), worker, "kb", taskPathC, "")
	require.ErrorIs(t, err, ErrTaskNotReady)
	assert.Contains(t, err.Error(), taskPathB)

	// The queue hands out the first ready task in path order; the claim is a
	// version with the lease on it.
	claimed, err := svc.ClaimNextTask(t.Context(), worker, "kb", "", "")
	require.NoError(t, err)
	require.NotNil(t, claimed)
	assert.Equal(t, taskPathA, claimed.Path)
	assert.Equal(t, okf.TaskInProgress, claimed.Status)
	assert.Equal(t, 2, claimed.Version)
	assert.Equal(t, worker.Name, claimed.Holder, "the holder is the token's name unless given")
	assert.WithinDuration(t, time.Now().Add(10*time.Minute), claimed.LeaseExpiresAt, time.Minute)
	assert.Contains(t, claimed.Content, "status: in_progress\n")
	assert.Equal(t, 2, f.versions(t, taskPathA)[0].Version)
	assert.Equal(t, worker.Name, f.versions(t, taskPathA)[0].Actor, "the version records who claimed")
	lease := mustAudit(t, repo, auditTaskClaim, taskPathA)
	assert.Equal(t, worker.Name, lease.Actor)
	assert.Equal(t, worker.Name, mustKey(t, lease.Detail, "holder"))

	// Under a prefix that matches only blocked or held tasks, the queue has nothing.
	for _, prefix := range []string{taskPathA, taskPathB, taskPathC} {
		next, err := svc.ClaimNextTask(t.Context(), worker, "kb", prefix, "")
		require.NoError(t, err, prefix)
		assert.Nil(t, next, "%s: a is held, b waits for a, c waits for b", prefix)
	}
	_, err = svc.ClaimTask(t.Context(), worker, "kb", taskPathC, "")
	require.ErrorIs(t, err, ErrTaskNotReady)
	_, err = svc.ClaimNextTask(t.Context(), worker, "kb", fixtureDotDotX, "")
	require.ErrorIs(t, err, ErrInvalidTask)
	_, err = svc.ClaimTask(t.Context(), rival, "kb", taskPathA, "")
	require.ErrorIs(t, err, ErrTaskClaimed, "a live lease is someone's")
	for name, call := range map[string]func(tok *store.Token) error{
		fixtureRenew: func(tok *store.Token) error {
			_, err := svc.RenewTask(t.Context(), tok, "kb", taskPathA)
			return err
		},
		fixtureComplete: func(tok *store.Token) error {
			_, err := svc.CompleteTask(t.Context(), tok, "kb", taskPathA)
			return err
		},
		fixtureFail: func(tok *store.Token) error {
			_, err := svc.FailTask(t.Context(), tok, "kb", taskPathA, "x")
			return err
		},
		fixtureRelease: func(tok *store.Token) error {
			_, err := svc.ReleaseTask(t.Context(), tok, "kb", taskPathA)
			return err
		},
	} {
		t.Run("rival cannot "+name, func(t *testing.T) {
			assert.ErrorIs(t, call(rival), ErrForbidden, "another token, even in the same bundle")
		})
	}
	tasks, _, err := svc.ListTasks(t.Context(), worker, "kb", TaskFilter{Status: okf.TaskInProgress, Prefix: taskPathA})
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	require.NotNil(t, tasks[0].Lease, "a listing shows the live lease")
	assert.Equal(t, worker.Name, tasks[0].Lease.Holder)
	assert.False(t, tasks[0].Ready)

	// Renewal extends the lease and writes no version.
	renewed, err := svc.RenewTask(t.Context(), worker, "kb", taskPathA)
	require.NoError(t, err)
	assert.Equal(t, 2, renewed.Version, "no version bump")
	assert.Equal(t, worker.Name, renewed.Holder)
	assert.WithinDuration(t, time.Now().Add(10*time.Minute), renewed.LeaseExpiresAt, time.Minute)
	row, has := f.lease(t, taskPathA)
	require.True(t, has)
	assert.Equal(t, worker.ID, row.TokenID, "the token is the authority")

	// A task that was never claimed cannot be renewed, closed or released.
	for name, call := range map[string]func() error{
		fixtureRenew: func() error { _, err := svc.RenewTask(t.Context(), worker, "kb", "tasks/free"); return err },
		fixtureComplete: func() error {
			_, err := svc.CompleteTask(t.Context(), worker, "kb", "tasks/free")
			return err
		},
		fixtureRelease: func() error { _, err := svc.ReleaseTask(t.Context(), worker, "kb", "tasks/free"); return err },
		fixtureFail: func() error {
			_, err := svc.FailTask(t.Context(), worker, "kb", "tasks/free", "x")
			return err
		},
	} {
		t.Run("unclaimed "+name, func(t *testing.T) {
			assert.ErrorIs(t, call(), ErrTaskNotClaimed)
		})
	}
	// A concept that is not a task, and a task that does not exist.
	_, _, err = svc.PutConcept(t.Context(), worker, "kb", "notes/x", "---\ntype: Note\n---\n")
	require.NoError(t, err)
	for name, call := range map[string]func() error{
		fixtureClaim:    func() error { _, err := svc.ClaimTask(t.Context(), worker, "kb", "notes/x", ""); return err },
		fixtureRenew:    func() error { _, err := svc.RenewTask(t.Context(), worker, "kb", "notes/x"); return err },
		fixtureComplete: func() error { _, err := svc.CompleteTask(t.Context(), worker, "kb", "notes/x"); return err },
		fixtureFail:     func() error { _, err := svc.FailTask(t.Context(), worker, "kb", "notes/x", "x"); return err },
		fixtureRelease:  func() error { _, err := svc.ReleaseTask(t.Context(), worker, "kb", "notes/x"); return err },
	} {
		t.Run("not a task "+name, func(t *testing.T) {
			assert.ErrorIs(t, call(), ErrNotATask)
		})
	}
	_, err = svc.ClaimTask(t.Context(), worker, "kb", "tasks/ghost", "")
	require.ErrorIs(t, err, store.ErrNotFound)

	// Fail with a reason: the outcome is in the body, the lease is gone.
	failed, err := svc.FailTask(t.Context(), worker, "kb", taskPathA, "The API answered 503 three times.")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskFailed, failed.Status)
	assert.Equal(t, 3, failed.Version)
	assert.Contains(t, failed.Content, "status: failed\n")
	assert.True(t, strings.HasSuffix(failed.Content, "## Outcome\n\nThe API answered 503 three times.\n"), failed.Content)
	_, has = f.lease(t, taskPathA)
	assert.False(t, has, "the lease is released")
	failure := mustAudit(t, repo, auditTaskFail, taskPathA)
	assert.EqualValues(t, 3, mustKey(t, failure.Detail, "version"))
	// The row carries the lease's identifiers alone: its keys are named - never a reason's, a title's or a body's - and its
	// values are asked for the reason's words. (The reason's digits are not: the holder's name may hold the same digits.)
	var failureDetail map[string]any
	require.NoError(t, json.Unmarshal(failure.Detail, &failureDetail))
	failureKeys := make([]string, 0, len(failureDetail))
	for key := range failureDetail {
		failureKeys = append(failureKeys, key)
	}
	assert.ElementsMatch(t, []string{"hash", "holder", "changed", "created", "version", "expected_version"}, failureKeys,
		"the audit row of a failed task carries identifiers alone")
	assert.NotContains(t, string(failure.Detail), "The API answered", "a reason is content: it never reaches the audit log")
	// A closed task is not claimable; only done satisfies a dependency.
	_, err = svc.ClaimTask(t.Context(), worker, "kb", taskPathA, "")
	require.ErrorIs(t, err, ErrTaskNotReady)
	next, err := svc.ClaimNextTask(t.Context(), worker, "kb", "tasks/", "")
	require.NoError(t, err)
	require.NotNil(t, next)
	assert.Equal(t, "tasks/free", next.Path, "b and c stay blocked by the failed a; free is the only one left")

	// The queue's claim carries the token's name.
	assert.Equal(t, worker.Name, next.Holder)
	_, err = svc.ReleaseTask(t.Context(), worker, "kb", "tasks/free")
	require.NoError(t, err)
	// A holder is a bounded identifier; a refused claim changes nothing.
	_, err = svc.ClaimTask(t.Context(), worker, "kb", "tasks/free", strings.Repeat("h", maxHolder+1))
	require.ErrorIs(t, err, ErrInvalidTask)
	assert.Equal(t, okf.TaskOpen, f.get(t, "tasks/free").Status)
	// A claim by name, with a path in its ".md" form and a holder of one's own.
	claimed, err = svc.ClaimTask(t.Context(), worker, "kb", "tasks/free.md", "worker-7")
	require.NoError(t, err)
	assert.Equal(t, "tasks/free", claimed.Path)
	assert.Equal(t, "worker-7", claimed.Holder)

	// Release: back to open, the lease gone, the queue's again.
	released, err := svc.ReleaseTask(t.Context(), worker, "kb", "tasks/free")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskOpen, released.Status)
	assert.Equal(t, 5, released.Version, "create, queue claim, release, claim, release")
	_, has = f.lease(t, "tasks/free")
	assert.False(t, has)
	assert.Equal(t, "worker-7", mustKey(t, mustAudit(t, repo, auditTaskRelease, "tasks/free").Detail, "holder"))
	claimed, err = svc.ClaimNextTask(t.Context(), worker, "kb", "tasks/free", "")
	require.NoError(t, err)
	require.NotNil(t, claimed)
	assert.Equal(t, "tasks/free", claimed.Path)
	assert.Equal(t, 6, claimed.Version, "one version per transition")

	// Complete: done, no outcome section, the lease gone.
	done, err := svc.CompleteTask(t.Context(), worker, "kb", "tasks/free")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskDone, done.Status)
	assert.Equal(t, 7, done.Version)
	assert.NotContains(t, done.Content, "## Outcome")
	_, has = f.lease(t, "tasks/free")
	assert.False(t, has)
	assert.Len(t, f.versions(t, "tasks/free"), 7, "the history is one row per transition")
	_, err = svc.ReleaseTask(t.Context(), worker, "kb", "tasks/free")
	require.ErrorIs(t, err, ErrTaskNotClaimed, "a closed task has no lease to release")

	// Audit: every transition once, with identifiers only.
	actions := map[string]int{}
	for _, a := range auditEntries(t, repo) {
		actions[a.Action]++
	}
	assert.Equal(t, 4, actions[auditTaskCreate])
	assert.Equal(t, 4, actions[auditTaskClaim])
	assert.Equal(t, 1, actions[auditTaskFail])
	assert.Equal(t, 2, actions[auditTaskRelease])
	assert.Equal(t, 1, actions[auditTaskComplete])
	assert.Equal(t, 0, actions["task.renew"], "a renewal is not a transition")
}

// A holder is bounded in characters, as the refusal and the schema say: a letter of two bytes is
// one. Both doors of a claim take a hundred such letters and store the name whole — the lease, the
// task's view and the audit row — and one letter more writes nothing.
func TestTaskHolderIsBoundedInCharacters(t *testing.T) {
	f := newServiceFixture(t)
	svc, repo := f.svc, f.repo
	worker := token(t, svc, store.ScopeWrite)
	for _, p := range []string{"tasks/a", "tasks/b", "tasks/c"} {
		_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: p, Title: p, Body: "do " + p})
		require.NoError(t, err)
	}
	holder := strings.Repeat("я", maxHolder)
	require.Len(t, []byte(holder), 2*maxHolder, "the fixture: a letter of two bytes")

	claimed, err := svc.ClaimTask(t.Context(), worker, "kb", "tasks/a", holder)
	require.NoError(t, err)
	assert.Equal(t, holder, claimed.Holder, "the claim answers the name whole")
	lease, has := f.lease(t, "tasks/a")
	require.True(t, has)
	assert.Equal(t, holder, lease.Holder, "the lease carries it whole")
	assert.Equal(t, holder, mustKey(t, mustAudit(t, repo, auditTaskClaim, "tasks/a").Detail, "holder"), "and the audit row names it")

	next, err := svc.ClaimNextTask(t.Context(), worker, "kb", "tasks/", holder)
	require.NoError(t, err)
	require.NotNil(t, next)
	assert.Equal(t, "tasks/b", next.Path)
	assert.Equal(t, holder, next.Holder)
	lease, has = f.lease(t, "tasks/b")
	require.True(t, has)
	assert.Equal(t, holder, lease.Holder)
	assert.Equal(t, holder, mustKey(t, mustAudit(t, repo, auditTaskClaim, "tasks/b").Detail, "holder"))

	// The task's view: the listing shows the lease's holder whole.
	tasks, _, err := svc.ListTasks(t.Context(), worker, "kb", TaskFilter{Status: okf.TaskInProgress})
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	for _, view := range tasks {
		require.NotNil(t, view.Lease, view.Path)
		assert.Equal(t, holder, view.Lease.Holder, view.Path)
	}

	// One letter more: refused at both doors, and nothing is written.
	rows := len(auditEntries(t, repo))
	long := strings.Repeat("я", maxHolder+1)
	_, err = svc.ClaimTask(t.Context(), worker, "kb", "tasks/c", long)
	require.ErrorIs(t, err, ErrInvalidTask)
	assert.Contains(t, err.Error(), "holder is at most 100 characters")
	_, err = svc.ClaimNextTask(t.Context(), worker, "kb", "tasks/", long)
	require.ErrorIs(t, err, ErrInvalidTask)
	view := f.get(t, "tasks/c")
	assert.Equal(t, okf.TaskOpen, view.Status)
	assert.Equal(t, 1, view.Version, "no version is written")
	_, has = f.lease(t, "tasks/c")
	assert.False(t, has, "no lease is taken")
	assert.Len(t, auditEntries(t, repo), rows, "a refused claim writes no audit row")
}

// A worker dies: its lease runs out and the janitor writes the task back to
// open, as a version of janitorActor. A task never stays in_progress because
// nobody is left to close it.
func TestTaskJanitor(t *testing.T) {
	f := newServiceFixture(t)
	svc, repo := f.svc, f.repo
	worker := token(t, svc, store.ScopeWrite)
	for _, p := range []string{taskPathA, taskPathB, "tasks/zombie"} {
		_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: p, Title: p})
		require.NoError(t, err)
	}
	n, err := svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Zero(t, n, "nothing claimed, nothing stale")

	for p, holder := range map[string]string{taskPathA: "w-a", taskPathB: "w-b"} {
		_, err := svc.ClaimTask(t.Context(), worker, "kb", p, holder)
		require.NoError(t, err)
	}
	n, err = svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Zero(t, n, "a live lease is left alone")
	// A zombie: in_progress through a plain put, no lease at all.
	_, _, err = svc.PutConcept(t.Context(), worker, "kb", "tasks/zombie", "---\ntype: Task\ntitle: zombie\nstatus: in_progress\n---\nwork\n")
	require.NoError(t, err)

	f.expire(t, taskPathA)
	n, err = svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the expired lease and the one that never existed")

	got := f.get(t, taskPathA)
	assert.Equal(t, okf.TaskOpen, got.Status)
	assert.Equal(t, 3, got.Version, "open, in_progress, open: the claim and the release are the history")
	vs := f.versions(t, taskPathA)
	assert.Equal(t, janitorActor, vs[0].Actor, "the version row names the process")
	assert.Equal(t, worker.Name, vs[1].Actor, "the claim before it")
	assert.Contains(t, vs[0].Content, "status: open\n")
	got = f.get(t, "tasks/zombie")
	assert.Equal(t, okf.TaskOpen, got.Status)
	assert.Equal(t, janitorActor, f.versions(t, "tasks/zombie")[0].Actor)
	got = f.get(t, taskPathB)
	assert.Equal(t, okf.TaskInProgress, got.Status, "a live lease is untouched")
	_, has := f.lease(t, taskPathA)
	assert.False(t, has, "the lease row is gone")

	audit := mustAudit(t, repo, auditTaskRelease, taskPathA)
	assert.Equal(t, janitorActor, audit.Actor)
	assert.Equal(t, "w-a", mustKey(t, audit.Detail, "holder"), "who lost it")
	assert.Equal(t, "lease_expired", mustKey(t, audit.Detail, "reason"))
	assert.Equal(t, janitorActor, mustAudit(t, repo, auditTaskRelease, "tasks/zombie").Actor)

	n, err = svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Zero(t, n, "once is enough")

	// Released, a is the queue's again; b is still held.
	claimed, err := svc.ClaimNextTask(t.Context(), worker, "kb", "", "")
	require.NoError(t, err)
	require.NotNil(t, claimed)
	assert.Equal(t, taskPathA, claimed.Path)

	// b's lease runs out: its holder cannot renew it any more, but work that is done
	// can still be recorded until someone else takes the task.
	f.expire(t, taskPathB)
	_, err = svc.RenewTask(t.Context(), worker, "kb", taskPathB)
	require.ErrorIs(t, err, ErrLeaseExpired)
	assert.Contains(t, err.Error(), "claim it again")
	done, err := svc.CompleteTask(t.Context(), worker, "kb", taskPathB)
	require.NoError(t, err)
	assert.Equal(t, okf.TaskDone, done.Status)
}

// Bundle restriction on every task path: a foreign bundle answers as not
// found, a read and a write alike.
func TestTaskBundleRestriction(t *testing.T) {
	f := newServiceFixtureIn(t, fixtureAlpha, Config{})
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	for _, slug := range []string{fixtureAlpha, fixtureBeta} {
		_, err := svc.TaskCreate(t.Context(), writer, slug, TaskInput{Title: "one"})
		require.NoError(t, err)
	}
	_, restricted, err := svc.tokens.CreateToken(t.Context(), "admin", "alpha-only", []string{store.ScopeRead, store.ScopeWrite}, []string{fixtureAlpha})
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		call func(tok *store.Token) error
		want error
	}{
		fixtureList: {func(tok *store.Token) error {
			_, _, err := svc.ListTasks(t.Context(), tok, fixtureBeta, TaskFilter{})
			return err
		}, ErrNoBundle},
		fixtureGet: {func(tok *store.Token) error {
			_, err := svc.GetConcept(t.Context(), tok, fixtureBeta, "tasks/one")
			return err
		}, ErrNoBundle},
		"create": {func(tok *store.Token) error {
			_, err := svc.TaskCreate(t.Context(), tok, fixtureBeta, TaskInput{Title: "x"})
			return err
		}, ErrNoBundle},
		fixtureClaim: {func(tok *store.Token) error {
			_, err := svc.ClaimTask(t.Context(), tok, fixtureBeta, "tasks/one", "")
			return err
		}, ErrNoBundle},
		"next": {func(tok *store.Token) error {
			_, err := svc.ClaimNextTask(t.Context(), tok, fixtureBeta, "", "")
			return err
		}, ErrNoBundle},
		fixtureRenew: {func(tok *store.Token) error {
			_, err := svc.RenewTask(t.Context(), tok, fixtureBeta, "tasks/one")
			return err
		}, ErrNoBundle},
		fixtureComplete: {func(tok *store.Token) error {
			_, err := svc.CompleteTask(t.Context(), tok, fixtureBeta, "tasks/one")
			return err
		}, ErrNoBundle},
		fixtureRelease: {func(tok *store.Token) error {
			_, err := svc.ReleaseTask(t.Context(), tok, fixtureBeta, "tasks/one")
			return err
		}, ErrNoBundle},
		fixturePut: {func(tok *store.Token) error {
			_, _, err := svc.PutConcept(t.Context(), tok, fixtureBeta, "tasks/one", "---\ntype: Task\n---\n")
			return err
		}, ErrNoBundle},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, tc.call(restricted), tc.want)
		})
	}
	// Its own bundle is open to it.
	tasks, _, err := svc.ListTasks(t.Context(), restricted, fixtureAlpha, TaskFilter{})
	require.NoError(t, err)
	assert.Len(t, tasks, 1)
	claimed, err := svc.ClaimTask(t.Context(), restricted, fixtureAlpha, "tasks/one", "")
	require.NoError(t, err)
	assert.Equal(t, "tasks/one", claimed.Path)
	// An unknown bundle is not created by a claim or a listing.
	_, err = svc.ClaimNextTask(t.Context(), writer, "ghost", "", "")
	require.ErrorIs(t, err, ErrNoBundle)
	_, _, err = svc.ListTasks(t.Context(), writer, "ghost", TaskFilter{})
	require.ErrorIs(t, err, ErrNoBundle)
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	assert.Len(t, bundles, 2)
}

// withoutRank takes the rank line out of an exported task and gives the rank
// it named: a task is exported exactly as stored but for that one line.
func withoutRank(t *testing.T, text string) (body string, rank int64) {
	t.Helper()
	var rest strings.Builder
	lines := 0
	for _, line := range strings.SplitAfter(text, "\n") {
		if v, ok := strings.CutPrefix(line, okf.RankKey+": "); ok {
			var err error
			rank, err = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			require.NoError(t, err)
			lines++
			continue
		}
		rest.WriteString(line)
	}
	require.Equal(t, 1, lines, "one rank line on an exported task")
	return rest.String(), rank
}

// Export writes a task exactly as stored, extension key included, and its rank
// as `x-capsa-rank` on every task, so that the board's order survives the round
// trip; a file written without the key gains the line once.
func TestTaskExportRoundTrip(t *testing.T) {
	f := newServiceFixtureIn(t, "rt", Config{})
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	const (
		a = "---\ntype: Task\ntitle: a\nx-capsa-depends-on: [/tasks/b.md, tasks/c]\n---\nwork\n"
		b = "---\ntype: Task\ntitle: b\n---\n"
		c = "---\ntype: Task\nx-capsa-depends-on: tasks/b\n---\n"
	)
	files := map[string]string{"tasks/a.md": a, "tasks/b.md": b, "tasks/c.md": c}
	root := writeFiles(t, files)
	_, err := svc.ImportBundle(t.Context(), "import", root, "rt", false, false)
	require.NoError(t, err)
	out := t.TempDir()
	n, err := svc.ExportBundle(t.Context(), "rt", out, false)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	ranks := map[string]int64{}
	for rel, want := range files {
		raw, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(rel)))
		require.NoError(t, err)
		body, rank := withoutRank(t, string(raw))
		assert.Equal(t, want, body, rel, "exactly as written but for the rank line: a leading slash, a .md suffix")
		assert.Greater(t, rank, int64(1_000_000_000_000), rel, "a task written without a rank is exported with the instant of its creation")
		ranks[rel] = rank
	}
	// The files gained the key: each task is written once more, its rank kept.
	st, err := svc.ImportBundle(t.Context(), "import", out, "rt", false, false)
	require.NoError(t, err)
	assert.Equal(t, 3, st.Updated, "a task whose file named no rank is rewritten with the key")
	assert.Zero(t, st.Unchanged)
	// From now on the export is stable and the round trip changes nothing.
	out2 := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "rt", out2, false)
	require.NoError(t, err)
	for rel := range files {
		again, err := os.ReadFile(filepath.Join(out2, filepath.FromSlash(rel)))
		require.NoError(t, err)
		first, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(rel)))
		require.NoError(t, err)
		_, rank := withoutRank(t, string(again))
		assert.Equal(t, string(first), string(again), rel, "the same bytes on a second export")
		assert.Equal(t, ranks[rel], rank, rel, "the rank is kept")
	}
	st, err = svc.ImportBundle(t.Context(), "import", out2, "rt", false, false)
	require.NoError(t, err)
	assert.Equal(t, 3, st.Unchanged, "a task with its extension keys round-trips")

	// A task created through the service is exported the same way.
	v, err := svc.TaskCreate(t.Context(), writer, "rt", TaskInput{Title: "created", DependsOn: []string{"/tasks/c.md"}})
	require.NoError(t, err)
	out3 := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "rt", out3, false)
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(out3, filepath.FromSlash(v.Path+".md")))
	require.NoError(t, err)
	body, _ := withoutRank(t, string(raw))
	assert.Equal(t, v.Content, body, "as stored, but for the rank line")
	assert.Contains(t, body, "x-capsa-depends-on:\n- tasks/c\n")
}

func TestTitleSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Deploy the thing":       "deploy-the-thing",
		"  Fix  DB -- now!  ":    "fix-db-now",
		"API v2: retry 503s":     "api-v2-retry-503s",
		"UPPER_case":             "upper-case",
		"A":                      "a",
		strings.Repeat("w", 100): strings.Repeat("w", 60),
	} {
		got := titleSlug(in)
		assert.Equal(t, want, got, in)
		require.NoError(t, validatePath("tasks/"+got))
	}
	// No ASCII letter or digit: a digest of the title, so the same title
	// always gives the same path.
	for _, in := range []string{"---", "Аренда квартир", ""} {
		assert.Regexp(t, `^task-[0-9a-f]{8}$`, titleSlug(in), in)
	}
	assert.NotEqual(t, titleSlug("Аренда квартир"), titleSlug("Аренда"))
}

func TestTaskFileYAML(t *testing.T) {
	for name, title := range map[string]string{
		fixturePlain: "simple", "colon": "Deploy: now", "quote": `it's "quoted"`, "newline": "line one\nline two",
		"number": "2026-01-02", "boolean": "true", "null": "null", "list-like": "[a, b]", "hash": "# not a comment",
		"russian": "Аренда квартир", "dash line": "- item", "percent": "%YAML", "ampersand": "a & b",
		"trailing space": "ends with space ", "multiline description": "x",
	} {
		t.Run(name, func(t *testing.T) {
			desc := "when to use " + title
			if title == "multiline description" {
				desc = "line one\nline two"
			}
			content := taskFile(title, desc, []string{taskPathA}, "do it", "")
			c, err := okf.ParseConcept("tasks/x", "tasks", []byte(content))
			require.NoError(t, err, content)
			assert.Equal(t, strings.TrimSpace(title), c.Title, "the parser trims, as for any frontmatter value")
			assert.Equal(t, strings.TrimSpace(desc), c.Description)
			assert.Equal(t, okf.TaskOpen, c.TaskStatus())
			assert.Equal(t, []string{taskPathA}, c.DependsOn())
			assert.Equal(t, "do it", strings.TrimSpace(c.Body))
			assert.True(t, strings.HasPrefix(content, "---\ntype: Task\n"), content)
		})
	}
	// No body, no dependencies, no description.
	content := taskFile("t", "", nil, "  ", "")
	c, err := okf.ParseConcept("tasks/x", "", []byte(content))
	require.NoError(t, err)
	assert.Empty(t, c.Body)
	assert.Nil(t, c.DependsOn())
	assert.Empty(t, c.Description)
	assert.NotContains(t, content, okf.DependsOnKey)
	assert.NotContains(t, content, "description")
	assert.Equal(t, "---\ntype: Task\ntitle: t\nstatus: open\n---\n", content)
}

func TestSetOutcome(t *testing.T) {
	for name, tc := range map[string]struct {
		content, text, want string
	}{
		"appended":              {"---\ntype: Task\n---\n# Work\n\ndo it\n", "it broke", "---\ntype: Task\n---\n# Work\n\ndo it\n\n## Outcome\n\nit broke\n"},
		"empty body":            {"---\ntype: Task\n---\n", fixtureDone, "---\ntype: Task\n---\n\n## Outcome\n\ndone\n"},
		"replaced":              {"---\ntype: Task\n---\n## Outcome\n\nold\n\n## Notes\n\nkeep\n", fixtureNew, "---\ntype: Task\n---\n## Outcome\n\nnew\n\n## Notes\n\nkeep\n"},
		"replaced to the end":   {"---\ntype: Task\n---\nwork\n\n## Outcome\n\nold\n### detail\n\nmore\n", fixtureNew, "---\ntype: Task\n---\nwork\n\n## Outcome\n\nnew\n"},
		"stops at h1":           {"---\ntype: Task\n---\n## Outcome\n\nold\n# Next\n\ntext\n", fixtureNew, "---\ntype: Task\n---\n## Outcome\n\nnew\n\n# Next\n\ntext\n"},
		"heading in a fence":    {"---\ntype: Task\n---\n## Outcome\n\nold\n```\n# not a heading\n```\nafter\n", fixtureNew, "---\ntype: Task\n---\n## Outcome\n\nnew\n"},
		"a blank line is added": {"---\ntype: Task\n---\n## Outcome\nold\n## Next\n", fixtureNew, "---\ntype: Task\n---\n## Outcome\n\nnew\n\n## Next\n"},
		"empty text is a no-op": {"---\ntype: Task\n---\nbody\n", "  ", "---\ntype: Task\n---\nbody\n"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := setOutcome(tc.content, tc.text)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			if strings.TrimSpace(tc.text) != "" {
				c, err := okf.ParseConcept("tasks/x", "", []byte(got))
				require.NoError(t, err)
				assert.Contains(t, c.Body, "## Outcome\n\n"+tc.text)
			}
		})
	}
	_, err := setOutcome("no frontmatter", "x")
	require.ErrorIs(t, err, ErrInvalidConcept)
	// Two Outcome headings: writing the reason under the first would be a
	// guess. Refused, and the file is not returned.
	_, err = setOutcome("---\ntype: Task\n---\n## Outcome\n\none\n\n## Notes\n\nx\n\n## Outcome\n\ntwo\n", "why")
	require.ErrorIs(t, err, ErrInvalidTask)
	assert.Contains(t, err.Error(), "2 sections named Outcome")
}

// A body with two `## Outcome` sections is refused alike by the failure that writes the reason
// and by the editor that replaces the work: the same error, the same words.
func TestTwoOutcomeSectionsAreRefusedAlike(t *testing.T) {
	two := "## Outcome\n\none\n\n## Outcome\n\ntwo\n"
	stored := "---\ntype: Task\n---\n" + two
	_, err := setOutcome(stored, "why")
	require.ErrorIs(t, err, ErrInvalidTask)
	refusal := err.Error()
	_, err = editTaskBody(stored, two)
	require.ErrorIs(t, err, ErrInvalidTask)
	assert.Equal(t, refusal, err.Error())
	// One section stands.
	_, err = editTaskBody("---\ntype: Task\n---\n## Outcome\n\nold\n", strings.TrimSuffix(two, "## Outcome\n\ntwo\n")+"done")
	require.NoError(t, err)
}

// The dependencies' block is one text: a new task's file and an edit of a stored task hold the same
// lines for one list, and an edit keeps its file's line break.
func TestDependenciesBlockBytes(t *testing.T) {
	deps := []string{"tasks/a", "tasks/b: c", "tasks/d e"}
	file := taskFile("t", "", deps, "", "")
	i := strings.Index(file, okf.DependsOnKey+":")
	require.Positive(t, i)
	block := strings.TrimSuffix(file[i:], "---\n")
	assert.Equal(t, "x-capsa-depends-on:\n- tasks/a\n- 'tasks/b: c'\n- tasks/d e\n", block)

	// A task without the key gets the block right after `type:`.
	got, err := dependsOnLines("---\ntype: Task\ntitle: t\n---\nbody\n", deps)
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Task\n"+block+"title: t\n---\nbody\n", got)

	// An old block is replaced, its items included.
	got, err = dependsOnLines("---\ntype: Task\nx-capsa-depends-on:\n- old\n- older\nstatus: open\n---\n", deps)
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Task\n"+block+"status: open\n---\n", got)

	// No dependencies: the block goes.
	got, err = dependsOnLines("---\ntype: Task\nx-capsa-depends-on:\n- old\nstatus: open\n---\n", nil)
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Task\nstatus: open\n---\n", got)

	// A file with CRLF keeps it.
	got, err = dependsOnLines("---\r\ntype: Task\r\ntitle: t\r\n---\r\n", []string{"tasks/a"})
	require.NoError(t, err)
	assert.Equal(t, "---\r\ntype: Task\r\nx-capsa-depends-on:\r\n- tasks/a\r\ntitle: t\r\n---\r\n", got)
}

// The editor replaces the work as the file holds it: the frontmatter as it is, the body trimmed,
// with the file's own line break.
func TestEditTaskBodyBytes(t *testing.T) {
	got, err := editTaskBody("---\ntype: Task\nstatus: open\n---\n## Outcome\n\nold\n", "  work\n\n## Outcome\n\nwhy  ")
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Task\nstatus: open\n---\n\nwork\n\n## Outcome\n\nwhy\n", got)

	// An empty body leaves the frontmatter alone.
	got, err = editTaskBody("---\ntype: Task\n---\nold\r\n", " \n")
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Task\n---\n", got)

	// CRLF.
	got, err = editTaskBody("---\r\ntype: Task\r\n---\r\nold\r\n", "new")
	require.NoError(t, err)
	assert.Equal(t, "---\r\ntype: Task\r\n---\r\n\r\nnew\r\n", got)

	// A file without frontmatter is refused.
	_, err = editTaskBody("no frontmatter", "new")
	require.ErrorIs(t, err, ErrInvalidConcept)
}

// The claim is two steps. When the status write fails after the lease is taken,
// the lease is given back. The failure is deterministic: a row whose file lost
// its `type` reads back as a task — and is refused by the writer.
func TestTaskClaimIsUndoneWhenTheWriteFails(t *testing.T) {
	f := newServiceFixture(t)
	svc, repo := f.svc, f.repo
	writer := token(t, svc, store.ScopeWrite)
	v, err := svc.TaskCreate(t.Context(), writer, f.slug, TaskInput{Title: "broken"})
	require.NoError(t, err)
	b, err := svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	row := &store.Concept{BundleID: b.ID, Path: v.Path, Type: okf.TaskType, Title: "broken", Status: okf.TaskOpen,
		Frontmatter: []byte(`{"title": "broken", "status": "open"}`), Body: "work\n",
		Content: "---\ntitle: broken\nstatus: open\n---\nwork\n"}
	row.ContentHash = hash(row.Content)
	_, err = repo.UpsertConcept(t.Context(), row, "test")
	require.NoError(t, err)
	before := f.get(t, v.Path)
	assert.Equal(t, okf.TaskOpen, before.Status)
	assert.Equal(t, okf.TaskType, before.Type, "the column still says Task")

	_, err = svc.ClaimTask(t.Context(), writer, f.slug, v.Path, "")
	require.Error(t, err, "the status write refuses the file: its type is gone")
	require.ErrorIs(t, err, ErrInvalidConcept)
	_, has := f.lease(t, v.Path)
	assert.False(t, has, "the lease taken before the write is given back")
	after := f.get(t, v.Path)
	assert.Equal(t, before.Version, after.Version, "nothing was written")
	assert.Equal(t, okf.TaskOpen, after.Status)

	// The same for the queue: the error comes back, and nothing is held.
	next, err := svc.ClaimNextTask(t.Context(), writer, f.slug, "", "")
	require.Error(t, err)
	assert.Nil(t, next)
	_, has = f.lease(t, v.Path)
	assert.False(t, has)
	// No transition was recorded as claimed.
	assert.Nil(t, auditOf(auditEntries(t, repo), auditTaskClaim, v.Path))

	// When even the release fails, it is said, and the janitor sweeps the
	// lease once it expires.
	plain, err := svc.TaskCreate(t.Context(), writer, f.slug, TaskInput{Title: fixturePlain})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), writer, f.slug, plain.Path, "")
	require.NoError(t, err)
	svc.undoClaim(t.Context(), f.repo, f.base(t), f.id(t, plain.Path), plain.Path, &store.Token{ID: "not-a-uuid"})
	_, has = f.lease(t, plain.Path)
	assert.True(t, has, "the lease is still there")
	svc.undoClaim(t.Context(), f.repo, f.base(t), f.id(t, plain.Path), plain.Path, writer)
	_, has = f.lease(t, plain.Path)
	assert.False(t, has, "released by the token that holds it")
}

// The listing's default is the open work — a closed task is history.
func TestTaskListDefaultsToTheOpenWork(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)

	first, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "First"})
	require.NoError(t, err)
	second, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "Second"})
	require.NoError(t, err)
	tasks, _, err := svc.ListTasks(t.Context(), writer, "kb", TaskFilter{})
	require.NoError(t, err)
	require.Len(t, tasks, 2)

	_, err = svc.ClaimTask(t.Context(), writer, "kb", first.Path, "")
	require.NoError(t, err)
	_, err = svc.CompleteTask(t.Context(), writer, "kb", first.Path)
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		filter TaskFilter
		paths  []string
	}{
		"default":   {TaskFilter{}, []string{second.Path}},
		"open":      {TaskFilter{Status: okf.TaskOpen}, []string{second.Path}},
		"all":       {TaskFilter{Status: taskFilterAll}, []string{first.Path, second.Path}},
		fixtureDone: {TaskFilter{Status: okf.TaskDone}, []string{first.Path}},
	} {
		tasks, _, err := svc.ListTasks(t.Context(), writer, "kb", tc.filter)
		require.NoError(t, err, name)
		got := []string{}
		for _, tv := range tasks {
			got = append(got, tv.Path)
		}
		assert.Equal(t, tc.paths, got, name)
	}
}

// setStatusNative puts a task in a status with nothing else around it — as a
// crash between a status write and its lease's release would leave it.
func (f serviceFixture) setStatusNative(t *testing.T, conceptPath, status string) {
	t.Helper()
	_, err := f.db.ExecContext(t.Context(),
		`UPDATE concepts SET status = $2 WHERE key = $1`,
		f.slug+"/"+conceptPath, status)
	require.NoError(t, err)
}

// Cancel and reopen from each status: by whom, and what the lease rule says. An
// open task is cancelled by any writer, a claimed one by its holder alone, ran
// out or not, and a closed one is reopened by any writer once no lease of
// another token stands on it — the janitor's hygiene clears the way.
func TestTaskCancelAndReopen(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 10 * time.Minute})
	svc := f.svc
	worker := token(t, svc, store.ScopeWrite)
	rival := token(t, svc, store.ScopeWrite)
	reader := token(t, svc, store.ScopeRead)
	cancel := func(tok *store.Token, p string) (*ConceptView, error) {
		return svc.CancelTask(t.Context(), tok, "kb", p)
	}
	reopen := func(tok *store.Token, p string) (*ConceptView, error) {
		return svc.ReopenTask(t.Context(), tok, "kb", p)
	}

	for i, c := range []struct {
		name, status string
		by           *store.Token // who holds the lease before the call
		expire       bool         // the holder's lease ran out
		noLease      bool         // in_progress with no lease at all: its holder is gone
		want         string       // "", or the error it must be refused with
		called       *store.Token // defaults to worker
	}{
		{name: "open, no lease", status: okf.TaskOpen},
		{name: "open, another token's lease", status: okf.TaskOpen, by: rival, want: fixtureForbidden},
		{name: "open, this token's own lease", status: okf.TaskOpen, by: worker},
		{name: "in_progress, by the holder", status: okf.TaskInProgress, by: worker},
		{name: "in_progress, by the holder whose lease ran out", status: okf.TaskInProgress, by: worker, expire: true},
		{name: "in_progress, by another token", status: okf.TaskInProgress, by: rival, want: fixtureForbidden},
		{name: "in_progress, by another token whose lease ran out", status: okf.TaskInProgress, by: rival, expire: true, want: fixtureForbidden},
		{name: "in_progress, no lease", status: okf.TaskInProgress, by: worker, noLease: true},
		{name: fixtureDone, status: okf.TaskDone, want: fixtureInvalid},
		{name: "failed", status: okf.TaskFailed, want: fixtureInvalid},
		{name: "cancelled", status: okf.TaskCancelled, want: fixtureInvalid},
		{name: "open, by a read token", status: okf.TaskOpen, called: reader, want: fixtureForbidden},
	} {
		t.Run("cancel "+c.name, func(t *testing.T) {
			p := "tasks/cancel-" + strconv.Itoa(i)
			_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: p, Title: p})
			require.NoError(t, err)
			if c.by != nil {
				_, err = svc.ClaimTask(t.Context(), c.by, "kb", p, "")
				require.NoError(t, err)
				if c.noLease {
					_, err = f.repo.ReleaseTaskLease(t.Context(), f.base(t).ID, f.id(t, p), c.by.ID)
					require.NoError(t, err)
				}
				if c.expire {
					f.expire(t, p)
				}
			}
			f.setStatusNative(t, p, c.status)
			before := f.get(t, p)
			caller := worker
			if c.called != nil {
				caller = c.called
			}
			v, err := cancel(caller, p)
			switch c.want {
			case fixtureForbidden:
				require.ErrorIs(t, err, ErrForbidden)
				assert.Equal(t, c.status, f.get(t, p).Status, "nothing was written over the lease")
			case fixtureInvalid:
				require.ErrorIs(t, err, ErrInvalidTask)
			default:
				require.NoError(t, err)
				assert.Equal(t, okf.TaskCancelled, v.Status)
				assert.Equal(t, before.Version+1, v.Version, "one version per transition")
				assert.Equal(t, v.Version, f.versions(t, p)[0].Version)
				row := mustAudit(t, f.repo, "task.cancel", p)
				assert.Equal(t, caller.Name, row.Actor)
				_, has := f.lease(t, p)
				assert.False(t, has, "the lease is gone once the task is closed")
			}
		})
	}

	// An open task cancelled by its own holder names the holder in its audit row.
	_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: "tasks/cancel-mine", Title: "mine"})
	require.NoError(t, err)
	claimed, err := svc.ClaimTask(t.Context(), worker, "kb", "tasks/cancel-mine", "")
	require.NoError(t, err)
	assert.Equal(t, "tasks/cancel-mine", claimed.Path)
	v, err := cancel(worker, "tasks/cancel-mine")
	require.NoError(t, err)
	row := mustAudit(t, f.repo, "task.cancel", "tasks/cancel-mine")
	assert.Equal(t, worker.Name, mustKey(t, row.Detail, "holder"))
	_, err = svc.ClaimTask(t.Context(), rival, "kb", "tasks/cancel-mine", "")
	require.ErrorIs(t, err, ErrTaskNotReady, "a cancelled task is not claimed")
	assert.Equal(t, okf.TaskCancelled, v.Status)

	// Closed the way the service closes a task — the status is in the
	// content — then reopened by another writer: any token with the scope.
	for _, c := range []struct {
		from  string
		close func(tok *store.Token, p string) (*ConceptView, error)
	}{
		{okf.TaskDone, func(tok *store.Token, p string) (*ConceptView, error) {
			return svc.CompleteTask(t.Context(), tok, "kb", p)
		}},
		{okf.TaskFailed, func(tok *store.Token, p string) (*ConceptView, error) {
			return svc.FailTask(t.Context(), tok, "kb", p, "why")
		}},
		{okf.TaskCancelled, func(tok *store.Token, p string) (*ConceptView, error) {
			return svc.CancelTask(t.Context(), tok, "kb", p)
		}},
	} {
		t.Run("reopen from "+c.from, func(t *testing.T) {
			p := "tasks/reopen-" + c.from
			_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: p, Title: p})
			require.NoError(t, err)
			_, err = svc.ClaimTask(t.Context(), worker, "kb", p, "")
			require.NoError(t, err)
			closed, err := c.close(worker, p)
			require.NoError(t, err)
			assert.Equal(t, c.from, closed.Status)
			v, err := reopen(rival, p)
			require.NoError(t, err)
			assert.Equal(t, okf.TaskOpen, v.Status)
			assert.Equal(t, closed.Version+1, v.Version, "one version per transition")
			assert.Equal(t, v.Version, f.versions(t, p)[0].Version)
			assert.Contains(t, v.Content, "status: open\n", "the file says what the board shows")
			row := mustAudit(t, f.repo, "task.reopen", p)
			assert.Equal(t, rival.Name, row.Actor)
			assert.Equal(t, c.from, mustKey(t, row.Detail, "from"), "the row says where it came from; identifiers only")
			next, err := svc.ClaimNextTask(t.Context(), worker, "kb", p, "")
			require.NoError(t, err)
			require.NotNil(t, next, "a reopened task is work again: the queue hands it out")
			assert.Equal(t, p, next.Path)
		})
	}
	// An open task and a claimed one are not reopened: they are not closed.
	for _, c := range []struct {
		from string
		put  func(p string)
	}{
		{okf.TaskOpen, func(p string) {
			_, err := reopen(worker, p)
			require.NoError(t, err, "cancelled → open: the service's own transition")
		}},
		{okf.TaskInProgress, func(p string) { f.setStatusNative(t, p, okf.TaskInProgress) }},
	} {
		c.put("tasks/cancel-mine")
		before := f.get(t, "tasks/cancel-mine")
		_, err = reopen(worker, "tasks/cancel-mine")
		require.ErrorIs(t, err, ErrInvalidTask, "%s is not a closed task", c.from)
		assert.Equal(t, before.Version, f.get(t, "tasks/cancel-mine").Version, "nothing was written")
	}

	// A lease another token left on a closed task refuses the reopen: the rule of every put.
	_, err = svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: "tasks/reopen-leased", Title: "leased"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), rival, "kb", "tasks/reopen-leased", "")
	require.NoError(t, err)
	f.setStatusNative(t, "tasks/reopen-leased", okf.TaskDone)
	_, err = reopen(worker, "tasks/reopen-leased")
	require.ErrorIs(t, err, ErrForbidden)
	f.expire(t, "tasks/reopen-leased")
	_, err = svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	v, err = reopen(worker, "tasks/reopen-leased")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskOpen, v.Status)
	_, has := f.lease(t, "tasks/reopen-leased")
	assert.False(t, has, "the janitor's hygiene took the lease that ran out")
	f.setStatusNative(t, "tasks/reopen-leased", okf.TaskDone)
	_, err = reopen(reader, "tasks/reopen-leased")
	require.ErrorIs(t, err, ErrForbidden, "a read token reopens nothing")
	assert.Equal(t, okf.TaskDone, f.get(t, "tasks/reopen-leased").Status)
}

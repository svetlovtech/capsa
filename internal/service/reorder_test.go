package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// storedConcept is a concept read straight from the store of the bundle slug.
func storedConcept(t *testing.T, f serviceFixture, slug, conceptPath string) *store.Concept {
	t.Helper()
	b, err := f.svc.bundle(t.Context(), slug)
	require.NoError(t, err)
	c, err := f.repo.GetConcept(t.Context(), b.ID, conceptPath)
	require.NoError(t, err)
	return c
}

// A task made on each path — task_create, memory_store and an import — has its rank from the
// same write: the creation's instant. Two readings of one clock in one request: within a
// millisecond of each other, not always the same one.
func TestTaskRankGivenOnEveryPath(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	ctx := t.Context()
	creationInstant := func(c *store.Concept) {
		require.NotNil(t, c.Rank)
		assert.LessOrEqual(t, diff64(*c.Rank, c.CreatedAt.UnixMilli()), int64(2), "the rank is the creation's instant, in milliseconds")
	}

	created, err := f.svc.TaskCreate(ctx, writer, f.slug, TaskInput{Title: "Deploy the thing"})
	require.NoError(t, err)
	creationInstant(storedConcept(t, f, f.slug, created.Path))

	put, _, err := f.svc.PutConcept(ctx, writer, f.slug, "tasks/put.md", "---\ntype: Task\ntitle: Put\n---\nDo it.\n")
	require.NoError(t, err)
	creationInstant(storedConcept(t, f, f.slug, put.Path))

	// A file that names its rank, written with no expected version: the rank is the file's.
	ranked, _, err := f.svc.PutConcept(ctx, writer, f.slug, "tasks/ranked.md", "---\ntype: Task\ntitle: Ranked\nx-capsa-rank: 77\n---\nDo it first.\n")
	require.NoError(t, err)
	got := storedConcept(t, f, f.slug, ranked.Path)
	require.NotNil(t, got.Rank)
	assert.Equal(t, int64(77), *got.Rank)
	assert.Equal(t, 1, got.Version)

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "imported.md"), []byte("---\ntype: Task\ntitle: Imported\n---\nDo it too.\n"), 0o600))
	stats, err := f.svc.ImportBundle(ctx, "import", root, f.slug+"-import", false, false)
	require.NoError(t, err)
	require.NotZero(t, stats.Concepts, "the file was imported")
	// A concept's path is its file's without `.md` (okf.ConceptID).
	creationInstant(storedConcept(t, f, f.slug+"-import", "imported"))
}

func diff64(a, b int64) int64 {
	if a < b {
		return b - a
	}
	return a - b
}

// The reorder moves a task in the board's order, and the queue follows: an absolute rank, a
// place before another task, and the renumber when the neighbours leave no integer between them.
func TestReorderTask(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	reader := token(t, f.svc, store.ScopeRead)
	ctx := t.Context()
	var p [3]string
	for i, title := range []string{"Alpha", "Bravo", "Charlie"} {
		v, err := f.svc.TaskCreate(ctx, writer, f.slug, TaskInput{Title: title})
		require.NoError(t, err)
		p[i] = v.Path
	}
	rank := func(path string) int64 { return *storedConcept(t, f, f.slug, path).Rank }
	version := func(path string) int { return storedConcept(t, f, f.slug, path).Version }
	take := func() string {
		got, err := f.svc.ClaimNextTask(ctx, writer, f.slug, "", "w")
		require.NoError(t, err)
		require.NotNil(t, got, "a task is ready")
		claimed := got.Path
		_, err = f.svc.ReleaseTask(ctx, writer, f.slug, claimed)
		require.NoError(t, err)
		return claimed
	}

	for i, r := range []int64{100, 200, 300} {
		res, err := f.svc.ReorderTask(ctx, writer, f.slug, p[i], ReorderInput{Rank: new(r)})
		require.NoError(t, err)
		assert.Equal(t, ReorderResult{Rank: r}, *res, "a rank given is taken as it is")
	}
	before := version(p[2])
	_, err := f.svc.ReorderTask(ctx, writer, f.slug, p[2], ReorderInput{Rank: new(int64(50))})
	require.NoError(t, err)
	assert.Equal(t, before, version(p[2]), "no version is written")
	assert.Equal(t, p[2], take(), "the board's first is the queue's first")
	assert.Equal(t, p[2], take(), "released, it is the board's first again — the order holds")

	// Before a task with nothing before it: a rankStep under it.
	res, err := f.svc.ReorderTask(ctx, writer, f.slug, p[1], ReorderInput{Before: &p[2]})
	require.NoError(t, err)
	assert.Equal(t, rank(p[2])-10_000, res.Rank)
	assert.Zero(t, res.Renumbered)

	// Neighbours with no integer between them: the column is renumbered in
	// its order first, and the reorder lands between them.
	for path, r := range map[string]int64{p[0]: 10, p[1]: 20, p[2]: 11} {
		_, err = f.svc.ReorderTask(ctx, writer, f.slug, path, ReorderInput{Rank: new(r)})
		require.NoError(t, err)
	}
	res, err = f.svc.ReorderTask(ctx, writer, f.slug, p[1], ReorderInput{Before: &p[2]})
	require.NoError(t, err)
	assert.Equal(t, 3, res.Renumbered, "the column was renumbered: Alpha, Charlie, Bravo")
	assert.Equal(t, []int64{10_000, 15_000, 20_000}, []int64{rank(p[0]), rank(p[1]), rank(p[2])})
	row := mustAudit(t, f.repo, store.ActionTaskReorder, p[1])
	// The detail is jsonb: its text form is the server's, so the values are
	// asked of the decoded row, not of the spacing.
	var detail struct {
		Rank       int64 `json:"rank"`
		Renumbered int   `json:"renumbered"`
	}
	require.NoError(t, json.Unmarshal(row.Detail, &detail))
	assert.EqualValues(t, 3, detail.Renumbered)
	assert.EqualValues(t, 15_000, detail.Rank)
	assert.NotContains(t, string(row.Detail), "Bravo", "identifiers only")

	// The listing carries the rank.
	tasks, _, err := f.svc.ListTasks(ctx, reader, f.slug, TaskFilter{})
	require.NoError(t, err)
	ranks := map[string]int64{}
	for _, v := range tasks {
		ranks[v.Path] = v.Rank
	}
	assert.Equal(t, map[string]int64{p[0]: 10_000, p[1]: 15_000, p[2]: 20_000}, ranks)

	// Exactly one of rank and before.
	_, err = f.svc.ReorderTask(ctx, writer, f.slug, p[0], ReorderInput{})
	require.ErrorIs(t, err, ErrInvalidTask)
	_, err = f.svc.ReorderTask(ctx, writer, f.slug, p[0], ReorderInput{Rank: new(int64(1)), Before: &p[1]})
	require.ErrorIs(t, err, ErrInvalidTask)
	other := "tasks/nobody.md"
	_, err = f.svc.ReorderTask(ctx, writer, f.slug, p[0], ReorderInput{Before: &other})
	require.ErrorIs(t, err, ErrInvalidTask, "a task outside the column is no place")

	// A lease of another token refuses the reorder; the holder's passes.
	claimer := token(t, f.svc, store.ScopeWrite)
	claimed, err := f.svc.ClaimNextTask(ctx, claimer, f.slug, "", "w")
	require.NoError(t, err)
	require.NotNil(t, claimed)
	_, err = f.svc.ReorderTask(ctx, writer, f.slug, claimed.Path, ReorderInput{Rank: new(int64(1))})
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	_, err = f.svc.ReorderTask(ctx, claimer, f.slug, claimed.Path, ReorderInput{Rank: new(int64(1))})
	require.NoError(t, err)
}

<<<<<<< HEAD
=======
// The board's move survives the next write of a task whose file names a rank. `capsa export` writes
// x-capsa-rank on every task, and every transition — the claim's in_progress, the release's open —
// writes the stored file over with its status changed: the rank that file carries is the one it always
// carried, not the board's, and the column went back to it with every transition.
func TestTheBoardsMoveSurvivesTheNextWriteOfATaskWhoseFileNamesARank(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	ctx := t.Context()
	_, _, err := f.svc.PutConcept(ctx, writer, f.slug, "tasks/ahead.md", "---\ntype: Task\ntitle: Ahead\nx-capsa-rank: 10\n---\nDo it.\n")
	require.NoError(t, err)
	moved, _, err := f.svc.PutConcept(ctx, writer, f.slug, "tasks/moved.md", "---\ntype: Task\ntitle: Moved\nx-capsa-rank: 77\n---\nDo it later.\n")
	require.NoError(t, err)
	_, err = f.svc.ReorderTask(ctx, writer, f.slug, moved.Path, ReorderInput{Rank: new(int64(5))})
	require.NoError(t, err)
	task := func() *store.Concept { return storedConcept(t, f, f.slug, moved.Path) }

	claimed, err := f.svc.ClaimNextTask(ctx, writer, f.slug, "", "w")
	require.NoError(t, err)
	require.NotNil(t, claimed)
	require.Equal(t, moved.Path, claimed.Path, "the board's first is the queue's first")
	assert.Equal(t, okf.TaskInProgress, task().Status)
	assert.Equal(t, int64(5), *task().Rank, "the claim's version leaves the rank where the board put it")

	_, err = f.svc.ReleaseTask(ctx, writer, f.slug, moved.Path)
	require.NoError(t, err)
	assert.Equal(t, int64(5), *task().Rank, "and the release's")

	again, err := f.svc.ClaimNextTask(ctx, writer, f.slug, "", "w")
	require.NoError(t, err)
	require.NotNil(t, again)
	assert.Equal(t, moved.Path, again.Path, "released, it is the board's first still")
	_, err = f.svc.ReleaseTask(ctx, writer, f.slug, moved.Path)
	require.NoError(t, err)

	// A file that names another rank than the stored one's sets it: the rank is the file's when the file moves on.
	_, _, err = f.svc.PutConcept(ctx, writer, f.slug, moved.Path, "---\ntype: Task\ntitle: Moved\nstatus: open\nx-capsa-rank: 30\n---\nDo it later.\n")
	require.NoError(t, err)
	assert.Equal(t, int64(30), *task().Rank, "a file that names another rank sets it")
}

// The rank travels as x-capsa-rank — on every task, also one whose rank is
// the default — so a round trip keeps the board's order.
func TestExportImportKeepsTheRank(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	ctx := t.Context()
	ranked, err := f.svc.TaskCreate(ctx, writer, f.slug, TaskInput{Title: "Ranked"})
	require.NoError(t, err)
	defaulted, err := f.svc.TaskCreate(ctx, writer, f.slug, TaskInput{Title: "Defaulted"})
	require.NoError(t, err)
	_, err = f.svc.ReorderTask(ctx, writer, f.slug, ranked.Path, ReorderInput{Rank: new(int64(5))})
	require.NoError(t, err)

	dir := filepath.Join(t.TempDir(), "out")
	_, err = f.svc.ExportBundle(ctx, f.slug, dir, false)
	require.NoError(t, err)
	for _, path := range []string{ranked.Path, defaulted.Path} {
		b, err := os.ReadFile(filepath.Join(dir, path+".md"))
		require.NoError(t, err)
		assert.Contains(t, string(b), "x-capsa-rank: ", "the key is written on every task")
	}

	_, err = f.svc.ImportBundle(ctx, "import", dir, f.slug+"-back", false, false)
	require.NoError(t, err)
	got, err := f.svc.ClaimNextTask(ctx, writer, f.slug+"-back", "", "w")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, ranked.Path, got.Path, "the board's order survives the round trip")
	back := storedConcept(t, f, f.slug+"-back", defaulted.Path)
	require.NotNil(t, back.Rank)
	assert.Equal(t, *storedConcept(t, f, f.slug, defaulted.Path).Rank, *back.Rank, "a default rank is carried as it was")
}

// columnRanks are the three ranks as stored.
func columnRanks(t *testing.T, f serviceFixture, p [3]string) []int64 {
	t.Helper()
	out := make([]int64, len(p))
	for i, path := range p {
		out[i] = *storedConcept(t, f, f.slug, path).Rank
	}
	return out
}

>>>>>>> origin/fix/renumber-leaves-a-leased-task-alone
// inProgressColumn is three tasks of the fixture's bundle, all in progress
// under a live lease and in the board's order: Alpha and Delta are the
// writer's, and between them Bravo the claimer's.
func inProgressColumn(t *testing.T, f serviceFixture, writer, claimer *store.Token) [3]string {
	t.Helper()
	ctx := t.Context()
	var p [3]string
	for i, title := range []string{"Alpha", "Bravo", "Delta"} {
		v, err := f.svc.TaskCreate(ctx, writer, f.slug, TaskInput{Title: title})
		require.NoError(t, err)
		p[i] = v.Path
	}
	for i, h := range []struct {
		tok    *store.Token
		holder string
	}{{writer, "writer-h"}, {claimer, "claimer-h"}, {writer, "writer-h"}} {
		got, err := f.svc.ClaimNextTask(ctx, h.tok, f.slug, "", h.holder)
		require.NoError(t, err)
		require.NotNil(t, got, "a task is ready")
		require.Equal(t, p[i], got.Path, "the board's order")
	}
	return p
}

// setColumnRanks sets the three ranks as the board would, Bravo's by its
// holder alone.
func setColumnRanks(t *testing.T, f serviceFixture, writer, claimer *store.Token, p [3]string, ranks [3]int64) {
	t.Helper()
	for i, path := range p {
		tok := writer
		if i == 1 {
			tok = claimer
		}
		_, err := f.svc.ReorderTask(t.Context(), tok, f.slug, path, ReorderInput{Rank: &ranks[i]})
		require.NoError(t, err)
	}
}

// A reorder's renumber is under the lease rule of its caller, as the rank's
// own write is. A task of the column that another token's lease holds and
// whose rank would change refuses the reorder: nothing is written — no rank,
// no row — and the refusal is the one the rank's own write answers, naming
// the task and the holder. Once the lease is gone the same reorder lands.
func TestReorderRenumberIsRefusedUnderAnotherTokensLease(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	claimer := token(t, f.svc, store.ScopeWrite)
	ctx := t.Context()
	p := inProgressColumn(t, f, writer, claimer)
	// Neighbours with no integer between them: the reorder has to renumber
	// the column.
	setColumnRanks(t, f, writer, claimer, p, [3]int64{10, 11, 12})
	rows := len(auditEntries(t, f.repo))

	_, err := f.svc.ReorderTask(ctx, writer, f.slug, p[0], ReorderInput{Before: &p[2]})
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	assert.Contains(t, err.Error(), p[1]+" is held by claimer-h until")
	assert.Equal(t, []int64{10, 11, 12}, columnRanks(t, f, p), "no rank is written")
	assert.Len(t, auditEntries(t, f.repo), rows, "and no row")

	// The claim ends: Bravo is back in the open column, and Alpha goes before
	// Delta with a rank to spare.
	_, err = f.svc.ReleaseTask(ctx, claimer, f.slug, p[1])
	require.NoError(t, err)
	res, err := f.svc.ReorderTask(ctx, writer, f.slug, p[0], ReorderInput{Before: &p[2]})
	require.NoError(t, err)
	assert.Equal(t, ReorderResult{Rank: 11}, *res)
	assert.Equal(t, []int64{11, 11, 12}, columnRanks(t, f, p))
}

// A task of the column that another token's lease holds and that already
// stands at the rank the spread gives it is not written: it refuses nothing,
// and the column is renumbered around it.
func TestReorderRenumberWritesNoRankThatStands(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	claimer := token(t, f.svc, store.ScopeWrite)
	p := inProgressColumn(t, f, writer, claimer)
	// Alpha and Bravo stand where the spread would put them; Alpha goes before
	// Delta, which is one rank away from Bravo.
	setColumnRanks(t, f, writer, claimer, p, [3]int64{10_000, 20_000, 20_001})

	res, err := f.svc.ReorderTask(t.Context(), writer, f.slug, p[0], ReorderInput{Before: &p[2]})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Renumbered, "Delta alone took a new rank")
	assert.Equal(t, []int64{25_000, 20_000, 30_000}, columnRanks(t, f, p))
<<<<<<< HEAD
}

// The board's move survives the next write of a task whose file names a rank. `capsa export` writes
// x-capsa-rank on every task, and every transition — the claim's in_progress, the release's open —
// writes the stored file over with its status changed: the rank that file carries is the one it always
// carried, not the board's, and the column went back to it with every transition.
func TestTheBoardsMoveSurvivesTheNextWriteOfATaskWhoseFileNamesARank(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	ctx := t.Context()
	_, _, err := f.svc.PutConcept(ctx, writer, f.slug, "tasks/ahead.md", "---\ntype: Task\ntitle: Ahead\nx-capsa-rank: 10\n---\nDo it.\n")
	require.NoError(t, err)
	moved, _, err := f.svc.PutConcept(ctx, writer, f.slug, "tasks/moved.md", "---\ntype: Task\ntitle: Moved\nx-capsa-rank: 77\n---\nDo it later.\n")
	require.NoError(t, err)
	_, err = f.svc.ReorderTask(ctx, writer, f.slug, moved.Path, ReorderInput{Rank: new(int64(5))})
	require.NoError(t, err)
	task := func() *store.Concept { return storedConcept(t, f, f.slug, moved.Path) }

	claimed, err := f.svc.ClaimNextTask(ctx, writer, f.slug, "", "w")
	require.NoError(t, err)
	require.NotNil(t, claimed)
	require.Equal(t, moved.Path, claimed.Path, "the board's first is the queue's first")
	assert.Equal(t, okf.TaskInProgress, task().Status)
	assert.Equal(t, int64(5), *task().Rank, "the claim's version leaves the rank where the board put it")

	_, err = f.svc.ReleaseTask(ctx, writer, f.slug, moved.Path)
	require.NoError(t, err)
	assert.Equal(t, int64(5), *task().Rank, "and the release's")

	again, err := f.svc.ClaimNextTask(ctx, writer, f.slug, "", "w")
	require.NoError(t, err)
	require.NotNil(t, again)
	assert.Equal(t, moved.Path, again.Path, "released, it is the board's first still")
	_, err = f.svc.ReleaseTask(ctx, writer, f.slug, moved.Path)
	require.NoError(t, err)

	// A file that names another rank than the stored one's sets it: the rank is the file's when the file moves on.
	_, _, err = f.svc.PutConcept(ctx, writer, f.slug, moved.Path, "---\ntype: Task\ntitle: Moved\nstatus: open\nx-capsa-rank: 30\n---\nDo it later.\n")
	require.NoError(t, err)
	assert.Equal(t, int64(30), *task().Rank, "a file that names another rank sets it")
}

// The rank travels as x-capsa-rank — on every task, also one whose rank is
// the default — so a round trip keeps the board's order.
func TestExportImportKeepsTheRank(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	ctx := t.Context()
	ranked, err := f.svc.TaskCreate(ctx, writer, f.slug, TaskInput{Title: "Ranked"})
	require.NoError(t, err)
	defaulted, err := f.svc.TaskCreate(ctx, writer, f.slug, TaskInput{Title: "Defaulted"})
	require.NoError(t, err)
	_, err = f.svc.ReorderTask(ctx, writer, f.slug, ranked.Path, ReorderInput{Rank: new(int64(5))})
	require.NoError(t, err)

	dir := filepath.Join(t.TempDir(), "out")
	_, err = f.svc.ExportBundle(ctx, f.slug, dir, false)
	require.NoError(t, err)
	for _, path := range []string{ranked.Path, defaulted.Path} {
		b, err := os.ReadFile(filepath.Join(dir, path+".md"))
		require.NoError(t, err)
		assert.Contains(t, string(b), "x-capsa-rank: ", "the key is written on every task")
	}

	_, err = f.svc.ImportBundle(ctx, "import", dir, f.slug+"-back", false, false)
	require.NoError(t, err)
	got, err := f.svc.ClaimNextTask(ctx, writer, f.slug+"-back", "", "w")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, ranked.Path, got.Path, "the board's order survives the round trip")
	back := storedConcept(t, f, f.slug+"-back", defaulted.Path)
	require.NotNil(t, back.Rank)
	assert.Equal(t, *storedConcept(t, f, f.slug, defaulted.Path).Rank, *back.Rank, "a default rank is carried as it was")
=======
>>>>>>> origin/fix/renumber-leaves-a-leased-task-alone
}

package service

import (
	"encoding/json"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
)

const entryPathA = taskPathA + "/01ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// entryFile is an entry of a task's journal: a concept under the task, whose x-capsa-task names it.
func entryFile(task, body string) string {
	return "---\ntype: TaskEntry\ntitle: an entry\nx-capsa-task: /" + task + "\nstatus: draft\n---\n" + body
}

// notesOf is how many HAS_NOTE edges leave the concept at path.
func (f serviceFixture) notesOf(t *testing.T, conceptPath string) int {
	t.Helper()
	q := helix.ReadQuery("test_notes_of")
	ids := q.ParamArray("ids", []int64{f.id(t, conceptPath)}, helix.ParamTypeI64())
	q.VarAs("n", helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeHasNote).ValueMap("$id"))
	var out map[string]json.RawMessage
	require.NoError(t, f.client.Exec(t.Context(), q.Returning("n"), &out))
	rows, err := store.Rows(out["n"])
	require.NoError(t, err)
	return len(rows)
}

// auditRowsOf is how many audit rows were written for the path, whatever their action.
func auditRowsOf(audit []store.AuditEntry, conceptPath string) int {
	n := 0
	for i := range audit {
		if audit[i].Path == conceptPath {
			n++
		}
	}
	return n
}

// An entry of a journal is a concept behind its task's HAS_NOTE edge, and its write hangs under the
// task's lease: a task with no lease takes any token, the holder writes, and another token's live
// lease — on the entry's first write and on a later one — refuses naming the holder, with no version
// and no row. A value that names no stored Task is written as an ordinary concept, without an edge.
func TestTaskEntryIsWrittenUnderTheTasksLease(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	worker := token(t, svc, store.ScopeWrite)
	rival := token(t, svc, store.ScopeWrite)
	_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: taskPathA, Title: "a", Body: "do a"})
	require.NoError(t, err)

	_, created, err := svc.PutConcept(t.Context(), rival, "kb", entryPathA, entryFile(taskPathA, "first"), MustNotExist())
	require.NoError(t, err, "a task with no lease takes any token with write")
	assert.True(t, created)
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "the entry stands behind its task")

	orphan := "tasks/none/01ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	_, _, err = svc.PutConcept(t.Context(), rival, "kb", orphan, entryFile("tasks/none", "no task there"))
	require.NoError(t, err, "a dangling target is written")
	assert.Equal(t, "TaskEntry", f.get(t, orphan).Type)
	assert.Zero(t, f.notesOf(t, orphan), "the entry stands behind no edge")
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "no edge to what is no Task")

	_, err = svc.ClaimTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), worker, "kb", entryPathA, entryFile(taskPathA, "the holder's second"))
	require.NoError(t, err, "the holder changes the journal")

	// A later write of an entry's path is under the same rule.
	before := auditRowsOf(auditEntries(t, f.repo), entryPathA)
	_, _, err = svc.PutConcept(t.Context(), rival, "kb", entryPathA, entryFile(taskPathA, "the rival's"))
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	assert.Contains(t, err.Error(), worker.Name, "the holder is named")
	assert.Contains(t, err.Error(), taskPathA, "the task is named")
	assert.Equal(t, 2, f.versions(t, entryPathA)[0].Version, "no version")
	assert.Equal(t, before, auditRowsOf(auditEntries(t, f.repo), entryPathA), "no row")

	// The first write of an entry under a claimed task is refused the same way.
	second := taskPathA + "/02ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	_, _, err = svc.PutConcept(t.Context(), rival, "kb", second, entryFile(taskPathA, "rival's new"), MustNotExist())
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	assert.ErrorIs(t, readErr(t, svc, second), store.ErrNotFound, "nothing was written")
	assert.Equal(t, 1, f.notesOf(t, taskPathA))
}

// A file of an import that names a task is written under the task's lease, as a put is: a task with no
// lease takes the file and the edge is made in the write; a live lease keeps a changed file out
// (claimed_left), and nothing of it is stored. The same files again are no change: never refused, never
// claimed_left. Every file that names the task hangs under it, not the first alone: a second file of the
// same task is refused the same way, with no version and no row.
func TestImportWritesAnEntryUnderTheTasksLease(t *testing.T) {
	f := newServiceFixture(t)
	worker := token(t, f.svc, store.ScopeWrite)
	_, err := f.svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: taskPathA, Title: "a"})
	require.NoError(t, err)

	second := taskPathA + "/02ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	file := func(body string) string {
		return writeFiles(t, map[string]string{entryPathA + ".md": entryFile(taskPathA, body), second + ".md": entryFile(taskPathA, body)})
	}
	st, err := f.svc.ImportBundleWith(t.Context(), "import", file("from a file"), "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Zero(t, st.ClaimedLeft)
	assert.Equal(t, 2, f.notesOf(t, taskPathA), "the edge is made in the write, for each file")
	stored, storedSecond := mustVersion(t, f, entryPathA), mustVersion(t, f, second)

	_, err = f.svc.ClaimTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)
	rowsOf := func() int {
		return auditRowsOf(auditEntries(t, f.repo), entryPathA) + auditRowsOf(auditEntries(t, f.repo), second)
	}
	// The same files again under the claim change nothing: a lease refuses no unchanged write.
	st, err = f.svc.ImportBundleWith(t.Context(), "import", file("from a file"), "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Zero(t, st.ClaimedLeft, "not left to its holder")
	assert.Equal(t, 2, st.Unchanged)
	assert.Equal(t, stored, mustVersion(t, f, entryPathA), "no version")

	rows := rowsOf()
	st, err = f.svc.ImportBundleWith(t.Context(), "import", file("from a file, changed"), "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 2, st.ClaimedLeft, "the journal is its holder's to change, every file of it")
	assert.Equal(t, stored, mustVersion(t, f, entryPathA), "no version")
	assert.Equal(t, storedSecond, mustVersion(t, f, second), "no version of the second file either")
	assert.Equal(t, rows, rowsOf(), "no row")
}

// An entry written while its task is not stored is an ordinary concept: the write that stores the task makes
// the edge, by the relink pass, and so does a pass of the whole bundle. A file that comes to name no task takes
// its edge away with the write — the entry stood behind the task — and the pass makes none.
func TestTaskEntryIsLinkedWhenItsTaskIsStored(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	_, _, err := f.svc.PutConcept(t.Context(), writer, "kb", entryPathA, entryFile(taskPathA, "before the task"), MustNotExist())
	require.NoError(t, err, "a dangling target is written")
	_, err = f.svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Path: taskPathA, Title: "a", Body: "do a"})
	require.NoError(t, err)
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "the write of the task links the entry that named it")

	_, _, err = f.svc.PutConcept(t.Context(), writer, "kb", entryPathA, "---\ntype: TaskEntry\ntitle: an entry\nstatus: draft\n---\nno task named")
	require.NoError(t, err)
	assert.Zero(t, f.notesOf(t, taskPathA), "the edge goes with the write: the entry stood behind the task, and its file names none")
	_, err = f.svc.relinkBundle(t.Context(), "kb")
	require.NoError(t, err)
	assert.Zero(t, f.notesOf(t, taskPathA), "and the pass makes none for a file that names no task")
}

// A write of an entry's path hangs under the lease of every task the stored entry stands behind, and
// under the one its new file names. One whose file comes to name no task leaves the journal only by its
// holder's hand: under another token's lease the write is refused, naming the task and the holder, and
// no version is written; the holder's lands and drops the edge in the same request.
func TestAFileThatNamesNoTaskLeavesTheJournalByItsHoldersHand(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	worker := token(t, svc, store.ScopeWrite)
	rival := token(t, svc, store.ScopeWrite)
	_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: taskPathA, Title: "a", Body: "do a"})
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), rival, "kb", entryPathA, entryFile(taskPathA, "first"), MustNotExist())
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)

	_, _, err = svc.PutConcept(t.Context(), rival, "kb", entryPathA, entryFile(taskPathA, "still the task's"))
	require.ErrorIs(t, err, store.ErrLeaseHeld, "the file names the claimed task")

	noTask := "---\ntype: TaskEntry\ntitle: an entry\nstatus: draft\n---\nno task named"
	_, _, err = svc.PutConcept(t.Context(), rival, "kb", entryPathA, noTask)
	require.ErrorIs(t, err, store.ErrLeaseHeld, "the entry stands behind the claimed task: its holder's hand alone leaves the journal")
	assert.ErrorContains(t, err, taskPathA+" is held by", "the refusal names the task the entry stands behind")
	assert.Len(t, f.versions(t, entryPathA), 1, "no version")
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "the edge stands")

	// The holder's write lands and drops the edge in the same request.
	_, _, err = svc.PutConcept(t.Context(), worker, "kb", entryPathA, noTask)
	require.NoError(t, err, "the holder leaves the journal")
	assert.Len(t, f.versions(t, entryPathA), 2, "a version")
	assert.Zero(t, f.notesOf(t, taskPathA), "the edge is dropped with the write")
}

// A file that names another task asks the lease of the task the entry stands behind all the same: it
// is refused while another token holds that task, and the refusal names that task; once it is free,
// the write lands behind the task the file names alone.
func TestAFileThatNamesAnotherTaskAsksTheTaskItStandsBehind(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	worker := token(t, svc, store.ScopeWrite)
	rival := token(t, svc, store.ScopeWrite)
	for _, path := range []string{taskPathA, taskPathB} {
		_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: path, Title: "a", Body: "do a"})
		require.NoError(t, err)
	}
	_, _, err := svc.PutConcept(t.Context(), rival, "kb", entryPathA, entryFile(taskPathA, "first"), MustNotExist())
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)

	_, _, err = svc.PutConcept(t.Context(), rival, "kb", entryPathA, entryFile(taskPathB, "moved"))
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	assert.ErrorContains(t, err, taskPathA+" is held by", "the task that refused is the one the entry stands behind")
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "its edge stands")

	_, err = svc.ReleaseTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), rival, "kb", entryPathA, entryFile(taskPathB, "moved"))
	require.NoError(t, err, "the task it stands behind is free")
	assert.Zero(t, f.notesOf(t, taskPathA), "its edge is dropped with the write")
	assert.Equal(t, 1, f.notesOf(t, taskPathB), "the edge of the task the file names alone")
}

// A file of an import that comes to name no task leaves a journal only by its holder's hand, as a put
// does: while a live lease sits on the task the stored entry stands behind, the changed file is left
// (claimed_left), with no version, no row and its edge standing; once the task is free, the file is
// stored and the edge goes with the write.
func TestImportLeavesAJournalByItsHoldersHand(t *testing.T) {
	f := newServiceFixture(t)
	worker := token(t, f.svc, store.ScopeWrite)
	_, err := f.svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: taskPathA, Title: "a"})
	require.NoError(t, err)
	file := func(body string, task bool) string {
		content := "---\ntype: TaskEntry\ntitle: an entry\nstatus: draft\n---\n" + body
		if task {
			content = entryFile(taskPathA, body)
		}
		return writeFiles(t, map[string]string{entryPathA + ".md": content})
	}
	st, err := f.svc.ImportBundleWith(t.Context(), "import", file("first", true), "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Zero(t, st.ClaimedLeft)
	assert.Equal(t, 1, f.notesOf(t, taskPathA))
	stored := mustVersion(t, f, entryPathA)

	_, err = f.svc.ClaimTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)
	rows := auditRowsOf(auditEntries(t, f.repo), entryPathA)
	st, err = f.svc.ImportBundleWith(t.Context(), "import", file("no task named", false), "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, st.ClaimedLeft, "the entry stands behind the claimed task: its holder's hand alone leaves the journal")
	assert.Equal(t, stored, mustVersion(t, f, entryPathA), "no version")
	assert.Equal(t, rows, auditRowsOf(auditEntries(t, f.repo), entryPathA), "no row")
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "its edge stands")

	_, err = f.svc.ReleaseTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)
	st, err = f.svc.ImportBundleWith(t.Context(), "import", file("no task named", false), "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Zero(t, st.ClaimedLeft, "the task is free")
	assert.NotEqual(t, stored, mustVersion(t, f, entryPathA), "a version")
	assert.Zero(t, f.notesOf(t, taskPathA), "the edge goes with the write")
}

// readErr is the error of a read of the path; nil when the concept stands there.
func readErr(t *testing.T, svc *Service, conceptPath string) error {
	t.Helper()
	_, err := svc.GetConcept(t.Context(), &store.Token{Scopes: []string{store.ScopeRead}}, "kb", conceptPath)
	return err
}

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
// (claimed_left), and nothing of it is stored. Every file that names the task hangs under it, not the
// first alone: a second file of the same task is refused the same way, with no version and no row.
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
	rows := rowsOf()
	st, err = f.svc.ImportBundleWith(t.Context(), "import", file("from a file, changed"), "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 2, st.ClaimedLeft, "the journal is its holder's to change, every file of it")
	assert.Equal(t, stored, mustVersion(t, f, entryPathA), "no version")
	assert.Equal(t, storedSecond, mustVersion(t, f, second), "no version of the second file either")
	assert.Equal(t, rows, rowsOf(), "no row")
}

// An entry written while its task is not stored is an ordinary concept: the write that stores the task makes
// the edge, by the relink pass, and so does a pass of the whole bundle. A file that comes to name no task leaves
// its edge to the pass, which drops it.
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
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "the edge stands until a pass reads the file")
	_, err = f.svc.relinkBundle(t.Context(), "kb")
	require.NoError(t, err)
	assert.Zero(t, f.notesOf(t, taskPathA), "the pass drops the edge of a file that names no task")
}

// A later write of an entry's path stands under the task its new file names. One whose file comes to name no
// task stands under none: the lease of the task it was an entry of is not asked, the write lands, and its edge
// stands until the relink pass reads the file.
func TestTaskEntryThatNamesNoTaskStandsUnderNoLease(t *testing.T) {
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

	_, _, err = svc.PutConcept(t.Context(), rival, "kb", entryPathA, "---\ntype: TaskEntry\ntitle: an entry\nstatus: draft\n---\nno task named")
	require.NoError(t, err, "the file names no task: no lease is asked")
	assert.Equal(t, 2, f.versions(t, entryPathA)[0].Version, "a version")
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "the edge stands until a pass reads the file")
}

// readErr is the error of a read of the path; nil when the concept stands there.
func readErr(t *testing.T, svc *Service, conceptPath string) error {
	t.Helper()
	_, err := svc.GetConcept(t.Context(), &store.Token{Scopes: []string{store.ScopeRead}}, "kb", conceptPath)
	return err
}

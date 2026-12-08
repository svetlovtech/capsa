package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// rowsOf counts the audit rows of the action for the path.
func rowsOf(audit []store.AuditEntry, action, conceptPath string) int {
	n := 0
	for i := range audit {
		if audit[i].Action == action && audit[i].Path == conceptPath {
			n++
		}
	}
	return n
}

// exportedFiles is what an export of the bundle wrote: every file's text.
func exportedFiles(t *testing.T, svc *Service, slug string) []string {
	t.Helper()
	out := t.TempDir()
	_, err := svc.ExportBundle(t.Context(), slug, out, true)
	require.NoError(t, err)
	var texts []string
	require.NoError(t, filepath.WalkDir(out, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		texts = append(texts, string(raw))
		return nil
	}))
	return texts
}

// The issue's story: token A claims a task, leaves a handoff on release, and
// token B reads it when it claims the same task — first among the notes.
// A foreign token and a stale release cannot write it: refused, with no
// version, no note and no row; and a retry of the release after B claimed
// changes nothing — not the note, not B's content. A release without a
// handoff is the release of before; the handoff is never in the task's
// content, and an export writes none of it.
func TestReleaseCarriesAHandoffAndTheNextClaimReadsIt(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 10 * time.Minute})
	svc := f.svc
	a, b, rival := token(t, svc, store.ScopeWrite), token(t, svc, store.ScopeWrite), token(t, svc, store.ScopeWrite)
	const handoff = "Verified steps 1–3; next: the migration in step 4, then the load test."

	// A claims, notes under the claim, and releases with a handoff.
	_, err := svc.TaskCreate(t.Context(), a, f.slug, TaskInput{Path: taskPathA, Title: "a", Body: "## Work\n\ndo it"})
	require.NoError(t, err)
	claimed, err := svc.ClaimTask(t.Context(), a, f.slug, taskPathA, "")
	require.NoError(t, err)
	older, err := svc.NoteTask(t.Context(), a, f.slug, taskPathA, "working on it")
	require.NoError(t, err)
	audit := auditEntries(t, f.repo)
	releases, notes := rowsOf(audit, "task.release", taskPathA), rowsOf(audit, store.ActionTaskNote, taskPathA)

	out, err := svc.ReleaseTaskWithHandoff(t.Context(), a, f.slug, taskPathA, "  "+handoff+"  ")
	require.NoError(t, err)
	require.NotNil(t, out.Note, "the release answers the note it wrote")
	assert.Equal(t, handoff, out.Note.Text, "trimmed")
	assert.Equal(t, a.ID, out.Note.Actor)
	assert.Greater(t, out.Note.ID, older.ID, "after the note under the claim: the journal's newest")
	assert.Equal(t, okf.TaskOpen, out.Status)
	assert.Equal(t, claimed.Version+1, out.Version, "one version: the release's")
	_, has := f.lease(t, taskPathA)
	assert.False(t, has, "the lease is released after, as before")
	audit = auditEntries(t, f.repo)
	assert.Equal(t, releases+1, rowsOf(audit, "task.release", taskPathA), "one row: the release's own")
	assert.Equal(t, notes, rowsOf(audit, store.ActionTaskNote, taskPathA), "the handoff writes no row of its own")
	row := mustAudit(t, f.repo, "task.release", taskPathA)
	assert.NotContains(t, string(row.Detail), handoff, "the row carries identifiers, never the text")
	assert.Equal(t, out.Version, versionOfRow(t, &row))

	// The note is not in the task's content: no version and no exported file
	// carries it — the journal's rule holds.
	for _, v := range f.versions(t, taskPathA) {
		assert.NotContains(t, v.Content, handoff)
	}
	for _, text := range exportedFiles(t, svc, f.slug) {
		assert.NotContains(t, text, handoff, "an export writes no note")
	}

	// B claims the same task: the handoff is first among the notes.
	next, err := svc.ClaimTask(t.Context(), b, f.slug, taskPathA, "")
	require.NoError(t, err)
	require.Len(t, next.Notes, 2)
	assert.Equal(t, *out.Note, next.Notes[0], "the handoff, first")
	assert.Equal(t, older.ID, next.Notes[1].ID)
	assert.Equal(t, b.Name, next.Holder)
	assert.Equal(t, okf.TaskInProgress, next.Status)

	// The retry of A's release after B claimed: refused — through the step
	// that was checked before the claim landed, and through the front door —
	// and it changes nothing: not the note, not B's content.
	audit = auditEntries(t, f.repo)
	releases, notes = rowsOf(audit, "task.release", taskPathA), rowsOf(audit, store.ActionTaskNote, taskPathA)
	_, err = svc.ReleaseTaskWithHandoff(t.Context(), a, f.slug, taskPathA, "A's late word")
	require.ErrorIs(t, err, ErrForbidden, "A's retry: B holds the lease")
	// A foreign token — it never held the task.
	_, err = svc.ReleaseTaskWithHandoff(t.Context(), rival, f.slug, taskPathA, "a foreign word")
	require.ErrorIs(t, err, ErrForbidden)
	after := f.get(t, taskPathA)
	assert.Equal(t, next.Status, after.Status, "B's claim stands")
	assert.Equal(t, next.Version, after.Version, "B's content stands")
	held, has := f.lease(t, taskPathA)
	require.True(t, has)
	assert.Equal(t, b.ID, held.TokenID)
	audit = auditEntries(t, f.repo)
	assert.Equal(t, releases, rowsOf(audit, "task.release", taskPathA), "no row")
	assert.Equal(t, notes, rowsOf(audit, store.ActionTaskNote, taskPathA), "no note")
	page, err := svc.ListTaskNotes(t.Context(), b, f.slug, taskPathA, TaskNotesInput{})
	require.NoError(t, err)
	assert.Len(t, page, 2, "the journal is as the claim read it")

	// A stale release: A's last check passed, B took the lease over, A
	// writes its release — never over B's claim.
	_, err = svc.TaskCreate(t.Context(), a, f.slug, TaskInput{Path: taskPathB, Title: "b"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), a, f.slug, taskPathB, "")
	require.NoError(t, err)
	f.expire(t, taskPathB)
	bb, c, lease, err := svc.held(t.Context(), a, f.slug, taskPathB)
	require.NoError(t, err, "the row is still A's, run out")
	again, err := svc.ClaimTask(t.Context(), b, f.slug, taskPathB, "")
	require.NoError(t, err)
	audit = auditEntries(t, f.repo)
	releases, notes = rowsOf(audit, "task.release", taskPathB), rowsOf(audit, store.ActionTaskNote, taskPathB)
	_, err = svc.releaseHeld(t.Context(), a, bb, c, &lease, "written too late")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), b.Name, "the error says who holds it")
	stale := f.get(t, taskPathB)
	assert.Equal(t, again.Version, stale.Version, "the release was not written")
	assert.Equal(t, okf.TaskInProgress, stale.Status)
	audit = auditEntries(t, f.repo)
	assert.Equal(t, releases, rowsOf(audit, "task.release", taskPathB), "no row")
	assert.Equal(t, notes, rowsOf(audit, store.ActionTaskNote, taskPathB), "no note")
	assert.Empty(t, mustNotes(t, svc, b, taskPathB), "no note in the journal")

	// A release without a handoff is the release of before: the view, the
	// version, no note.
	_, err = svc.ReleaseTask(t.Context(), b, f.slug, taskPathB, "")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskOpen, f.get(t, taskPathB).Status)
	assert.Empty(t, mustNotes(t, svc, b, taskPathB))
	// The same release again: nobody holds the task.
	_, err = svc.ReleaseTaskWithHandoff(t.Context(), b, f.slug, taskPathB, "nobody holds it")
	require.ErrorIs(t, err, ErrTaskNotClaimed)
	assert.Empty(t, mustNotes(t, svc, b, taskPathB))

	// The bound of the text — task_note's: refused before anything is
	// written.
	_, err = svc.ClaimTask(t.Context(), b, f.slug, taskPathB, "")
	require.NoError(t, err)
	for _, tc := range []struct{ name, text string }{
		{"blank", " \n "},
		{"too long", strings.Repeat("н", store.MaxTaskNoteText+1)},
		{"the bound", strings.Repeat("a", store.MaxTaskNoteText)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := svc.ReleaseTaskWithHandoff(t.Context(), b, f.slug, taskPathB, tc.text)
			if tc.name == "the bound" {
				require.NoError(t, err)
				assert.Len(t, []rune(out.Note.Text), store.MaxTaskNoteText)
				return
			}
			assert.ErrorIs(t, err, ErrInvalidTask)
			assert.Nil(t, out)
		})
	}
	_, err = svc.ReleaseTaskWithHandoff(t.Context(), rival, "nowhere", taskPathA, "x")
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.ReleaseTaskWithHandoff(t.Context(), rival, f.slug, "tasks/ghost", "x")
	require.ErrorIs(t, err, store.ErrNotFound)
}

// versionOfRow reads the version an audit row's detail names.
func versionOfRow(t *testing.T, row *store.AuditEntry) int {
	t.Helper()
	return int(mustKey(t, row.Detail, "version").(float64))
}

// mustNotes is the task's journal.
func mustNotes(t *testing.T, svc *Service, tok *store.Token, conceptPath string) []store.TaskNote {
	t.Helper()
	notes, err := svc.ListTaskNotes(t.Context(), tok, "kb", conceptPath, TaskNotesInput{})
	require.NoError(t, err)
	return notes
}

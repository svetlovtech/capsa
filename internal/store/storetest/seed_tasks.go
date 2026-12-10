package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// actorAgent is the actor of a write in the tasks' tests.
const actorAgent = "agent"

// tokenID is a deterministic uuid for a synthetic token: no token is stored, a lease only records the id.
func tokenID(i int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", i) }

// standInHash is any text that changes when its input does: the service's own hash is not the store's to check.
func standInHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// taskConcept is a Task concept with the status, as a transition stores it.
func taskConcept(bundleID, path, status, body string) *store.Concept {
	c := coreConcept(bundleID, path, body)
	c.Type, c.Status = okf.TaskType, status
	c.Content = "---\ntype: Task\nstatus: " + status + "\n---\n" + body
	c.ContentHash = standInHash(c.Content)
	return c
}

// openTask is a Task concept with status open, as a release stores it.
func openTask(b *store.Bundle, path string) *store.Concept {
	return taskConcept(b.ID, path, okf.TaskOpen, "do it")
}

// seedTaskStatus stores a Task concept with the status at version 1 through the one write, and gives its id. Its
// body is the seed's own: a write of a transition's content changes it.
func seedTaskStatus(t *testing.T, r store.Store, b *store.Bundle, path, status string) int64 {
	t.Helper()
	res, err := r.UpsertConceptIn(t.Context(), taskConcept(b.ID, path, status, "seeded"), b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	require.True(t, res.Created)
	return res.ID
}

// seedTask stores a Task concept with status open at version 1, and gives its id.
func seedTask(t *testing.T, r store.Store, b *store.Bundle, path string) int64 {
	t.Helper()
	return seedTaskStatus(t, r, b, path, okf.TaskOpen)
}

// releaseOptions are the options of a release as the service writes it: the version read, the holder's lease
// rule, the audit row — and a handoff when the text is not empty.
func releaseOptions(expected int, token, handoff string) store.WriteOptions {
	return store.WriteOptions{ExpectedVersion: expected, ExceptLeaseOf: token,
		Audit: &store.AuditRow{TokenID: token, Actor: actorAgent, Action: "task.release"}, Handoff: handoff}
}

// releasesOf is the audit rows of task.release.
func releasesOf(t *testing.T, r store.Store) []store.AuditEntry {
	t.Helper()
	rows, err := r.RecentAudit(t.Context(), 500)
	require.NoError(t, err)
	var out []store.AuditEntry
	for _, row := range rows {
		if row.Action == "task.release" {
			out = append(out, row)
		}
	}
	return out
}

// auditRowsOf counts the audit rows of the action.
func auditRowsOf(t *testing.T, r store.Store, action string) int {
	t.Helper()
	rows, err := r.RecentAudit(t.Context(), 500)
	require.NoError(t, err)
	n := 0
	for _, row := range rows {
		if row.Action == action {
			n++
		}
	}
	return n
}

// notesOf is the task's whole journal.
func notesOf(t *testing.T, r store.Store, task int64) []store.TaskNote {
	t.Helper()
	notes, err := r.ListTaskNotes(t.Context(), task, 0, 0)
	require.NoError(t, err)
	return notes
}

// versionOf is the stored version of the concept at the path.
func versionOf(t *testing.T, r store.Store, b *store.Bundle, path string) int64 {
	t.Helper()
	c, err := r.GetConceptOf(t.Context(), b, path)
	require.NoError(t, err)
	return int64(c.Version)
}

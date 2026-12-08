package store

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// openTask is a Task concept with status open, as a release stores it.
func openTask(b *Bundle, path string) *Concept {
	const status = okf.TaskOpen
	c := concept(b.ID, path, "do it")
	c.Type, c.Status = okf.TaskType, status
	c.Content = "---\ntype: Task\nstatus: " + status + "\n---\ndo it"
	c.ContentHash = standInHash(c.Content)
	return c
}

// releaseOptions are the options of a release as the service writes it:
// the version read, the holder's lease rule, the audit row — and a handoff
// when the text is not empty.
func releaseOptions(expected int, token, handoff string) WriteOptions {
	return WriteOptions{ExpectedVersion: expected, ExceptLeaseOf: token,
		Audit: &AuditRow{TokenID: token, Actor: actorAgent, Action: "task.release"}, Handoff: handoff}
}

// releasesOf is the audit rows of task.release.
func releasesOf(t *testing.T, r *Repo) []AuditEntry {
	t.Helper()
	rows, err := r.RecentAudit(t.Context(), 500)
	require.NoError(t, err)
	var out []AuditEntry
	for _, row := range rows {
		if row.Action == "task.release" {
			out = append(out, row)
		}
	}
	return out
}

// A handoff rides the lane that changed the task: it is written with the
// version, in one request, and read back by the same request; a write that
// changes nothing writes none, and a refused one — by the lease, by the
// version — leaves no version, no note and no row. A handoff the write
// cannot carry is refused before anything is sent.
func TestAHandoffRidesTheChangedLane(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "handoff")
	me, other := tokenID(1), tokenID(2)
	const held = "  stopped at step two; next: the migration  "

	type arranged struct {
		id int64
		c  *Concept
		o  WriteOptions
	}
	cases := []struct {
		name     string
		arrange  func(t *testing.T) arranged
		changed  bool  // the write made a version
		notes    int   // the journal after
		releases int   // the rows of task.release this write left
		refused  error // nil: the write landed
	}{
		{name: "with the version", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/with")
			return arranged{id, openTask(b, "tasks/with"), releaseOptions(1, me, held)}
		}, changed: true, notes: 1, releases: 1},
		{name: "no handoff", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/plain")
			return arranged{id, openTask(b, "tasks/plain"), releaseOptions(1, me, "")}
		}, changed: true, notes: 0, releases: 1},
		{name: "unchanged: no version, no note", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/same")
			first := openTask(b, "tasks/same")
			first.BundleID = b.ID
			_, err := r.UpsertConceptIn(t.Context(), first, b, actorAgent, releaseOptions(1, me, ""))
			require.NoError(t, err)
			return arranged{id, openTask(b, "tasks/same"), releaseOptions(2, me, held)}
		}, changed: false, notes: 0, releases: 1},
		{name: "another token's lease", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedTaskStatus(t, r, b, "tasks/held", okf.TaskInProgress)
			_, ok, err := r.ClaimTask(t.Context(), id, other, "other", 10*time.Minute)
			require.NoError(t, err)
			require.True(t, ok)
			return arranged{id, openTask(b, "tasks/held"), releaseOptions(1, me, held)}
		}, changed: false, notes: 0, releases: 0, refused: ErrLeaseHeld},
		{name: "a stale version", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/stale")
			return arranged{id, openTask(b, "tasks/stale"), releaseOptions(2, me, held)}
		}, changed: false, notes: 0, releases: 0, refused: ErrVersionConflict},
		{name: "not a task", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/typed")
			return arranged{id, concept(b.ID, "tasks/typed", "do it"), releaseOptions(1, me, held)}
		}, refused: ErrInvalidTaskNote},
		{name: "no audit row", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/rowless")
			o := releaseOptions(1, me, held)
			o.Audit = nil
			return arranged{id, openTask(b, "tasks/rowless"), o}
		}, refused: ErrInvalidTaskNote},
		{name: "a token of no id", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/idless")
			o := releaseOptions(1, me, held)
			o.Audit.TokenID = ""
			return arranged{id, openTask(b, "tasks/idless"), o}
		}, refused: ErrInvalidTaskNote},
		{name: "too long", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/long")
			return arranged{id, openTask(b, "tasks/long"), releaseOptions(1, me, strings.Repeat("н", MaxTaskNoteText+1))}
		}, refused: ErrInvalidTaskNote},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := tc.arrange(t)
			a.c.BundleID = b.ID
			before := len(releasesOf(t, r))
			res, err := r.UpsertConceptIn(t.Context(), a.c, b, actorAgent, a.o)
			if tc.refused != nil {
				require.ErrorIs(t, err, tc.refused)
				assert.Nil(t, res.Note)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.changed, res.Changed)
			}
			after := releasesOf(t, r)
			assert.Equal(t, tc.releases, len(after)-before, "the rows of task.release this write left")
			assert.Zero(t, auditRowsOf(t, r, ActionTaskNote), "a handoff is the release's own row, never a row of its own")
			notes := notesOf(t, r, a.id)
			assert.Len(t, notes, tc.notes)
			for _, row := range after {
				assert.NotContains(t, string(row.Detail), "stopped at step two", "the row carries identifiers, never the text")
			}
			if !tc.changed {
				assert.Nil(t, res.Note)
				return
			}
			assert.Equal(t, int64(2), versionOf(t, r, a.id), "the version and the note are one write")
			if tc.notes == 0 {
				assert.Nil(t, res.Note, "no handoff, no note in the answer")
				return
			}
			require.NotNil(t, res.Note, "the note comes back with the version")
			require.Len(t, notes, 1)
			assert.Equal(t, strings.TrimSpace(held), notes[0].Text, "trimmed")
			assert.Equal(t, me, notes[0].Actor, "the token's id, as every note's actor is")
			assert.False(t, notes[0].At.IsZero())
			assert.Equal(t, notes[0], *res.Note, "the answer is the journal's note")
		})
	}
}

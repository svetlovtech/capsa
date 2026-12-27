package storetest

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Tasks is the suite of the tasks and their leases: the claim, the queue, the ranks, the notes and the handoff.
func Tasks(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("one of eight workers claims", func(t *testing.T) { claimRace(t, newStore(t)) })
	t.Run("the lease's two times are the server's", func(t *testing.T) { leaseTimesAreTheServers(t, newStore(t)) })
	t.Run("the lifecycle of a claim", func(t *testing.T) { claimLifecycle(t, newStore(t)) })
	t.Run("the renewal and the release are the holder's", func(t *testing.T) {
		renewAndReleaseAreTheHolders(t, newStore(t))
	})
	t.Run("a note lands for the holder alone", func(t *testing.T) { addTaskNote(t, newStore(t)) })
	t.Run("the bound of a note's text", func(t *testing.T) { addTaskNoteTextBound(t, newStore(t)) })
	t.Run("the journal's pages, counts and heads", func(t *testing.T) { listTaskNotes(t, newStore(t)) })
	t.Run("a claim reads the journal back", func(t *testing.T) { claimReadsTheJournalBack(t, newStore(t)) })
	t.Run("a note is not OKF content", func(t *testing.T) { taskNoteIsNotOKFContent(t, newStore(t)) })
	t.Run("a task's delete drops its notes", func(t *testing.T) { taskDeleteDropsItsNotes(t, newStore(t)) })
	t.Run("the queue hands the first ready task", func(t *testing.T) { claimNextReadyTask(t, newStore(t)) })
	t.Run("the queue is in the board's order", func(t *testing.T) { claimNextReadyTaskIsTheBoardsOrder(t, newStore(t)) })
	t.Run("a task's addressee is written, read and listed", func(t *testing.T) {
		taskAssigneeIsWrittenReadAndListed(t, newStore(t))
	})
	t.Run("a malformed addressee is refused, nothing written", func(t *testing.T) {
		taskAssigneeMalformedIsRefused(t, newStore(t))
	})
	t.Run("a task with no addressee is addressed to nobody", func(t *testing.T) {
		taskWithoutAssigneeIsAddressedToNobody(t, newStore(t))
	})
	t.Run("the tasks addressed to nobody are a listing of their own", func(t *testing.T) {
		taskOfNoAddresseeIsListedAlone(t, newStore(t))
	})
	t.Run("the queue passes over a task addressed to another", func(t *testing.T) {
		claimNextReadyTaskPassesOverAnotherAddressed(t, newStore(t))
	})
	t.Run("three workers pull three different tasks", func(t *testing.T) {
		claimNextReadyTaskConcurrently(t, newStore(t))
	})
	t.Run("workers drain the queue, none taken twice", func(t *testing.T) {
		claimNextReadyTaskDrainsTheQueue(t, newStore(t))
	})
	t.Run("the janitor returns what ran out, lowest id first", func(t *testing.T) {
		janitorReturnsWhatRanOut(t, newStore(t))
	})
	t.Run("a lease taken again before the janitor's pass stands", func(t *testing.T) {
		aTakeoverKeepsItsLease(t, newStore(t))
	})
	t.Run("the claim carries the holder's identity", func(t *testing.T) {
		claimCarriesTheHoldersIdentity(t, newStore(t))
	})
	t.Run("a write under a lease is refused by the two rules", func(t *testing.T) {
		aWriteUnderALease(t, newStore(t))
	})
	t.Run("an identifier outside the grammar is refused", func(t *testing.T) {
		claimRefusesAnIdentifierOutsideTheGrammar(t, newStore(t))
	})
	t.Run("a reorder is one guarded set", func(t *testing.T) { setTaskRank(t, newStore(t)) })
	t.Run("a renumber is guarded and writes no row", func(t *testing.T) { renumberTaskRanks(t, newStore(t)) })
	t.Run("a task written with no rank takes its creation time", func(t *testing.T) {
		updateIntoTaskGetsTheDefaultRank(t, newStore(t))
	})
	t.Run("a task with a rank is written through both lanes", func(t *testing.T) {
		taskWithARankIsWrittenThroughBothLanes(t, newStore(t))
	})

	// A handoff rides the lane that changed the task: it is written with
	// the version, in one request, and read back by the same request; a write that
	// changes nothing writes none, and a refused one — by the lease, by the
	// version — leaves no version, no note and no row. A handoff the write
	// cannot carry is refused before anything is sent.
	t.Run("a handoff rides the changed lane", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "handoff")
		me, other := tokenID(1), tokenID(2)
		const held = "  stopped at step two; next: the migration  "

		type arranged struct {
			id int64
			c  *store.Concept
			o  store.WriteOptions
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
				id := seedTask(t, r, b, "tasks/with")
				return arranged{id, openTask(b, "tasks/with"), releaseOptions(1, me, held)}
			}, changed: true, notes: 1, releases: 1},
			{name: "no handoff", arrange: func(t *testing.T) arranged {
				t.Helper()
				id := seedTask(t, r, b, "tasks/plain")
				return arranged{id, openTask(b, "tasks/plain"), releaseOptions(1, me, "")}
			}, changed: true, notes: 0, releases: 1},
			{name: "unchanged: no version, no note", arrange: func(t *testing.T) arranged {
				t.Helper()
				id := seedTask(t, r, b, "tasks/same")
				first := openTask(b, "tasks/same")
				first.BundleID = b.ID
				_, err := r.UpsertConceptIn(t.Context(), first, b, actorAgent, releaseOptions(1, me, ""))
				require.NoError(t, err)
				return arranged{id, openTask(b, "tasks/same"), releaseOptions(2, me, held)}
			}, changed: false, notes: 0, releases: 1},
			{name: "another token's lease", arrange: func(t *testing.T) arranged {
				t.Helper()
				id := seedTaskStatus(t, r, b, "tasks/held", okf.TaskInProgress)
				_, ok, err := r.ClaimTaskRowBy(t.Context(), id, other, store.Claimant{Holder: "other"}, 10*time.Minute)
				require.NoError(t, err)
				require.True(t, ok)
				return arranged{id, openTask(b, "tasks/held"), releaseOptions(1, me, held)}
			}, changed: false, notes: 0, releases: 0, refused: store.ErrLeaseHeld},
			{name: "a stale version", arrange: func(t *testing.T) arranged {
				t.Helper()
				id := seedTask(t, r, b, "tasks/stale")
				return arranged{id, openTask(b, "tasks/stale"), releaseOptions(2, me, held)}
			}, changed: false, notes: 0, releases: 0, refused: store.ErrVersionConflict},
			{name: "not a task", arrange: func(t *testing.T) arranged {
				t.Helper()
				id := seedTask(t, r, b, "tasks/typed")
				return arranged{id, coreConcept(b.ID, "tasks/typed", "do it"), releaseOptions(1, me, held)}
			}, refused: store.ErrInvalidTaskNote},
			{name: "no audit row", arrange: func(t *testing.T) arranged {
				t.Helper()
				id := seedTask(t, r, b, "tasks/rowless")
				o := releaseOptions(1, me, held)
				o.Audit = nil
				return arranged{id, openTask(b, "tasks/rowless"), o}
			}, refused: store.ErrInvalidTaskNote},
			{name: "a token of no id", arrange: func(t *testing.T) arranged {
				t.Helper()
				id := seedTask(t, r, b, "tasks/idless")
				o := releaseOptions(1, me, held)
				o.Audit.TokenID = ""
				return arranged{id, openTask(b, "tasks/idless"), o}
			}, refused: store.ErrInvalidTaskNote},
			{name: "too long", arrange: func(t *testing.T) arranged {
				t.Helper()
				id := seedTask(t, r, b, "tasks/long")
				return arranged{id, openTask(b, "tasks/long"), releaseOptions(1, me, strings.Repeat("н", store.MaxTaskNoteText+1))}
			}, refused: store.ErrInvalidTaskNote},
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
				assert.Zero(t, noteRowsOf(t, r), "a handoff is the release's own row, never a row of its own")
				notes := notesOf(t, r, a.id)
				assert.Len(t, notes, tc.notes)
				for _, row := range after {
					assert.NotContains(t, string(row.Detail), "stopped at step two", "the row carries identifiers, never the text")
				}
				if !tc.changed {
					assert.Nil(t, res.Note)
					return
				}
				assert.Equal(t, int64(2), versionOf(t, r, b, a.c.Path), "the version and the note are one write")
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
	})
}

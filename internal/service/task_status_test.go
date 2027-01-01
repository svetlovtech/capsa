package service

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Complete, fail, release and a renewal are the transitions of a claimed task: each starts from in_progress
// alone, and asks the lease first. A task closed while its lease stayed — the status write landed, the release
// of the lease after it did not — is not reopened by a release, written failed by a fail or written done again
// by a complete, and its lease is not extended by a renewal: each is refused naming the status and the
// transition, and nothing is written — no version, no row, no note, and the lease as it stood. An open task
// under its holder's lease, a claim whose status write never landed, is refused the same way. A task nobody
// holds is not claimed, whatever its status: the lease's answer comes first.
func TestCompleteFailReleaseAndRenewStartFromInProgressAlone(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 10 * time.Minute})
	svc := f.svc
	worker := token(t, svc, store.ScopeWrite)
	transitions := []struct {
		name, refused string
		carries       string // what the call carries beside the transition, as the subtest's name says
		call          func(tok *store.Token, p string) error
	}{
		{"renew", "renew", "", func(tok *store.Token, p string) error {
			_, err := svc.RenewTask(t.Context(), tok, "kb", p)
			return err
		}},
		{"complete", "complete", "", func(tok *store.Token, p string) error {
			_, err := svc.CompleteTask(t.Context(), tok, "kb", p)
			return err
		}},
		{"complete", "complete", " with a note", func(tok *store.Token, p string) error {
			_, err := svc.CompleteTaskWithNote(t.Context(), tok, "kb", p, "the last word")
			return err
		}},
		{"fail", "fail", "", func(tok *store.Token, p string) error {
			_, err := svc.FailTask(t.Context(), tok, "kb", p, "why")
			return err
		}},
		{"fail", "fail", " with a note", func(tok *store.Token, p string) error {
			_, err := svc.FailTaskWithNote(t.Context(), tok, "kb", p, "why", "the last word")
			return err
		}},
		{"release", "release", "", func(tok *store.Token, p string) error {
			_, err := svc.ReleaseTask(t.Context(), tok, "kb", p)
			return err
		}},
		{"release", "release", " with a handoff", func(tok *store.Token, p string) error {
			_, err := svc.ReleaseTaskWithHandoff(t.Context(), tok, "kb", p, "where I stopped")
			return err
		}},
	}
	for i, tr := range transitions {
		for _, status := range []string{okf.TaskDone, okf.TaskFailed, okf.TaskCancelled, okf.TaskOpen} {
			t.Run(tr.name+tr.carries+" on a "+status+" task", func(t *testing.T) {
				p := "tasks/stuck-" + strconv.Itoa(i) + "-" + status
				_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: p, Title: "a task"})
				require.NoError(t, err)
				_, err = svc.ClaimTask(t.Context(), worker, "kb", p, "")
				require.NoError(t, err)
				// The status as a crash between the status write and the release of the lease leaves it: the lease stands.
				f.setStatusNative(t, p, status)
				before := f.get(t, p)
				lease, has := f.lease(t, p)
				require.True(t, has)
				audit := len(auditEntries(t, f.repo))

				err = tr.call(worker, p)

				require.ErrorIs(t, err, ErrInvalidTask)
				assert.EqualError(t, err, "capsa: invalid task request: "+p+" is "+status+", not in progress — "+tr.refused+" refused",
					"the status and the transition refused, identifiers only")
				after := f.get(t, p)
				assert.Equal(t, status, after.Status, "the task is not written over")
				assert.Equal(t, before.Version, after.Version, "no version")
				assert.Equal(t, before.Content, after.Content)
				row, has := f.lease(t, p)
				require.True(t, has, "the lease stands: a refusal releases nothing")
				assert.True(t, row.LeaseUntil.Equal(lease.LeaseUntil), "and extends nothing")
				assert.Equal(t, audit, len(auditEntries(t, f.repo)), "no row: neither a transition's nor a note's")
				assert.Empty(t, mustNotes(t, svc, worker, p), "no note in the journal")
			})
		}
	}

	// The lease is asked first: a done task nobody holds is not claimed — the lease's answer, before the status's.
	p := "tasks/closed"
	_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: p, Title: "closed"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, "kb", p, "")
	require.NoError(t, err)
	_, err = svc.CompleteTask(t.Context(), worker, "kb", p)
	require.NoError(t, err)
	for _, tr := range transitions {
		if tr.carries != "" {
			continue
		}
		t.Run(tr.name+" on a done task nobody holds", func(t *testing.T) {
			err := tr.call(worker, p)
			require.ErrorIs(t, err, ErrTaskNotClaimed, "the lease's answer, whatever the status")
			assert.NotErrorIs(t, err, ErrInvalidTask)
		})
	}
}

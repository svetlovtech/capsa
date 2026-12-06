package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A claim names who holds it (P3c): what the transport put in the context,
// sieved by the lease's grammar — a value outside it is unknown, never a
// refused claim — on the claim, on the listing, on the audit row; a renewal
// keeps the three, and a release clears them.
func TestTaskClaimNamesTheCaller(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	worker := token(t, svc, store.ScopeWrite)
	for _, p := range []string{"tasks/a", "tasks/b", "tasks/c"} {
		_, err := svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: p, Title: p, Body: "do " + p})
		require.NoError(t, err)
	}
	who := Caller{Session: "ses_1", Harness: "opencode@2.4.1", Machine: "box-1"}
	claimed, err := svc.ClaimTask(WithCaller(t.Context(), who), worker, f.slug, "tasks/a", "")
	require.NoError(t, err)
	assert.Equal(t, "ses_1", claimed.Session)
	assert.Equal(t, "opencode@2.4.1", claimed.Harness)
	assert.Equal(t, "box-1", claimed.Machine)
	assert.False(t, claimed.ClaimedAt.IsZero())
	assert.Equal(t, worker.Name, claimed.Holder)

	// The audit row carries identifiers only: the holder and the three.
	row := mustAudit(t, f.repo, "task.claim", "tasks/a")
	assert.Equal(t, "ses_1", mustKey(t, row.Detail, "session"))
	assert.Equal(t, "opencode@2.4.1", mustKey(t, row.Detail, "harness"))
	assert.Equal(t, "box-1", mustKey(t, row.Detail, "machine"))

	// The listing's lease is the same identity, with from when until when.
	rows, _, err := svc.ListTasks(t.Context(), worker, f.slug, TaskFilter{Status: "in_progress"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].Lease)
	assert.Equal(t, LeaseView{Holder: worker.Name, Session: "ses_1", Harness: "opencode@2.4.1", Machine: "box-1",
		ClaimedAt: claimed.ClaimedAt, ExpiresAt: claimed.LeaseExpiresAt}, *rows[0].Lease)

	// A renewal keeps the three.
	again, err := svc.RenewTask(WithCaller(t.Context(), who), worker, f.slug, "tasks/a", "")
	require.NoError(t, err)
	assert.Equal(t, "ses_1", again.Session)
	assert.Equal(t, "opencode@2.4.1", again.Harness)
	assert.Equal(t, "box-1", again.Machine)

	// A value outside the grammar, from a source the caller did not choose,
	// is dropped: unknown, and the claim stands.
	bad, err := svc.ClaimTask(WithCaller(t.Context(), Caller{Machine: "not a machine!", Session: "ses_2"}), worker, f.slug, "tasks/b", "")
	require.NoError(t, err)
	assert.Equal(t, Unknown, bad.Machine, "dropped, never refused")
	assert.Equal(t, "ses_2", bad.Session, "the one that is valid is kept")
	lease, ok, err := f.repo.GetTaskLease(t.Context(), f.id(t, "tasks/b"))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "ses_2", lease.Session)
	assert.Equal(t, "", lease.Machine, "absent on the node")
	assert.Equal(t, "", lease.Harness)
	row = mustAudit(t, f.repo, "task.claim", "tasks/b")
	var detail map[string]any
	require.NoError(t, json.Unmarshal(row.Detail, &detail))
	assert.NotContains(t, detail, "machine", "a dropped value reaches no audit row")
	assert.Equal(t, "ses_2", detail["session"])

	// No source: unknown in the view, absent on the node.
	bare, err := svc.ClaimNextTask(t.Context(), worker, f.slug, "", "")
	require.NoError(t, err)
	require.NotNil(t, bare)
	assert.Equal(t, "tasks/c", bare.Path)
	assert.Equal(t, Unknown, bare.Session)
	assert.Equal(t, Unknown, bare.Harness)
	assert.Equal(t, Unknown, bare.Machine)

	// The release clears all seven: no lease is left on the task.
	_, err = svc.ReleaseTask(t.Context(), worker, f.slug, "tasks/a", "")
	require.NoError(t, err)
	_, ok, err = f.repo.GetTaskLease(t.Context(), f.id(t, "tasks/a"))
	require.NoError(t, err)
	assert.False(t, ok, "the release cleared the lease")
	row = mustAudit(t, f.repo, "task.release", "tasks/a")
	assert.Equal(t, "ses_1", mustKey(t, row.Detail, "session"))
}

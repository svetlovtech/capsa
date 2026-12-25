package service

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// assignAfterRead is the store of a claim whose task is assigned to another account between the caller's read and
// the lease: the seam is armed on the lease's read — the first request after the service judged the addressee —,
// and the assign is written through the service before the lease's answer comes back.
type assignAfterRead struct {
	store.Store
	armed  atomic.Bool
	assign func() error
}

func (a *assignAfterRead) GetTaskLease(ctx context.Context, conceptID int64) (store.TaskLease, bool, error) {
	lease, has, err := a.Store.GetTaskLease(ctx, conceptID)
	if err == nil && a.armed.CompareAndSwap(true, false) {
		err = a.assign()
	}
	return lease, has, err
}

// A task in progress with no lease is claimable, and its claim writes a status the file already carries: the
// addressee is judged again on the read made under the lease, so a task assigned to another account between the
// caller's read and the lease is refused — the addressee named — and the claim is undone, as a task that is no
// longer claimable is.
func TestAClaimJudgesTheAddresseeAgainUnderTheLease(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	_, err := f.svc.console.AddUser(t.Context(), "cli:user", "ada", testPassword)
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), writer, "kb", "tasks/zombie",
		"---\ntype: Task\ntitle: zombie\nstatus: "+okf.TaskInProgress+"\n---\nwork\n")
	require.NoError(t, err)

	seam := &assignAfterRead{Store: f.repo}
	svc := New(seam, nil, slog.New(slog.DiscardHandler), Config{})
	claimer := token(t, svc, store.ScopeWrite)
	seam.armed.Store(true)
	seam.assign = func() error {
		_, err := f.svc.AssignTask(t.Context(), writer, "kb", "tasks/zombie", "ada")
		return err
	}
	_, err = svc.ClaimTask(t.Context(), claimer, "kb", "tasks/zombie", "")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), "ada", "the refusal names the addressee")

	stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), "tasks/zombie")
	require.NoError(t, err)
	assert.Equal(t, "ada", stored.Assignee, "the assign landed between the read and the lease")
	_, has, err := f.repo.GetTaskLease(t.Context(), stored.ID)
	require.NoError(t, err)
	assert.False(t, has, "the claim is undone: no lease stands")
}

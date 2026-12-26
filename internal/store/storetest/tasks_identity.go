package storetest

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// identityOf is what a lease names of its holder's session, harness and machine.
func identityOf(l *store.TaskLease) [3]string {
	return [3]string{l.Session, l.Harness, l.Machine}
}

// The claim carries the holder's identity: what the claimant named of its session, harness and machine is written
// by the claim and read back by it, kept by a renewal and named by every read of the lease. A claim that names the
// holder alone leaves the three empty. The release and the janitor take them with the lease.
func claimCarriesTheHoldersIdentity(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "who")
	task := seedTask(t, r, b, "tasks/one")
	who := store.Claimant{Holder: "worker", Session: "ses_abc123", Harness: "opencode", Machine: "vps-1"}
	full := store.TaskLease{Session: who.Session, Harness: who.Harness, Machine: who.Machine}
	want := identityOf(&full)

	// The claim's own request wrote them and read them back.
	got, ok, err := r.ClaimTaskRowBy(ctx, task, tokenID(1), who, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, want, identityOf(&got.TaskLease))
	assert.Equal(t, who.Holder, got.Holder)

	// A renewal keeps who took the lease: only the end moves.
	renewed, ok, err := r.RenewTaskLease(ctx, b.ID, task, tokenID(1), testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, want, identityOf(&renewed))

	// The board's read, and the point read.
	leases, err := r.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, leases, 1)
	assert.Equal(t, want, identityOf(&leases[0]))
	assert.Equal(t, who.Holder, leases[0].Holder)
	one, has, err := r.GetTaskLease(ctx, task)
	require.NoError(t, err)
	require.True(t, has)
	assert.Equal(t, want, identityOf(&one))

	// The queue's claim is the same request as a claim by id.
	queued := seedTask(t, r, b, "tasks/queued")
	fromQueue, ok, err := r.ClaimNextReadyTaskIn(ctx, b, "tasks/q", "", tokenID(2), who, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, queued, fromQueue.ConceptID)
	assert.Equal(t, want, identityOf(&fromQueue.TaskLease), "written by the queue's claim and read back by it")
	assert.Equal(t, who.Holder, fromQueue.Holder)

	// The release takes the lease; the next claim names the holder alone, and the three are empty.
	ok, err = r.ReleaseTaskLease(ctx, b.ID, task, tokenID(1))
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, hasLease(t, r, task))
	next, ok, err := r.ClaimTaskRowBy(ctx, task, tokenID(2), store.Claimant{Holder: "other"}, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, [3]string{}, identityOf(&next.TaskLease), "a claim that names nobody leaves the three empty")
	assert.Equal(t, "other", next.Holder)

	// The janitor takes a lease that ran out with its identity.
	lost := seedTaskStatus(t, r, b, "tasks/lost", okf.TaskInProgress)
	_, ok, err = r.ClaimTaskRowBy(ctx, lost, tokenID(3), who, 0)
	require.NoError(t, err)
	require.True(t, ok)
	stale, err := r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	assert.Equal(t, who.Holder, stale[0].Holder, "the holder of the lost lease is named")
	assert.False(t, hasLease(t, r, lost))
	after, ok, err := r.ClaimTaskRowBy(ctx, lost, tokenID(4), store.Claimant{Holder: "later"}, testLease)
	require.NoError(t, err)
	require.True(t, ok, "in progress and free, it is claimable")
	assert.Equal(t, [3]string{}, identityOf(&after.TaskLease), "the janitor cleared the identity with the lease")
}

// Each of the three identifiers is refused outside its grammar, through the claim by the id and through the
// queue's — before anything is sent: the task is as free as it was. The grammar's whole alphabet passes.
func claimRefusesAnIdentifierOutsideTheGrammar(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "grammar")
	task := seedTaskStatus(t, r, b, "tasks/one", okf.TaskOpen)

	for _, tc := range []struct{ name, value string }{
		{"a space", "opencode 2"},
		{"a slash", "a/b"},
		{"a newline", "a\nb"},
		{"a quote", `"a"`},
		{"another alphabet", "сессия"},
		{"a hundred and one", strings.Repeat("a", 101)},
	} {
		for _, who := range []store.Claimant{{Session: tc.value}, {Harness: tc.value}, {Machine: tc.value}} {
			who.Holder = "worker"
			_, ok, err := r.ClaimTaskRowBy(ctx, task, tokenID(1), who, testLease)
			require.ErrorIs(t, err, store.ErrBadClaimant, "%s: the claim by id", tc.name)
			assert.False(t, ok)
			_, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "", "", tokenID(1), who, testLease)
			require.ErrorIs(t, err, store.ErrBadClaimant, "%s: the queue", tc.name)
			assert.False(t, ok)
		}
	}
	assert.False(t, hasLease(t, r, task), "refused before anything was sent: the task is as free as it was")

	// The grammar's whole alphabet passes, a hundred characters included —
	// and `@`, the transport's form of a harness.
	has := false
	for _, value := range []string{"a", "A0._@:-", "opencode", strings.Repeat("a", 100)} {
		ok, err := r.ReleaseTaskLease(ctx, b.ID, task, tokenID(1))
		require.NoError(t, err)
		if has {
			require.True(t, ok)
		}
		who := store.Claimant{Holder: "worker", Session: value, Harness: value, Machine: value}
		got, ok, err := r.ClaimTaskRowBy(ctx, task, tokenID(1), who, testLease)
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, [3]string{value, value, value}, identityOf(&got.TaskLease))
		has = true
	}
}

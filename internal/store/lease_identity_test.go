package store

import (
	"encoding/json"
	"strings"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// The lease names who holds a task — a session, a harness and a machine
// set in the claim's own request, read by the listing, gone at the
// release and at the janitor's. An empty one is absent on the node.

// leaseFour are the lease's properties before the holder's three.
var leaseFour = []string{leaseToken, leaseHolder, leaseClaimedAt, leaseUntil}

// leasePropsOf reads which of the lease's seven properties the task's node
// carries: an absent one is not there — never a null (doc.go).
func leasePropsOf(t *testing.T, r *Repo, task int64) map[string]bool {
	t.Helper()
	q := helix.ReadQuery("lease_props_of")
	q.VarAs("n", helix.G().N(helix.NodeID(uint64(task))).ValueMap(leaseProps...))
	var out map[string]json.RawMessage
	require.NoError(t, r.read(t.Context(), q.Returning("n"), &out))
	rows, err := Rows(out["n"])
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NoError(t, rows[0].Err())
	present := map[string]bool{}
	for _, p := range append(leaseFour, leaseIdentity...) {
		present[p] = rows[0].Has(p)
	}
	return present
}

// identityOf is the three identifiers of a lease, for a comparison.
func identityOf(l *TaskLease) [3]string {
	return [3]string{l.Session, l.Harness, l.Machine}
}

func TestClaimCarriesTheHoldersIdentity(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "who")
	task, _ := seedTask(t, r, b, "tasks/one")
	who := Claimant{Holder: claimantWorker, Session: "ses_abc123", Harness: harnessOpencode, Machine: "vps-1"}
	want := [3]string{who.Session, who.Harness, who.Machine}

	// The claim's own request wrote them and read them back.
	got, ok, err := r.ClaimTaskRowBy(ctx, task, tokenID(1), who, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, want, identityOf(&got.TaskLease))
	assert.Equal(t, who.Holder, got.Holder)
	for p, present := range leasePropsOf(t, r, task) {
		assert.True(t, present, "%s is on the node", p)
	}

	// A renewal keeps who took the lease: only the end moves.
	renewed, ok, err := r.RenewTaskLease(ctx, task, tokenID(1), testLease)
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

	// The release takes all seven.
	ok, err = r.ReleaseTaskLease(ctx, task, tokenID(1))
	require.NoError(t, err)
	require.True(t, ok)
	for p, present := range leasePropsOf(t, r, task) {
		assert.False(t, present, "%s is gone", p)
	}
	_, has, err = r.GetTaskLease(ctx, task)
	require.NoError(t, err)
	assert.False(t, has)
}

func TestAnEmptyIdentifierIsAbsent(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "empty")
	task, _ := seedTask(t, r, b, "tasks/one")

	// A claim that names nobody — the holder alone, as every claim before
	// this step: the three are unknown, and absent on the node.
	got, ok, err := r.ClaimTaskRow(ctx, task, tokenID(1), claimantWorker, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, [3]string{}, identityOf(&got.TaskLease))
	present := leasePropsOf(t, r, task)
	for _, p := range leaseIdentity {
		assert.False(t, present[p], "%s is absent", p)
	}
	for _, p := range leaseFour {
		assert.True(t, present[p], "%s is on the node", p)
	}

	// The lease runs out; the next holder names a session and a harness.
	expireLease(t, r, task)
	who := Claimant{Holder: "next", Session: "ses_2", Harness: "claude-code@2.0.76"}
	got, ok, err = r.ClaimTaskRowBy(ctx, task, tokenID(2), who, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, [3]string{"ses_2", "claude-code@2.0.76", ""}, identityOf(&got.TaskLease))
	present = leasePropsOf(t, r, task)
	assert.True(t, present[leaseSession], "a takeover writes the new holder's")
	assert.True(t, present[leaseHarness])
	assert.False(t, present[leaseMachine], "and an empty one stays absent")

	// It runs out again; the one after names nobody: nothing of the holder
	// before stays on the node.
	expireLease(t, r, task)
	got, ok, err = r.ClaimTaskRowBy(ctx, task, tokenID(3), Claimant{}, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, [3]string{}, identityOf(&got.TaskLease))
	present = leasePropsOf(t, r, task)
	for _, p := range leaseFour {
		assert.True(t, present[p], "%s is on the node", p)
	}
	for _, p := range leaseIdentity {
		assert.False(t, present[p], "%s: nothing of the holder before stays", p)
	}
}

func TestJanitorClearsTheHoldersIdentity(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "janitor")
	task := seedTaskStatus(t, r, b, "tasks/dead", okf.TaskInProgress)
	who := Claimant{Holder: claimantWorker, Session: "ses_1", Harness: harnessCLI, Machine: "host-1"}
	_, ok, err := r.ClaimTaskRowBy(ctx, task, tokenID(1), who, testLease)
	require.NoError(t, err)
	require.True(t, ok)

	// The worker died and its lease ran out: the janitor clears all seven
	// and still names the holder.
	expireLease(t, r, task)
	stale, err := r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	assert.Equal(t, "tasks/dead", stale[0].Path)
	assert.Equal(t, who.Holder, stale[0].Holder)
	for p, present := range leasePropsOf(t, r, task) {
		assert.False(t, present, "%s is gone", p)
	}
	leases, err := r.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	assert.Empty(t, leases)
}

func TestClaimNextReadyCarriesTheHoldersIdentity(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "queue")
	seedTask(t, r, b, pathTasksA)
	who := Claimant{Holder: "w1", Session: "ses_q", Harness: harnessOpencode, Machine: "m"}

	// The queue's claim is the same request as a claim by id.
	got, ok, err := r.ClaimNextReadyTaskBy(t.Context(), b.ID, "", tokenID(1), who, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, [3]string{who.Session, who.Harness, who.Machine}, identityOf(&got.TaskLease))
	for p, present := range leasePropsOf(t, r, got.ConceptID) {
		assert.True(t, present, "%s is on the node", p)
	}

	// And a claim that carries no Claimant names nobody.
	seedTask(t, r, b, pathTasksB)
	next, ok, err := r.ClaimNextReadyTask(t.Context(), b.ID, pathTasksB, tokenID(2), "w2", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, [3]string{}, identityOf(&next.TaskLease))
}

func TestClaimRefusesAnIdentifierOutsideTheGrammar(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "grammar")
	task := seedTaskStatus(t, r, b, "tasks/one", okf.TaskOpen)

	// Each of the three, through the claim by id and the queue's claim.
	for _, tc := range []struct{ name, value string }{
		{"a space", "opencode 2"},
		{"a slash", "a/b"},
		{"a newline", "a\nb"},
		{"a quote", `"a"`},
		{"another alphabet", "сессия"},
		{"a hundred and one", strings.Repeat("a", 101)},
	} {
		for _, who := range []Claimant{{Session: tc.value}, {Harness: tc.value}, {Machine: tc.value}} {
			who.Holder = claimantWorker
			_, ok, err := r.ClaimTaskRowBy(ctx, task, tokenID(1), who, testLease)
			require.ErrorIs(t, err, ErrBadClaimant, "%s: the claim by id", tc.name)
			assert.False(t, ok)
			_, ok, err = r.ClaimNextReadyTaskBy(ctx, b.ID, "", tokenID(1), who, testLease)
			require.ErrorIs(t, err, ErrBadClaimant, "%s: the queue", tc.name)
			assert.False(t, ok)
		}
	}
	// Refused before anything was sent: the task is as free as it was.
	_, has, err := r.GetTaskLease(ctx, task)
	require.NoError(t, err)
	assert.False(t, has)

	// The grammar's whole alphabet passes, a hundred characters included —
	// and `@`, the transport's form of a harness.
	for _, value := range []string{"a", "A0._@:-", harnessOpencode, strings.Repeat("a", 100)} {
		ok, err := r.ReleaseTaskLease(ctx, task, tokenID(1))
		require.NoError(t, err)
		if has {
			require.True(t, ok)
		}
		who := Claimant{Holder: claimantWorker, Session: value, Harness: value, Machine: value}
		got, ok, err := r.ClaimTaskRowBy(ctx, task, tokenID(1), who, testLease)
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, [3]string{value, value, value}, identityOf(&got.TaskLease))
		has = true
	}
}

package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The two lease rules of a changed write, judged on the server's clock. Another token's lease refuses the write, ran
// out or not; a writer with no token of its own is refused by a live lease alone; the holder's own lease is never in
// its way. A refused write leaves the version.
func aWriteUnderALease(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "under-lease")
	me, other := tokenID(1), tokenID(2)
	const path = "tasks/a"
	id := seedTask(t, r, b, path)
	leaseHeldBy(t, r, id, me, "holder", testLease)
	next := openTask(b, path)

	cases := []struct {
		name string
		o    store.WriteOptions
	}{
		{name: "another token's lease", o: store.WriteOptions{ExceptLeaseOf: other}},
		{name: "a writer with no token of its own", o: store.WriteOptions{AnyLeaseRefuses: true}},
	}
	for i := range cases { // by index: a WriteOptions is too large to copy for nothing
		_, err := r.UpsertConceptIn(ctx, next, b, actorAgent, cases[i].o)
		require.ErrorIs(t, err, store.ErrLeaseHeld, cases[i].name)
		assert.Equal(t, int64(1), versionOf(t, r, b, path), "a refused write leaves the version")
	}
	res, err := r.UpsertConceptIn(ctx, next, b, actorAgent, store.WriteOptions{ExceptLeaseOf: me})
	require.NoError(t, err, "the holder's own lease is not in its way")
	assert.Equal(t, 2, res.Version)

	// Once the lease ran out: a token's rule still counts the row, the rule without a token does not.
	const late = "tasks/late"
	leaseRanOut(t, r, seedTask(t, r, b, late), me, "holder")
	again := openTask(b, late)
	_, err = r.UpsertConceptIn(ctx, again, b, actorAgent, store.WriteOptions{ExceptLeaseOf: other})
	require.ErrorIs(t, err, store.ErrLeaseHeld, "another token waits for the janitor")
	res, err = r.UpsertConceptIn(ctx, again, b, actorAgent, store.WriteOptions{AnyLeaseRefuses: true})
	require.NoError(t, err, "a lease that ran out does not refuse a writer that cannot claim")
	assert.Equal(t, 2, res.Version)
}

// A lease taken again before the janitor's pass is the new holder's: live, it is neither cleared nor returned, and
// the lease read names the one who took it.
func aTakeoverKeepsItsLease(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "takeover")
	id := seedTaskStatus(t, r, b, "tasks/a", okf.TaskInProgress)
	leaseRanOut(t, r, id, tokenID(1), "first")
	_, ok, err := r.ClaimTaskRowBy(t.Context(), id, tokenID(2), store.Claimant{Holder: "second"}, testLease)
	require.NoError(t, err)
	require.True(t, ok, "an in_progress task whose lease ran out is claimable")

	stale, err := r.ExpireTaskLeases(t.Context(), 100)
	require.NoError(t, err)
	assert.Empty(t, stale, "a live lease is left alone, whoever took it since")
	lease := leaseOf(t, r, id)
	assert.Equal(t, tokenID(2), lease.TokenID, "the claim that landed keeps its lease")
	assert.Equal(t, "second", lease.Holder)
}

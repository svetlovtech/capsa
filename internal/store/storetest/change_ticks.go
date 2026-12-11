package storetest

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// ChangeTicks is the suite of the feed's pulse: the changes at or since a time, newest first, cut to a number of
// rows, under a token's bundles. The walk of the query log is each store's own, and is not here.
func ChangeTicks(t *testing.T, newStore Factory) {
	t.Helper()

	r := newStore(t)
	ctx := t.Context()
	since := time.Now().Add(-time.Hour)
	alpha := seedBundle(t, r, "alpha")
	beta := seedBundle(t, r, "beta")
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, pathNotesA, nil))
	require.NoError(t, r.Audit(ctx, "", actorAnn, actionConceptPut, beta.ID, "notes/b", nil))
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptDelete, alpha.ID, "notes/old", nil))
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionTokenCreate, "", "agent", nil))
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, "notes/c", json.RawMessage(`{"changed":false}`)))

	ticks, cut, err := r.ChangeTicks(ctx, since, nil, 10)
	require.NoError(t, err)
	require.Len(t, ticks, 3, "a token's row and a write that changed nothing are not changes")
	assert.Equal(t, []string{actionConceptDelete, actionConceptPut, actionConceptPut}, tickKinds(ticks), "newest first")
	assert.Equal(t, actorAnn, ticks[0].Actor)
	assert.False(t, cut, "the window was read whole")

	ticks, cut, err = r.ChangeTicks(ctx, since, nil, 2)
	require.NoError(t, err)
	require.Len(t, ticks, 2)
	assert.Equal(t, []string{actionConceptDelete, actionConceptPut}, tickKinds(ticks), "the newest are answered")
	assert.True(t, cut, "cut at the number of rows")

	ticks, _, err = r.ChangeTicks(ctx, since, []string{beta.ID}, 10)
	require.NoError(t, err)
	require.Len(t, ticks, 1)
	assert.Equal(t, actionConceptPut, ticks[0].Kind, "a row of another bundle, or of none, never appears")

	ticks, _, err = r.ChangeTicks(ctx, since, []string{"00000000-0000-0000-0000-000000000000"}, 10)
	require.NoError(t, err)
	assert.Empty(t, ticks, "an unknown bundle")

	ticks, cut, err = r.ChangeTicks(ctx, time.Now().Add(time.Hour), nil, 10)
	require.NoError(t, err)
	assert.Empty(t, ticks, "nothing at or since a time to come")
	assert.False(t, cut)
}

// tickKinds are the kinds of a list of the pulse's rows, in their order.
func tickKinds(ticks []store.ChangeTick) []string {
	out := make([]string, len(ticks))
	for i := range ticks {
		out[i] = ticks[i].Kind
	}
	return out
}

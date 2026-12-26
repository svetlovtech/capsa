package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Freshness is the suite of the freshness, through the store: the live documents counted by base — those past
// their stale_after at the clock, those whose stale_after is malformed apart and in no other count —, the
// bundles' restriction as the statement's filter, a Task in no count, and a concept in the trash counted
// nowhere. The rows are written now; the clock is moved around them.
func Freshness(t *testing.T, newStore Factory) {
	t.Helper()
	ctx := t.Context()
	r := newStore(t)
	ops := seedBundle(t, r, "ops")
	beta := seedBundle(t, r, "beta")
	now := time.Now()
	write := func(b *store.Bundle, path string, after *time.Time, malformed bool) {
		c := coreConcept(b.ID, path, "# "+path+"\n\nThe body of the note.")
		c.StaleAfter, c.StaleMalformed = after, malformed
		_, err := r.UpsertConceptIn(ctx, c, b, actorAnn, store.WriteOptions{})
		require.NoError(t, err, path)
	}
	write(ops, "notes/fresh", nil, false)
	write(ops, "notes/past", &[]time.Time{now.Add(-time.Hour)}[0], false)
	write(ops, "notes/old", &[]time.Time{now.Add(-time.Hour)}[0], false)
	write(ops, "notes/malformed", nil, true)
	// Malformed with an instant beside it: counted apart, never among the stale.
	write(ops, "notes/both", &[]time.Time{now.Add(-time.Hour)}[0], true)
	write(beta, "notes/beta-past", &[]time.Time{now.Add(-time.Hour)}[0], false)
	seedTask(t, r, ops, "tasks/x")
	_, err := r.TrashConcept(ctx, ops.ID, "notes/past", store.WriteOptions{}, store.AuditRow{Actor: actorAnn, Action: store.ActionConceptDelete})
	require.NoError(t, err, "the trash")

	t.Run("every base: a row a base, by its id, the counts as the fixture wrote them", func(t *testing.T) {
		got, err := r.Freshness(ctx, now, nil)
		require.NoError(t, err)
		assert.ElementsMatch(t, []store.FreshnessCounts{
			{BundleID: beta.ID, Documents: 1, Stale: 1},
			{BundleID: ops.ID, Documents: 4, Stale: 1, Malformed: 2},
		}, got)
	})
	t.Run("a base alone: the restriction is the statement's filter", func(t *testing.T) {
		got, err := r.Freshness(ctx, now, []string{beta.ID})
		require.NoError(t, err)
		assert.Equal(t, []store.FreshnessCounts{{BundleID: beta.ID, Documents: 1, Stale: 1}}, got)
	})
	t.Run("the clock: nothing is stale before any stale_after", func(t *testing.T) {
		got, err := r.Freshness(ctx, now.Add(-2*time.Hour), nil)
		require.NoError(t, err)
		assert.ElementsMatch(t, []store.FreshnessCounts{
			{BundleID: beta.ID, Documents: 1},
			{BundleID: ops.ID, Documents: 4, Malformed: 2},
		}, got)
	})
	t.Run("a bundle the token may not read is in no row", func(t *testing.T) {
		got, err := r.Freshness(ctx, now, []string{"00000000-0000-0000-0000-000000000000"})
		require.NoError(t, err)
		assert.Empty(t, got)
	})
}

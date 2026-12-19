package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// ReadsWeekly is the suite of the record of a week, through the store: the snapshot of a closed week written once —
// a second pass writes nothing —, the newest week, the difference of two snapshots as a week's reads under the
// bound, the token's restriction as the statement's filter, a concept in the trash in no row, and the prune of the
// ninth week. The counters are grown by hand; the clock is the test's — a Monday, and the Mondays after it.
func ReadsWeekly(t *testing.T, newStore Factory) {
	t.Helper()
	ctx := t.Context()
	r := newStore(t)
	ops := seedBundle(t, r, "ops")
	beta := seedBundle(t, r, "beta")
	a := seedFull(t, r, ops, &conceptSpec{path: "a", typ: typeNote, content: "the body of a"})
	b := seedFull(t, r, ops, &conceptSpec{path: "b", typ: typeNote, content: "the body of b"})
	c := seedFull(t, r, beta, &conceptSpec{path: "c", typ: typeNote, content: "the body of c"})
	monday := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	next := monday.AddDate(0, 0, 7)
	grow := func(deltas ...store.ReadDelta) {
		t.Helper()
		require.NoError(t, r.GrowReads(ctx, deltas))
	}
	snapshot := func(week time.Time) int {
		t.Helper()
		n, err := r.SnapshotReads(ctx, week, week.AddDate(0, 0, 7))
		require.NoError(t, err)
		return n
	}
	growth := func(last, before, earlier time.Time, bundles []string) ([]store.WeekReads, store.WeeksStanding) {
		t.Helper()
		rows, stood, err := r.ReadsGrowth(ctx, last, before, earlier, 2000, 10, bundles)
		require.NoError(t, err)
		return rows, stood
	}
	byPath := func(rows []store.WeekReads) map[string]store.WeekReads {
		out := map[string]store.WeekReads{}
		for _, w := range rows {
			out[w.Path] = w
		}
		return out
	}

	t.Run("nothing stands before the first pass", func(t *testing.T) {
		week, stands, err := r.LatestReadsWeek(ctx)
		require.NoError(t, err)
		assert.False(t, stands)
		assert.Zero(t, week)
	})
	// Use in thousandths — an opening 1000, a show at its weight: a 3000, b 1500, c 1000.
	grow([]store.ReadDelta{{ConceptID: a, Opened: 2, ShownW: 1000}, {ConceptID: b, ShownVector: 3, ShownW: 1500}, {ConceptID: c, Opened: 1}}...)
	t.Run("a snapshot of a closed week: a row a concept read, written once", func(t *testing.T) {
		assert.Equal(t, 3, snapshot(monday))
		assert.Equal(t, 0, snapshot(monday), "a pass that runs again writes nothing twice")
		week, stands, err := r.LatestReadsWeek(ctx)
		require.NoError(t, err)
		assert.True(t, stands)
		assert.True(t, week.Equal(monday), "the week is named by its Monday")
	})
	// The next week: a 2500 more, b 800, c 4000.
	grow([]store.ReadDelta{{ConceptID: a, Opened: 2, ShownW: 500}, {ConceptID: b, ShownVector: 2, ShownW: 800}, {ConceptID: c, Opened: 4}}...)
	snapshot(next)

	t.Run("the difference of two snapshots is the week's reads; a document under the bound is in no row", func(t *testing.T) {
		rows, stood := growth(next, monday, monday.AddDate(0, 0, -7), nil)
		assert.Equal(t, store.WeeksStanding{Last: true, Before: true}, stood, "two weeks stand, not the one before them")
		require.Len(t, rows, 2, "a and c: b's 800 is under two thousand")
		assert.Equal(t, []string{"c", "a"}, readPathsOfWeekly(rows), "the most read first")
		by := byPath(rows)
		assert.Equal(t, int64(4000), by["c"].Last.Use-by["c"].Before.Use, "four openings in the week")
		assert.Equal(t, int64(2500), by["a"].Last.Use-by["a"].Before.Use)
		assert.Equal(t, store.WeekSnapshot{Use: 3000, Stands: true}, by["a"].Before)
		assert.False(t, by["a"].Earlier.Stands, "the week before that one was never recorded")
		assert.Equal(t, beta.ID, by["c"].BundleID)
	})
	t.Run("the bundles' restriction is the statement's filter", func(t *testing.T) {
		rows, _ := growth(next, monday, monday.AddDate(0, 0, -7), []string{beta.ID})
		assert.Equal(t, []string{"c"}, readPathsOfWeekly(rows))
		rows, _ = growth(next, monday, monday.AddDate(0, 0, -7), []string{ops.ID})
		assert.Equal(t, []string{"a"}, readPathsOfWeekly(rows))
	})
	t.Run("a concept in the trash is in no row; its rows of the weeks before stand", func(t *testing.T) {
		_, err := r.TrashConcept(ctx, beta.ID, "c", store.WriteOptions{}, store.AuditRow{Actor: actorAnn, Action: store.ActionConceptDelete})
		require.NoError(t, err)
		rows, _ := growth(next, monday, monday.AddDate(0, 0, -7), nil)
		assert.Equal(t, []string{"a"}, readPathsOfWeekly(rows))
	})
	t.Run("nine weeks: the oldest is pruned, the rest stand", func(t *testing.T) {
		for i := 2; i < store.WeeksKept+1; i++ {
			// a and b are read and live; c is in the trash: two rows a week.
			assert.Equal(t, 2, snapshot(monday.AddDate(0, 0, 7*i)), "week %d", i)
		}
		last := monday.AddDate(0, 0, 7*store.WeeksKept)
		week, stands, err := r.LatestReadsWeek(ctx)
		require.NoError(t, err)
		assert.True(t, stands)
		assert.True(t, week.Equal(last))
		gone, err := r.PruneReadsWeekly(ctx, monday.AddDate(0, 0, 7))
		require.NoError(t, err)
		assert.Equal(t, 3, gone, "the rows of the first week, c's among them")
		_, stood := growth(last, last.AddDate(0, 0, -7), last.AddDate(0, 0, -14), nil)
		assert.Equal(t, store.WeeksStanding{Last: true, Before: true, Earlier: true}, stood)
		rows, stood := growth(monday, monday.AddDate(0, 0, -7), monday.AddDate(0, 0, -14), nil)
		assert.Empty(t, rows)
		assert.Equal(t, store.WeeksStanding{}, stood, "the first week is gone")
	})
}

// readPathsOfWeekly is the order the growth answered.
func readPathsOfWeekly(rows []store.WeekReads) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Path
	}
	return out
}

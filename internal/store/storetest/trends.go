package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Trends is the suite of the trends, through the store: two windows back to back — the events counted in each
// (the documents first written, the change feed's rows, the searches that found nothing) and the states read at
// each window's end (the live documents and the live bundles) —, the bundles' restriction as the statement's
// filter, and that a Task is not a document but is a concept live on Home's figure, and a concept in the trash is
// counted nowhere. The rows are written now;
// the windows are moved around them.
func Trends(t *testing.T, newStore Factory) {
	t.Helper()
	ctx := t.Context()
	r := newStore(t)
	ops := seedBundle(t, r, "ops")
	beta := seedBundle(t, r, "beta")
	// write stores a note with the audit row the write carries: a row of the change feed goes with each.
	write := func(path string) {
		body := "# " + path + "\n\nThe body of the note."
		_, err := r.UpsertConceptIn(ctx, coreConcept(ops.ID, path, body), ops, "agent", store.WriteOptions{Audit: &store.AuditRow{Actor: actorAgent, Action: actionConceptPut}})
		require.NoError(t, err, path)
	}
	write("notes/a")
	write("notes/b")
	_, err := r.UpsertConceptIn(ctx, coreConcept(beta.ID, "notes/c", "# notes/c\n\nThe body of the note."), beta, "agent",
		store.WriteOptions{Audit: &store.AuditRow{Actor: actorAgent, Action: actionConceptPut}})
	require.NoError(t, err, "notes/c")
	seedTask(t, r, ops, "tasks/x")
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "a search with hits", "", modeVector, time.Millisecond, 3, nil, nil, nil))
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "a search without", "", modeFTS, time.Millisecond, 0, nil, nil, nil))
	// week is two windows of seven days back to back, this one ending at end: the rows the fixture wrote stand
	// in the last second, and the windows are moved around them.
	now := time.Now()
	week := func(end time.Time) store.TrendWindow {
		return store.TrendWindow{LastFrom: end.Add(-14 * 24 * time.Hour), ThisFrom: end.Add(-7 * 24 * time.Hour), ThisUntil: end}
	}

	t.Run("the week that holds the fixture counts its rows, and the week before none", func(t *testing.T) {
		got, err := r.Trends(ctx, week(now.Add(time.Hour)), nil)
		require.NoError(t, err)
		assert.Equal(t, [2]int{0, 3}, got.Documents, "the notes alone: a Task is not a document")
		assert.Equal(t, [2]int{0, 2}, got.Bundles)
		assert.Equal(t, [2]int{0, 4}, got.Concepts, "live at the end of each window — the Task among them, as Home counts: nothing stood a week ago")
		assert.Equal(t, [2]int{0, 1}, got.Misses, "the search without hits alone is a miss")
		assert.Equal(t, 0, got.Changes[0], "no write a week ago")
		assert.GreaterOrEqual(t, got.Changes[1], 3, "the writes of the fixture are in the feed")
	})

	t.Run("the windows are back to back: a row written at the seam belongs to this window alone", func(t *testing.T) {
		// This window began an hour ago: the fixture, written in the last second, is inside it and in no other.
		got, err := r.Trends(ctx, week(now.Add(7*24*time.Hour-time.Hour)), nil)
		require.NoError(t, err)
		assert.Equal(t, [2]int{0, 3}, got.Documents)
		assert.Equal(t, [2]int{0, 2}, got.Bundles)
		assert.Equal(t, [2]int{0, 4}, got.Concepts, "written inside this window, the Task too, and live at its end")
		assert.Equal(t, 0, got.Changes[0])
		assert.GreaterOrEqual(t, got.Changes[1], 3)
	})

	t.Run("two windows that ended before the fixture stand empty — the states too", func(t *testing.T) {
		got, err := r.Trends(ctx, week(now.Add(-24*time.Hour)), nil)
		require.NoError(t, err)
		assert.Equal(t, store.TrendsCounts{}, *got, "nothing was written and nothing stood a day ago")
	})

	t.Run("the bundles given are the statement's filter, on every count alike", func(t *testing.T) {
		got, err := r.Trends(ctx, week(now.Add(time.Hour)), []string{beta.ID})
		require.NoError(t, err)
		assert.Equal(t, [2]int{0, 1}, got.Documents)
		assert.Equal(t, [2]int{0, 1}, got.Concepts)
		assert.Equal(t, [2]int{0, 1}, got.Bundles, "the given bundle alone: the Task is another bundle's")
		assert.Equal(t, [2]int{0, 0}, got.Misses, "a miss logged with no bundle is not the bundle's")
		assert.Equal(t, 1, got.Changes[1], "the write of the given bundle alone: three notes were written, in two bundles")
	})

	t.Run("a concept in the trash is not a document", func(t *testing.T) {
		write("notes/gone")
		gone, err := r.GetConcept(ctx, ops.ID, "notes/gone")
		require.NoError(t, err)
		_, err = r.TrashConcept(ctx, ops.ID, "notes/gone", store.WriteOptions{ExpectedVersion: gone.Version}, store.AuditRow{Actor: "test", Action: store.ActionConceptDelete})
		require.NoError(t, err)
		got, err := r.Trends(ctx, week(now.Add(time.Hour)), nil)
		require.NoError(t, err)
		assert.Equal(t, [2]int{0, 3}, got.Documents)
		assert.Equal(t, [2]int{0, 4}, got.Concepts)
	})
}

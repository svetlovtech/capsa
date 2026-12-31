package storetest

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// auditRows are the feed's newest rows.
func auditRows(t *testing.T, r store.Store) []store.AuditEntry {
	t.Helper()
	rows, err := r.RecentAudit(t.Context(), 500)
	require.NoError(t, err)
	return rows
}

// auditRowsOfAction are the audit rows of an action, newest first.
func auditRowsOfAction(t *testing.T, r store.Store, action string) []store.AuditEntry {
	t.Helper()
	var of []store.AuditEntry
	for _, row := range auditRows(t, r) {
		if row.Action == action {
			of = append(of, row)
		}
	}
	return of
}

// auditOfAction reads the one row of an action, newest first.
func auditOfAction(t *testing.T, r store.Store, action string) store.AuditEntry {
	t.Helper()
	rows := auditRowsOfAction(t, r, action)
	require.NotEmpty(t, rows, "the audit row %s", action)
	return rows[0]
}

// rankAt is the stored rank of the concept at the path, read as a page of the board reads it.
func rankAt(t *testing.T, r store.Store, b *store.Bundle, path string) *int64 {
	t.Helper()
	c, err := r.GetConceptOf(t.Context(), b, path)
	require.NoError(t, err)
	return c.Rank
}

// mapKeys are a map's keys, for a key-set assertion.
func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// The reorder is one guarded set: the rank moves, the version does not, and the row of the feed names the task and
// the rank alone. A lease of another token refuses it, naming the holder, and the holder's own passes. Anything
// else is not found: another bundle's, another path's, an unknown id. A refused reorder writes nothing — no rank,
// no row.
func setTaskRank(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "board")
	const path = "tasks/a"
	id := seedTask(t, r, b, path)
	rows := len(auditRowsOfAction(t, r, store.ActionTaskReorder))
	audit := store.AuditRow{TokenID: tokenID(1), Actor: "board", Extra: map[string]any{"renumbered": 3, "before": "tasks/b"}}

	require.NoError(t, r.SetTaskRank(ctx, id, 5000, tokenID(1), audit, b, path))
	require.NotNil(t, rankAt(t, r, b, path))
	assert.Equal(t, int64(5000), *rankAt(t, r, b, path))
	c, err := r.GetConceptOf(ctx, b, path)
	require.NoError(t, err)
	assert.Equal(t, 1, c.Version, "no version is written")
	assert.Equal(t, rows+1, len(auditRowsOfAction(t, r, store.ActionTaskReorder)), "one row, under the lane")
	entry := auditOfAction(t, r, store.ActionTaskReorder)
	assert.Equal(t, path, entry.Path)
	// The row is read back as JSON: a value is compared, never the text's spacing.
	var detail map[string]any
	require.NoError(t, json.Unmarshal(entry.Detail, &detail))
	assert.Equal(t, float64(5000), detail["rank"])
	assert.Equal(t, float64(3), detail["renumbered"])
	assert.Equal(t, float64(id), detail["task"])
	assert.ElementsMatch(t, []string{"task", "rank", "renumbered", "changed", "before"},
		mapKeys(detail), "identifiers and the rank alone: no title, no body, no holder")

	// A lease of another token refuses it, naming the holder; the holder's
	// own passes.
	leaseHeldBy(t, r, id, tokenID(2), "other", testLease)
	err = r.SetTaskRank(ctx, id, 7, tokenID(1), audit, b, path)
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	var held *store.LeaseHeldError
	require.ErrorAs(t, err, &held, "the refusal names the holder")
	assert.NotEmpty(t, held.Holder)
	require.NotNil(t, rankAt(t, r, b, path))
	assert.Equal(t, int64(5000), *rankAt(t, r, b, path), "a refused reorder writes nothing")
	assert.Equal(t, rows+1, len(auditRowsOfAction(t, r, store.ActionTaskReorder)), "and no row")
	require.NoError(t, r.SetTaskRank(ctx, id, 7, tokenID(2), audit, b, path))
	require.NotNil(t, rankAt(t, r, b, path))
	assert.Equal(t, int64(7), *rankAt(t, r, b, path))

	// Anything else is not found: another bundle's, another path's, an
	// unknown id.
	other := seedBundle(t, r, "other")
	require.ErrorIs(t, r.SetTaskRank(ctx, id, 9, tokenID(2), audit, other, path), store.ErrNotFound)
	require.ErrorIs(t, r.SetTaskRank(ctx, id, 9, tokenID(2), audit, b, "tasks/elsewhere"), store.ErrNotFound)
	require.ErrorIs(t, r.SetTaskRank(ctx, 999_999, 9, tokenID(2), audit, b, path), store.ErrNotFound)
	require.NotNil(t, rankAt(t, r, b, path))
	assert.Equal(t, int64(7), *rankAt(t, r, b, path))
}

// A renumber keeps the column's order and spreads its numbers: no row of the feed, and a rank that moved since it
// was read is never overwritten. A move that read no rank lands on a task only while it has none.
func renumberTaskRanks(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "spread")
	paths := []string{"tasks/a", "tasks/b", "tasks/c"}
	ids := make([]int64, len(paths))
	for i, path := range paths {
		ids[i] = seedTask(t, r, b, path)
		// The bookkeeping's row names no actor.
		require.NoError(t, r.SetTaskRank(ctx, ids[i], int64(1_700_000_000_000+i), tokenID(1), store.AuditRow{}, b, path))
	}
	seeded := auditRowsOfAction(t, r, store.ActionTaskReorder)
	require.Len(t, seeded, 3)
	for _, row := range seeded {
		assert.Empty(t, row.Actor, "a row written with no actor is read back with an empty one")
	}
	rows := len(auditRows(t, r))

	moves := []store.TaskRank{
		{ID: ids[0], Path: paths[0], Was: new(int64(1_700_000_000_000)), Becomes: 10_000},
		{ID: ids[1], Path: paths[1], Was: new(int64(1_700_000_000_001)), Becomes: 20_000},
		{ID: ids[2], Path: paths[2], Was: new(int64(1_700_000_000_002)), Becomes: 30_000}}
	written, err := r.RenumberTaskRanks(ctx, tokenID(1), moves)
	require.NoError(t, err)
	assert.Equal(t, 3, written)
	for i, want := range []int64{10_000, 20_000, 30_000} {
		require.NotNil(t, rankAt(t, r, b, paths[i]))
		assert.Equal(t, want, *rankAt(t, r, b, paths[i]))
	}
	assert.Len(t, auditRows(t, r), rows, "bookkeeping: no audit row")

	// The same moves again: every rank moved since they were read.
	written, err = r.RenumberTaskRanks(ctx, tokenID(1), moves[1:])
	require.NoError(t, err)
	assert.Zero(t, written)
	require.NotNil(t, rankAt(t, r, b, paths[1]))
	assert.Equal(t, int64(20_000), *rankAt(t, r, b, paths[1]))

	// A move that read no rank writes no task that has one.
	written, err = r.RenumberTaskRanks(ctx, tokenID(1), []store.TaskRank{{ID: ids[0], Path: paths[0], Becomes: 40_000}})
	require.NoError(t, err)
	assert.Zero(t, written)
	require.NotNil(t, rankAt(t, r, b, paths[0]))
	assert.Equal(t, int64(10_000), *rankAt(t, r, b, paths[0]))
}

// A concept rewritten into a Task gets its default rank in the same write — the creation's instant: a task without
// a rank is on no page of the queue. An update that names no rank keeps the rank that is there.
func updateIntoTaskGetsTheDefaultRank(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "into")
	const path = "tasks/x"
	_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, path, "a note"), b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	stored, err := r.GetConceptOf(ctx, b, path)
	require.NoError(t, err)
	require.Nil(t, stored.Rank, "a concept that is not a task has no rank")
	createdAt := stored.CreatedAt

	task := coreConcept(b.ID, path, "a note, and now a task")
	task.Type, task.Status = okf.TaskType, okf.TaskOpen
	_, err = r.UpsertConceptIn(ctx, task, b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	stored, err = r.GetConceptOf(ctx, b, path)
	require.NoError(t, err)
	require.NotNil(t, stored.Rank, "the same write gave it a rank")
	assert.Equal(t, createdAt.UnixMilli(), *stored.Rank, "the creation's instant, in milliseconds")

	again := coreConcept(b.ID, path, "a note, and now a task, edited")
	again.Type, again.Status = okf.TaskType, okf.TaskOpen
	again.Rank = new(int64(42))
	_, err = r.UpsertConceptIn(ctx, again, b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	again.Rank = nil
	again.Body, again.Content = "a note, and now a task, edited again", task.Content+" again"
	again.ContentHash = standInHash(again.Body)
	_, err = r.UpsertConceptIn(ctx, again, b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	stored, err = r.GetConceptOf(ctx, b, path)
	require.NoError(t, err)
	require.NotNil(t, stored.Rank)
	assert.Equal(t, int64(42), *stored.Rank, "an update that names no rank keeps the stored one")
}

// A Task whose file names a rank is stored with it: through the lane that creates and through the lane that
// changes.
func taskWithARankIsWrittenThroughBothLanes(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "lanes")
	const path = "tasks/ranked"
	c := coreConcept(b.ID, path, "a ranked task")
	c.Type, c.Status, c.Rank = okf.TaskType, okf.TaskOpen, new(int64(77))
	_, err := r.UpsertConceptIn(ctx, c, b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	stored, err := r.GetConceptOf(ctx, b, path)
	require.NoError(t, err)
	require.NotNil(t, stored.Rank)
	assert.Equal(t, int64(77), *stored.Rank, "the file's rank, through the create lane")

	c.Body, c.Content = "a ranked task, edited", c.Content+" again"
	c.ContentHash = standInHash(c.Body)
	c.Rank = new(int64(88))
	_, err = r.UpsertConceptIn(ctx, c, b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	stored, err = r.GetConceptOf(ctx, b, path)
	require.NoError(t, err)
	require.NotNil(t, stored.Rank)
	assert.Equal(t, int64(88), *stored.Rank, "through the changed lane")
}

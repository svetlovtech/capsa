package store

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// The reorder is one guarded set: the rank moves, the version does not, and
// the row of the feed names the task and the rank alone (P3g).
func TestSetTaskRank(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "board")
	id, key := seedTask(t, r, b, "tasks/a")
	rows := auditRowsOf(t, r, ActionTaskReorder)
	audit := AuditRow{TokenID: tokenID(1), Actor: "board", Extra: map[string]any{"renumbered": 3, "before": "tasks/b"}}

	require.NoError(t, r.SetTaskRank(ctx, id, 5000, tokenID(1), audit, b, "tasks/a"))
	assert.Equal(t, int64(5000), rankOf(t, r, id))
	c, err := r.GetConcept(ctx, b.ID, "tasks/a")
	require.NoError(t, err)
	require.NotNil(t, c.Rank, "a concept read carries the rank")
	assert.Equal(t, int64(5000), *c.Rank)
	assert.Equal(t, 1, c.Version, "no version is written")
	assert.Equal(t, rows+1, auditRowsOf(t, r, ActionTaskReorder), "one row, under the lane")
	entry := auditOfAction(t, r, ActionTaskReorder)
	assert.Equal(t, "tasks/a", entry.Path)
	assert.Contains(t, string(entry.Detail), `"rank":5000`)
	assert.Contains(t, string(entry.Detail), `"renumbered":3`)
	assert.Contains(t, string(entry.Detail), `"task":`+fmt.Sprint(id))
	var detail map[string]any
	require.NoError(t, json.Unmarshal(entry.Detail, &detail))
	assert.ElementsMatch(t, []string{"task", "rank", "renumbered", "changed", "before"},
		mapKeys(detail), "identifiers and the rank alone: no title, no body, no holder")

	// A lease of another token refuses it, naming the holder; the holder's
	// own passes.
	lease(t, r, id, tokenID(2), 60_000)
	err = r.SetTaskRank(ctx, id, 7, tokenID(1), audit, b, "tasks/a")
	require.ErrorIs(t, err, ErrLeaseHeld)
	held, ok := err.(*LeaseHeldError)
	require.True(t, ok, "the refusal names the holder")
	assert.NotEmpty(t, held.Holder)
	assert.Equal(t, int64(5000), rankOf(t, r, id), "a refused reorder writes nothing")
	assert.Equal(t, rows+1, auditRowsOf(t, r, ActionTaskReorder), "and no row")
	require.NoError(t, r.SetTaskRank(ctx, id, 7, tokenID(2), audit, b, "tasks/a"))
	assert.Equal(t, int64(7), rankOf(t, r, id))

	// Anything else is not found: another bundle's, another path's, an
	// unknown id.
	other := seedBundle(t, r, "other")
	assert.ErrorIs(t, r.SetTaskRank(ctx, id, 9, tokenID(2), audit, other, "tasks/a"), ErrNotFound)
	assert.ErrorIs(t, r.SetTaskRank(ctx, id, 9, tokenID(2), audit, b, "tasks/elsewhere"), ErrNotFound)
	assert.ErrorIs(t, r.SetTaskRank(ctx, 999_999, 9, tokenID(2), audit, b, "tasks/a"), ErrNotFound)
	assert.Equal(t, int64(7), rankOf(t, r, id))
	assert.Equal(t, key, b.Slug+"/tasks/a")
}

// auditOfAction reads the one row of an action, newest first.
func auditOfAction(t *testing.T, r *Repo, action string) AuditEntry {
	t.Helper()
	rows, err := r.RecentAudit(t.Context(), 500)
	require.NoError(t, err)
	for _, row := range rows {
		if row.Action == action {
			return row
		}
	}
	t.Fatalf("no audit row %s", action)
	return AuditEntry{}
}

// A renumber keeps the column's order and spreads its numbers: no row of
// the feed, and a rank that moved meanwhile is never overwritten.
func TestRenumberTaskRanks(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "spread")
	first := seedOldTask(t, r, b, "tasks/a", 1_700_000_000_000, true)
	second := seedOldTask(t, r, b, "tasks/b", 1_700_000_000_001, true)
	third := seedOldTask(t, r, b, "tasks/c", 1_700_000_000_002, true)
	// The second and the third carry a rank already — the first does not.
	require.NoError(t, r.SetTaskRank(ctx, second, 1_700_000_000_001, tokenID(1), AuditRow{}, b, "tasks/b"))
	require.NoError(t, r.SetTaskRank(ctx, third, 1_700_000_000_002, tokenID(1), AuditRow{}, b, "tasks/c"))
	rows := len(mustAuditRows(t, r))

	moves := []TaskRank{{ID: first, Path: "tasks/a", Becomes: 10_000},
		{ID: second, Path: "tasks/b", Was: ptr(int64(1_700_000_000_001)), Becomes: 20_000},
		{ID: third, Path: "tasks/c", Was: ptr(int64(1_700_000_000_002)), Becomes: 30_000}}
	written, err := r.RenumberTaskRanks(ctx, moves)
	require.NoError(t, err)
	assert.Equal(t, 3, written)
	assert.Equal(t, int64(10_000), rankOf(t, r, first), "a task without a rank is written while it has none")
	assert.Equal(t, int64(20_000), rankOf(t, r, second))
	assert.Equal(t, int64(30_000), rankOf(t, r, third))
	assert.Len(t, mustAuditRows(t, r), rows, "bookkeeping: no audit row")

	// The same moves again: every rank moved since they were read.
	written, err = r.RenumberTaskRanks(ctx, moves[1:])
	require.NoError(t, err)
	assert.Zero(t, written)
	assert.Equal(t, int64(20_000), rankOf(t, r, second))
}

func ptr(v int64) *int64 { return &v }

func mustAuditRows(t *testing.T, r *Repo) []AuditEntry {
	t.Helper()
	rows, err := r.RecentAudit(t.Context(), 500)
	require.NoError(t, err)
	return rows
}

// A concept rewritten into a Task gets its default rank in the same write —
// the creation's instant, as the create lane gives one (ruling of
// 2026-12-05): a task without a rank is on no page of the queue. An update
// that names no rank keeps the rank that is there.
func TestUpdateIntoTaskGetsTheDefaultRank(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "into")
	_, err := r.UpsertConceptIf(ctx, concept(b.ID, "tasks/x", "a note"), "agent", WriteOptions{})
	require.NoError(t, err)
	stored, err := r.GetConcept(ctx, b.ID, "tasks/x")
	require.NoError(t, err)
	require.Nil(t, stored.Rank, "a concept that is not a task has no rank")
	createdAt := stored.CreatedAt

	task := concept(b.ID, "tasks/x", "a note, and now a task")
	task.Type, task.Status = okf.TaskType, okf.TaskOpen
	_, err = r.UpsertConceptIf(ctx, task, "agent", WriteOptions{})
	require.NoError(t, err)
	stored, err = r.GetConcept(ctx, b.ID, "tasks/x")
	require.NoError(t, err)
	require.NotNil(t, stored.Rank, "the same write gave it a rank")
	assert.Equal(t, Millis(createdAt), *stored.Rank, "the creation's instant, in milliseconds")

	again := concept(b.ID, "tasks/x", "a note, and now a task, edited")
	again.Type, again.Status = okf.TaskType, okf.TaskOpen
	again.Rank = ptr(int64(42))
	_, err = r.UpsertConceptIf(ctx, again, "agent", WriteOptions{})
	require.NoError(t, err)
	again.Rank = nil
	again.Body, again.Content = "a note, and now a task, edited again", task.Content+" again"
	again.ContentHash = standInHash(again.Body)
	_, err = r.UpsertConceptIf(ctx, again, "agent", WriteOptions{})
	require.NoError(t, err)
	stored, err = r.GetConcept(ctx, b.ID, "tasks/x")
	require.NoError(t, err)
	require.NotNil(t, stored.Rank)
	assert.Equal(t, int64(42), *stored.Rank, "an update that names no rank keeps the stored one")
}

// A Task whose file names a rank is written whole when both lanes are built
// — no expected version, no must-not-exist: a parameter is declared once a
// lane, and one request that declared `rank` twice was refused whole
// ("the request: rank: helix: duplicate parameter").
func TestTaskWithARankIsWrittenThroughBothLanes(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "lanes")
	c := concept(b.ID, "tasks/ranked", "a ranked task")
	c.Type, c.Status, c.Rank = okf.TaskType, okf.TaskOpen, ptr(int64(77))
	_, err := r.UpsertConceptIf(ctx, c, "agent", WriteOptions{})
	require.NoError(t, err)
	stored, err := r.GetConcept(ctx, b.ID, "tasks/ranked")
	require.NoError(t, err)
	require.NotNil(t, stored.Rank)
	assert.Equal(t, int64(77), *stored.Rank, "the file's rank, through the create lane")

	c.Body, c.Content = "a ranked task, edited", c.Content+" again"
	c.ContentHash = standInHash(c.Body)
	c.Rank = ptr(int64(88))
	_, err = r.UpsertConceptIf(ctx, c, "agent", WriteOptions{})
	require.NoError(t, err)
	stored, err = r.GetConcept(ctx, b.ID, "tasks/ranked")
	require.NoError(t, err)
	require.NotNil(t, stored.Rank)
	assert.Equal(t, int64(88), *stored.Rank, "through the changed lane, both lanes built again")
}

// mapKeys are a map's keys, for a key-set assertion.
func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

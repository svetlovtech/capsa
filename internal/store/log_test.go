package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The question an agent asked is content: the column holds it as written,
// and the log view reads it back — and a query 0.1.0 sealed opens with the
// key, and is refused without it.
func TestQueryLogStoresTheQuery(t *testing.T) {
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	require.NoError(t, r.QueryLog(ctx, bundleIDZero, "memory_search", "как задеплоить", "", "vector", 12*time.Millisecond, 1, nil))

	var stored string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT query FROM memory_query_log`).Scan(&stored))
	assert.Equal(t, "как задеплоить", stored, "as written: no write seals")

	queries, err := r.RecentQueries(ctx, 10)
	require.NoError(t, err)
	require.Len(t, queries, 1)
	assert.Equal(t, "как задеплоить", queries[0].Query)
	assert.Equal(t, 12, queries[0].LatencyMs)
	assert.Equal(t, QueryLogEntry{ID: queries[0].ID, Tool: "memory_search", Query: "как задеплоить", Mode: "vector", LatencyMs: 12, Results: 1, CreatedAt: queries[0].CreatedAt}, queries[0])
	assert.NotNil(t, queries[0].CreatedAt)

	// As 0.1.0 left the row.
	sealAs010(ctx, t, r, box)
	require.NoError(t, r.db.QueryRow(ctx, `SELECT query FROM memory_query_log`).Scan(&stored))
	assert.True(t, hasPrefix(stored), "sealed, bound to the table and not to the row")
	_, err = r.RecentQueries(ctx, 10)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no content key is configured")
	r.SetBox(box)
	queries, err = r.RecentQueries(ctx, 10)
	require.NoError(t, err)
	require.Len(t, queries, 1)
	assert.Equal(t, "как задеплоить", queries[0].Query)
}

// An audit row without detail gets an empty object: the column is not null.
func TestAuditDetailDefaultsToAnObject(t *testing.T) {
	r := testRepo(t)
	require.NoError(t, r.Audit(t.Context(), "", "import", "bundle.import", "", "a.md", nil))
	entries, err := r.RecentAudit(t.Context(), 1)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.JSONEq(t, `{}`, string(entries[0].Detail))
	assert.Equal(t, AuditEntry{ID: entries[0].ID, Actor: "import", Action: "bundle.import", Path: "a.md", Detail: []byte(`{}`), CreatedAt: entries[0].CreatedAt}, entries[0])
}

// The change feed shows fifteen kinds of change, and two documents state
// that number in words: docs/mcp.md §6 (the row of `memory_changes`) and
// §6a (how a client learns about changes). A kind added to changeActions
// fails this test, and moves the number in both; one removed, the same. The
// last time it moved unmarked, the documents said fourteen for a day.
func TestChangeActionsCount(t *testing.T) {
	require.Len(t, changeActions, 15,
		"a kind of change was added or removed: docs/mcp.md §6 and §6a state this number in words")
	seen := make(map[string]bool, len(changeActions))
	for _, action := range changeActions {
		assert.False(t, seen[action], "%s is listed once", action)
		seen[action] = true
	}
	assert.Contains(t, seen, "episode.consolidate", "the mark of the consolidation queue is a change (journal 016)")
}

package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Journal is the suite of the journal, through the store: what a row keeps — the key of the concept a call
// reads and the keys of the documents a read of several answers among it —, how a page and its filters read,
// what the retention deletes, and that the database refuses a kind that is not one of the two.
func Journal(t *testing.T, newStore Factory) {
	t.Helper()
	ctx := t.Context()
	r := newStore(t)
	at := time.Date(2026, 12, 11, 19, 0, 0, 0, time.UTC)
	older := at.Add(-48 * time.Hour)
	tool := store.JournalEntry{At: at, TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_search", Bundle: "notes", Status: store.JournalAnswered, Ms: 12}
	route := store.JournalEntry{At: at.Add(time.Second), TokenID: "tok-2", Actor: "admin:ops", Kind: store.JournalAPI, Name: "GET /api/admin/bundles/{slug}/concepts/{path...}",
		Bundle: "ops", Target: "ops/runbook", Status: "200", Ms: 3}
	batch := store.JournalEntry{At: at.Add(2 * time.Second), TokenID: "tok-2", Actor: "agent", Kind: store.JournalTool, Name: "memory_get",
		Bundle: "ops", Target: "ops/notes/a", Targets: []string{"ops/notes/a", "ops/notes/b", "ops/notes/c"}, Status: store.JournalAnswered, Ms: 5}
	old := store.JournalEntry{At: older, TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_whoami", Status: store.JournalRefused, Ms: 0}
	for _, e := range []*store.JournalEntry{&old, &tool, &route, &batch} {
		require.NoError(t, r.Journal(ctx, *e))
	}

	t.Run("a page is the rows after the cursor, oldest first, and the head", func(t *testing.T) {
		rows, head, more, err := r.JournalPage(ctx, 0, 10, "", "", "")
		require.NoError(t, err)
		require.Len(t, rows, 4)
		assert.False(t, more)
		assert.Equal(t, "memory_whoami", rows[0].Name, "the oldest row first")
		assert.Equal(t, []int64{rows[0].Seq, rows[0].Seq + 1, rows[0].Seq + 2, rows[0].Seq + 3}, []int64{rows[0].Seq, rows[1].Seq, rows[2].Seq, rows[3].Seq},
			"the numbers follow the writes")
		assert.Equal(t, head, rows[3].Seq, "the head is the newest row's number")
		// What a row keeps is what was written, the time in UTC, and the slug and the key empty where none was named.
		assert.Equal(t, store.JournalEntry{Seq: rows[1].Seq, At: at, TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_search",
			Bundle: "notes", Status: store.JournalAnswered, Ms: 12}, rows[1], "a call that reads no concept answers an empty target and no targets")
		assert.Equal(t, store.JournalEntry{Seq: rows[2].Seq, At: at.Add(time.Second), TokenID: "tok-2", Actor: "admin:ops", Kind: store.JournalAPI,
			Name: "GET /api/admin/bundles/{slug}/concepts/{path...}", Bundle: "ops", Target: "ops/runbook", Targets: []string{"ops/runbook"}, Status: "200", Ms: 3},
			rows[2], "the key round-trips, and a row with a key and no list answers a list of one: the shape of a row older than the column")
		assert.Equal(t, store.JournalEntry{Seq: rows[3].Seq, At: at.Add(2 * time.Second), TokenID: "tok-2", Actor: "agent", Kind: store.JournalTool,
			Name: "memory_get", Bundle: "ops", Target: "ops/notes/a", Targets: []string{"ops/notes/a", "ops/notes/b", "ops/notes/c"}, Status: store.JournalAnswered, Ms: 5},
			rows[3], "the list round-trips in its order, and the key is the first of it")
		assert.Equal(t, older, rows[0].At)
	})

	t.Run("a page stops at its limit and says that more stand", func(t *testing.T) {
		rows, _, more, err := r.JournalPage(ctx, 0, 2, "", "", "")
		require.NoError(t, err)
		require.Len(t, rows, 2)
		assert.True(t, more)
		rest, _, more, err := r.JournalPage(ctx, rows[1].Seq, 2, "", "", "")
		require.NoError(t, err)
		require.Len(t, rest, 2)
		assert.False(t, more)
		assert.Equal(t, route.Name, rest[0].Name)
	})

	t.Run("no limit is the head alone", func(t *testing.T) {
		rows, head, more, err := r.JournalPage(ctx, 0, 0, "", "", "")
		require.NoError(t, err)
		assert.Empty(t, rows)
		assert.False(t, more)
		assert.Positive(t, head)
	})

	t.Run("the kind, the token and the bundle narrow the page", func(t *testing.T) {
		byKind, _, _, err := r.JournalPage(ctx, 0, 10, store.JournalAPI, "", "")
		require.NoError(t, err)
		require.Len(t, byKind, 1)
		assert.Equal(t, route.Name, byKind[0].Name)
		byToken, _, _, err := r.JournalPage(ctx, 0, 10, "", "tok-1", "")
		require.NoError(t, err)
		assert.Len(t, byToken, 2)
		byBundle, _, _, err := r.JournalPage(ctx, 0, 10, "", "", "notes")
		require.NoError(t, err)
		require.Len(t, byBundle, 1)
		assert.Equal(t, tool.Name, byBundle[0].Name)
		none, _, _, err := r.JournalPage(ctx, 0, 10, "", "", "another")
		require.NoError(t, err)
		assert.Empty(t, none)
		assert.NotNil(t, none, "an empty page is an empty list, never a nil one")
	})

	t.Run("the retention deletes the rows before a time, the oldest first", func(t *testing.T) {
		// A row with a key is pruned as any other: the key is its row's, with no retention of its own.
		keyed := store.JournalEntry{At: older.Add(time.Second), TokenID: "tok-2", Actor: "agent", Kind: store.JournalTool, Name: "memory_get",
			Bundle: "ops", Target: "ops/gone", Status: store.JournalIsError, Ms: 1}
		require.NoError(t, r.Journal(ctx, keyed))
		n, err := r.PruneJournal(ctx, at.Add(-time.Hour), 100)
		require.NoError(t, err)
		assert.Equal(t, 2, n, "the row with a key goes with the oldest one")
		rows, _, _, err := r.JournalPage(ctx, 0, 10, "", "", "")
		require.NoError(t, err)
		require.Len(t, rows, 3)
		assert.Equal(t, tool.Name, rows[0].Name)
		assert.Equal(t, batch.Targets, rows[2].Targets, "the retention leaves a row's list with its row")
		n, err = r.PruneJournal(ctx, at.Add(time.Hour), 1)
		require.NoError(t, err)
		assert.Equal(t, 1, n, "a page is bounded")
	})

	t.Run("a kind that is not one of the two is refused", func(t *testing.T) {
		other := store.JournalEntry{At: at, TokenID: "tok-1", Actor: "agent", Kind: "other", Name: "x", Status: "200", Ms: 1}
		require.Error(t, r.Journal(ctx, other))
		rows, _, _, err := r.JournalPage(ctx, 0, 10, "", "", "")
		require.NoError(t, err)
		assert.Len(t, rows, 2, "the refused row is not there")
	})
}

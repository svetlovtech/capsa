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
func Journal(t *testing.T, newStore factory) {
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

	t.Run("the retention deletes the folded rows before a time, the oldest first", func(t *testing.T) {
		// A row with a key is pruned as any other: the key is its row's, with no retention of its own.
		keyed := store.JournalEntry{At: older.Add(time.Second), TokenID: "tok-2", Actor: "agent", Kind: store.JournalTool, Name: "memory_get",
			Bundle: "ops", Target: "ops/gone", Status: store.JournalIsError, Ms: 1}
		require.NoError(t, r.Journal(ctx, keyed))
		// A journal never folded keeps every row a tool wrote: nothing is deleted before the ledger has counted it.
		n, err := r.PruneJournal(ctx, at.Add(-time.Hour), 100)
		require.NoError(t, err)
		assert.Zero(t, n, "nothing is folded yet")
		folded, err := r.FoldJournal(ctx, 1000, time.Now())
		require.NoError(t, err)
		assert.Equal(t, 4, folded, "the tools' rows are the fold's, a route's never")
		n, err = r.PruneJournal(ctx, at.Add(-time.Hour), 100)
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

	t.Run("a route's row is deleted by its age alone, a journal never folded as one folded", func(t *testing.T) {
		fresh := newStore(t)
		stale := at.Add(-72 * time.Hour)
		route := store.JournalEntry{At: stale, TokenID: "tok-2", Actor: "admin:ops", Kind: store.JournalAPI, Name: "GET /api/admin/status", Status: "200", Ms: 1}
		tool := store.JournalEntry{At: stale, TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_get", Status: store.JournalAnswered, Ms: 1}
		require.NoError(t, fresh.Journal(ctx, route))
		require.NoError(t, fresh.Journal(ctx, tool))
		n, err := fresh.PruneJournal(ctx, stale.Add(time.Hour), 100)
		require.NoError(t, err)
		assert.Equal(t, 1, n, "the route's row goes, the tool's waits for a fold")
		rows, _, _, err := fresh.JournalPage(ctx, 0, 10, "", "", "")
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, "memory_get", rows[0].Name)
		folded, err := fresh.FoldJournal(ctx, 1000, time.Now())
		require.NoError(t, err)
		assert.Equal(t, 1, folded)
		// A route's row written after the watermark goes by its age all the same: the watermark is a tool's rows'.
		require.NoError(t, fresh.Journal(ctx, route))
		n, err = fresh.PruneJournal(ctx, stale.Add(time.Hour), 100)
		require.NoError(t, err)
		assert.Equal(t, 2, n, "the tool's row under the watermark and the route's after it")
	})

	t.Run("a kind that is not one of the two is refused", func(t *testing.T) {
		other := store.JournalEntry{At: at, TokenID: "tok-1", Actor: "agent", Kind: "other", Name: "x", Status: "200", Ms: 1}
		require.Error(t, r.Journal(ctx, other))
		rows, _, _, err := r.JournalPage(ctx, 0, 10, "", "", "")
		require.NoError(t, err)
		assert.Len(t, rows, 2, "the refused row is not there")
	})
}

// JournalReads is the suite of a base's reads, through the store: what counts as a read — a call that named the
// base, carries a concept's key and was answered, as the journal screen classes an answer —, the page of the
// callers beside the installation's tokens, its order and its cursor, the two narrowed pages, and the figures the
// listing's keys ask for.
func JournalReads(t *testing.T, newStore factory) {
	t.Helper()
	ctx := t.Context()
	r := newStore(t)
	at := time.Date(2026, 12, 21, 19, 0, 0, 0, time.UTC)
	row := func(minute int, tokenID, actor, bundle, target string, targets []string, kind, name, status string) store.JournalEntry {
		return store.JournalEntry{At: at.Add(time.Duration(minute) * time.Minute), TokenID: tokenID, Actor: actor, Kind: kind, Name: name, Bundle: bundle,
			Target: target, Targets: targets, Status: status, Ms: 2}
	}
	agent, err := r.CreateToken(ctx, "agent", "hash-a", "mem_", []string{store.ScopeRead}, nil, nil)
	require.NoError(t, err)
	ops, err := r.CreateToken(ctx, "ops", "hash-o", "mem_", []string{store.ScopeRead}, nil, nil)
	require.NoError(t, err)
	idle, err := r.CreateToken(ctx, "idle", "hash-i", "mem_", []string{store.ScopeRead}, nil, nil)
	require.NoError(t, err)
	const session = "ses-1"
	rows := []store.JournalEntry{
		row(0, agent.ID, "agent", "ops", "ops/a", nil, store.JournalTool, "memory_get", store.JournalAnswered),
		row(1, agent.ID, "agent", "ops", "ops/b", nil, store.JournalTool, "memory_get", store.JournalAnswered),
		row(2, agent.ID, "agent", "ops", "ops/a", nil, store.JournalAPI, "GET /api/v1/bundles/{slug}/concepts/{path...}", "200"),
		row(3, ops.ID, "admin:ops", "ops", "ops/a", nil, store.JournalAPI, "GET /api/admin/bundles/{slug}/concepts/{path...}", "200"),
		// The three that count nowhere: a refused call, a failed one, and a call that read no concept.
		row(3, ops.ID, "admin:ops", "ops", "ops/c", nil, store.JournalAPI, "GET /api/admin/bundles/{slug}/concepts/{path...}", "404"),
		row(3, ops.ID, "admin:ops", "ops", "ops/a", nil, store.JournalTool, "memory_get", store.JournalIsError),
		row(4, ops.ID, "admin:ops", "ops", "", nil, store.JournalTool, "memory_search", store.JournalAnswered),
		// A session is no row of the tokens; a read of several keeps its list; another base's rows are another base's.
		row(5, session, "user:ada", "ops", "ops/b", []string{"ops/b", "ops/c"}, store.JournalTool, "memory_get", store.JournalAnswered),
		row(6, agent.ID, "agent", "notes", "notes/x", nil, store.JournalTool, "memory_get", store.JournalAnswered),
	}
	for i := range rows {
		require.NoError(t, r.Journal(ctx, rows[i]))
	}
	last := func(minute int) *time.Time {
		t := at.Add(time.Duration(minute) * time.Minute)
		return &t
	}

	t.Run("the page of the callers is the installation's tokens beside the journal, the most reads first", func(t *testing.T) {
		page, err := r.JournalReads(ctx, store.JournalReadsQuery{By: store.ReadsByToken, Slug: "ops"})
		require.NoError(t, err)
		want := []store.JournalReadsRow{
			{TokenID: agent.ID, Actor: "agent", Documents: 2, Reads: 3, LastReadAt: last(2)},
			{TokenID: session, Actor: "user:ada", Documents: 2, Reads: 2, LastReadAt: last(5)},
			{TokenID: ops.ID, Actor: "admin:ops", Documents: 1, Reads: 1, LastReadAt: last(3)},
			{TokenID: idle.ID, Actor: "idle"},
		}
		assert.Equal(t, want, page.Rows, "a token that read nothing is last, under the name the tokens answer it; a session stands by the journal alone; a read of several documents is one a document")
		assert.Equal(t, store.JournalReadsCursor{}, page.Next, "the last page has no next")
	})

	t.Run("a page stops at its limit and the next begins after its last row", func(t *testing.T) {
		first, err := r.JournalReads(ctx, store.JournalReadsQuery{By: store.ReadsByToken, Slug: "ops", Limit: 3})
		require.NoError(t, err)
		require.Len(t, first.Rows, 3)
		assert.Equal(t, store.JournalReadsCursor{Reads: 1, At: *last(3), ID: ops.ID}, first.Next)
		rest, err := r.JournalReads(ctx, store.JournalReadsQuery{By: store.ReadsByToken, Slug: "ops", Limit: 3, After: first.Next})
		require.NoError(t, err)
		assert.Equal(t, []store.JournalReadsRow{{TokenID: idle.ID, Actor: "idle"}}, rest.Rows, "a cursor over the page's end answers what stands after it, once")
		assert.Equal(t, store.JournalReadsCursor{}, rest.Next)
		none, err := r.JournalReads(ctx, store.JournalReadsQuery{By: store.ReadsByToken, Slug: "ops", After: store.JournalReadsCursor{ID: idle.ID}, Limit: 1})
		require.NoError(t, err)
		assert.Empty(t, none.Rows, "nothing stands after the token that read nothing: its row's cursor carries no stamp")
		assert.Equal(t, store.JournalReadsCursor{}, none.Next)
	})

	t.Run("one caller's documents, the most reads first", func(t *testing.T) {
		page, err := r.JournalReads(ctx, store.JournalReadsQuery{By: store.ReadsByToken, Slug: "ops", TokenID: agent.ID})
		require.NoError(t, err)
		assert.Equal(t, []store.JournalReadsRow{{Path: "ops/a", Reads: 2, LastReadAt: last(2)}, {Path: "ops/b", Reads: 1, LastReadAt: last(1)}}, page.Rows)
		other, err := r.JournalReads(ctx, store.JournalReadsQuery{By: store.ReadsByToken, Slug: "ops", TokenID: idle.ID})
		require.NoError(t, err)
		assert.Empty(t, other.Rows, "a token that read nothing of the base has no document")
		assert.NotNil(t, other.Rows)
	})

	t.Run("one document's readers, the latest first", func(t *testing.T) {
		page, err := r.JournalReads(ctx, store.JournalReadsQuery{By: store.ReadsByDocument, Slug: "ops", Path: "ops/b"})
		require.NoError(t, err)
		assert.Equal(t, []store.JournalReadsRow{
			{TokenID: session, Actor: "user:ada", Reads: 1, LastReadAt: last(5)},
			{TokenID: agent.ID, Actor: "agent", Reads: 1, LastReadAt: last(1)},
		}, page.Rows)
	})

	t.Run("the listing's keys answer their readers, zero where no row stands", func(t *testing.T) {
		page, err := r.JournalReads(ctx, store.JournalReadsQuery{By: store.ReadsByDocument, Slug: "ops", Keys: []string{"ops/a", "ops/c", "ops/ghost"}})
		require.NoError(t, err)
		assert.Equal(t, []store.JournalReadsRow{
			{Path: "ops/a", Readers: 2, Reads: 3, LastReadAt: last(3)},
			{Path: "ops/c", Readers: 1, Reads: 1, LastReadAt: last(5)},
			{Path: "ops/ghost"},
		}, page.Rows, "the refused call read nothing; a key of the list is read as the key alone")
		assert.Equal(t, store.JournalReadsCursor{}, page.Next)
	})
}

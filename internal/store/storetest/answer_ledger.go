package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// answerRows are the rows a ledger is asked of: a tool's calls by two tokens and two bundles over two days, with a
// route's row that counts nowhere. The days are the rows', in UTC.
func answerRows(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	day := time.Date(2026, 12, 11, 19, 0, 0, 0, time.UTC)
	rows := []store.JournalEntry{
		{At: day, TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_get", Bundle: "notes", Status: store.JournalAnswered, Ms: 3, Bytes: 2500},
		{At: day.Add(time.Minute), TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_search", Status: store.JournalAnswered, Ms: 40, Bytes: 9000},
		{At: day.Add(time.Hour), TokenID: "tok-2", Actor: "agent", Kind: store.JournalTool, Name: "memory_get", Bundle: "ops", Status: store.JournalRefused, Ms: 1, Bytes: 180},
		{At: day.Add(time.Hour), TokenID: "tok-1", Actor: "agent", Kind: store.JournalAPI, Name: "GET /api/admin/bundles/{slug}/concepts/{path...}", Status: "200", Ms: 2, Bytes: 0},
		// The next day, on the far side of midnight UTC.
		{At: day.Add(6 * time.Hour), TokenID: "tok-2", Actor: "agent", Kind: store.JournalTool, Name: "memory_get", Bundle: "notes", Status: store.JournalAnswered, Ms: 4, Bytes: 3100},
		{At: day.Add(6*time.Hour + time.Second), TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_get", Bundle: "notes", Status: store.JournalAnswered, Ms: 5, Bytes: 200},
	}
	for i := range rows {
		require.NoError(t, r.Journal(ctx, rows[i]))
	}
}

// AnswerLedger is the suite of the ledger of the answers' bytes: the journal's rows summed a day, a tool, a token and
// a bundle — from the journal before a fold and from the ledger after it, the same answer — the fold's page and its
// watermark, and the window of days.
func AnswerLedger(t *testing.T, newStore factory) {
	t.Helper()
	ctx := t.Context()
	r := newStore(t)
	answerRows(t, r)
	// A row's day is the day of its time in UTC, at midnight.
	first := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	next := first.AddDate(0, 0, 1)
	want := []store.AnswerRow{
		{Day: first, Tool: "memory_get", TokenID: "tok-1", Bundle: "notes", Calls: 1, Bytes: 2500},
		{Day: first, Tool: "memory_get", TokenID: "tok-2", Bundle: "ops", Calls: 1, Bytes: 180},
		{Day: first, Tool: "memory_search", TokenID: "tok-1", Bundle: "", Calls: 1, Bytes: 9000},
		{Day: next, Tool: "memory_get", TokenID: "tok-1", Bundle: "notes", Calls: 1, Bytes: 200},
		{Day: next, Tool: "memory_get", TokenID: "tok-2", Bundle: "notes", Calls: 1, Bytes: 3100},
	}

	t.Run("the journal's rows answer before a fold, and the fold changes nothing", func(t *testing.T) {
		got, err := r.AnswerLedger(ctx, first, "", "")
		require.NoError(t, err)
		assert.Equal(t, want, got, "a route's row counts nowhere, and the day is the row's in UTC")

		n, err := r.FoldJournal(ctx, 1000, time.Now())
		require.NoError(t, err)
		assert.Equal(t, 5, n, "the tools' rows, a route's never")
		got, err = r.AnswerLedger(ctx, first, "", "")
		require.NoError(t, err)
		assert.Equal(t, want, got, "the ledger's rows answer as the journal's did")

		n, err = r.FoldJournal(ctx, 1000, time.Now())
		require.NoError(t, err)
		assert.Zero(t, n, "a page sent again takes nothing: the watermark stands past the rows")
		got, err = r.AnswerLedger(ctx, first, "", "")
		require.NoError(t, err)
		assert.Equal(t, want, got, "and nothing is counted twice")
	})

	t.Run("a row younger than the grace stays in the journal, where the ledger counts it all the same", func(t *testing.T) {
		now := time.Now().UTC().Truncate(time.Millisecond)
		require.NoError(t, r.Journal(ctx, store.JournalEntry{At: now, TokenID: "tok-3", Actor: "agent", Kind: store.JournalTool, Name: "memory_list",
			Bundle: "ops", Status: store.JournalAnswered, Ms: 2, Bytes: 700}))
		n, err := r.FoldJournal(ctx, 1000, now)
		require.NoError(t, err)
		assert.Zero(t, n, "no row is older than the grace on the clock the row was written at")
		got, err := r.AnswerLedger(ctx, first, "", "")
		require.NoError(t, err)
		require.Len(t, got, 6)
		assert.Equal(t, store.AnswerRow{Day: now.Truncate(24 * time.Hour), Tool: "memory_list", TokenID: "tok-3", Bundle: "ops", Calls: 1, Bytes: 700}, got[5])

		later := now.Add(2 * time.Minute)
		n, err = r.FoldJournal(ctx, 1000, later)
		require.NoError(t, err)
		assert.Equal(t, 1, n, "a fold on a later clock takes it")
		got, err = r.AnswerLedger(ctx, first, "", "")
		require.NoError(t, err)
		assert.Len(t, got, 6, "counted once")
	})

	t.Run("a call longer than the grace is folded from its end, never from its start", func(t *testing.T) {
		fresh := newStore(t)
		now := time.Now().UTC().Truncate(time.Millisecond)
		// A call that began three minutes ago and answered after two and a half: its row was written half a minute ago.
		long := store.JournalEntry{At: now.Add(-3 * time.Minute), TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_search",
			Status: store.JournalAnswered, Ms: 150_000, Bytes: 4000}
		// A call that began an hour ago and answered a minute ago.
		old := store.JournalEntry{At: now.Add(-time.Hour), TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_get",
			Status: store.JournalAnswered, Ms: 59 * 60 * 1000, Bytes: 100}
		require.NoError(t, fresh.Journal(ctx, old))
		require.NoError(t, fresh.Journal(ctx, long))
		n, err := fresh.FoldJournal(ctx, 1000, now)
		require.NoError(t, err)
		assert.Equal(t, 1, n, "the old call's row alone: the long call's, sequenced after it, was written less than the grace ago, and the page stops there")
		got, err := fresh.AnswerLedger(ctx, now.Add(-24*time.Hour), "", "")
		require.NoError(t, err)
		require.Len(t, got, 2, "the long call's row is counted where it stands, in the tail")
		n, err = fresh.FoldJournal(ctx, 1000, now.Add(31*time.Second))
		require.NoError(t, err)
		assert.Equal(t, 1, n, "written thirty-one seconds before that clock: past the grace")
	})

	t.Run("a key answers one row: what a fold took and what it left under one key are summed", func(t *testing.T) {
		fresh := newStore(t)
		key := time.Date(2026, 12, 11, 19, 0, 0, 0, time.UTC)
		for _, bytes := range []int{2500, 3100} {
			require.NoError(t, fresh.Journal(ctx, store.JournalEntry{At: key, TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool, Name: "memory_get",
				Bundle: "notes", Status: store.JournalAnswered, Ms: 3, Bytes: bytes}))
		}
		n, err := fresh.FoldJournal(ctx, 1, key.Add(time.Hour))
		require.NoError(t, err)
		assert.Equal(t, 1, n, "a page of one takes the first row alone")
		got, err := fresh.AnswerLedger(ctx, key, "", "")
		require.NoError(t, err)
		assert.Equal(t, []store.AnswerRow{{Day: key.Truncate(24 * time.Hour), Tool: "memory_get", TokenID: "tok-1", Bundle: "notes", Calls: 2, Bytes: 5600}}, got)
	})

	t.Run("the window starts at a day, and a token and a bundle narrow it", func(t *testing.T) {
		got, err := r.AnswerLedger(ctx, next, "", "")
		require.NoError(t, err)
		assert.Len(t, got, 3, "the first day is out of the window")
		got, err = r.AnswerLedger(ctx, first, "tok-1", "")
		require.NoError(t, err)
		require.Len(t, got, 3)
		for _, row := range got {
			assert.Equal(t, "tok-1", row.TokenID)
		}
		got, err = r.AnswerLedger(ctx, first, "", "notes")
		require.NoError(t, err)
		require.Len(t, got, 3)
		for _, row := range got {
			assert.Equal(t, "notes", row.Bundle, "a call that named no bundle is not a named one's")
		}
		got, err = r.AnswerLedger(ctx, first, "", "")
		require.NoError(t, err)
		var calls, bytes int64
		for _, row := range got {
			calls, bytes = calls+row.Calls, bytes+row.Bytes
		}
		assert.Equal(t, int64(6), calls)
		assert.Equal(t, int64(2500+9000+180+3100+200+700), bytes)
	})
}

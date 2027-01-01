package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// day is the suite's day.
const day = 24 * time.Hour

// TrashPage is the suite of the trash's listing and of its purge: the listing is the newest deletion first, one
// page after a cursor, and answers the two facts the restore is refused by; the purge takes what is older than
// its bound and nothing younger — a restore is an unknown one after it — with an audit row each, and a page that
// came back full goes on at the next pass. A test seeds through the delete and writes the
// instant of a delete as the dated searches do: the store reads the clock at a delete and no door of it takes
// that time.
func TrashPage(t *testing.T, newStore factory, dated datedStore) {
	t.Helper()

	t.Run("the trash is listed, the newest deletion first, one page after a cursor", func(t *testing.T) {
		theTrashIsListedNewestFirstPageAfterACursor(t, dated)
	})
	t.Run("the purge takes what is older than its bound and nothing younger", func(t *testing.T) {
		thePurgeTakesWhatIsOlderThanItsBound(t, dated)
	})
	t.Run("the purge is bounded by its page, and a second pass is idle", func(t *testing.T) {
		thePurgeIsBoundedByItsPageAndASecondPassIsIdle(t, newStore)
	})
}

// A base with three concepts deleted on three days: the listing is the newest first, each row with its path, its
// type, the version it was deleted at and the instant; a limit cuts the page and the cursor continues it with no
// row repeated and none skipped. A base with nothing in the trash, and an unknown one, answer an empty page.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func theTrashIsListedNewestFirstPageAfterACursor(t *testing.T, dated datedStore) {
	r, date := dated(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	day := 24 * time.Hour
	older := time.Now().UTC().Add(-31 * day).Truncate(time.Millisecond)
	paths := []string{"old/one", "old/two", "old/three"}
	for i, path := range paths {
		seedConcept(t, r, b, &concept{path: path, typ: "Note", title: "A note", content: path})
		_, err := r.TrashConcept(ctx, b.ID, path, store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
		require.NoError(t, err)
		// The day of each delete is written: the store reads the clock at a delete.
		date(t, r, "kb/"+path, older.Add(time.Duration(2-i)*day))
	}

	page, err := r.ListTrash(ctx, b.ID, store.TrashCursor{}, 2)
	require.NoError(t, err)
	require.Len(t, page.Rows, 2, "the limit: two rows of three")
	// The newest deletion first: old/one was deleted last.
	assert.Equal(t, "old/one", page.Rows[0].Path)
	assert.Equal(t, "Note", page.Rows[0].Type, "the type as stored")
	assert.Equal(t, "A note", page.Rows[0].Title)
	assert.Equal(t, 1, page.Rows[0].Version, "the version it was deleted at")
	assert.True(t, page.Rows[0].DeletedAt.Equal(older.Add(2*day)), "the instant of the delete")
	assert.False(t, page.Rows[0].Held, "no lease sits on it")
	assert.False(t, page.Rows[0].LiveAgain, "nothing live stands on its path")
	assert.Equal(t, "old/two", page.Rows[1].Path)
	assert.Equal(t, store.TrashCursor{DeletedAt: older.Add(day), ID: page.Next.ID}, page.Next, "the cursor names the last row")

	rest, err := r.ListTrash(ctx, b.ID, page.Next, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"old/three"}, trashedPaths(rest.Rows), "the page after the cursor: the rest, once")
	assert.Equal(t, store.TrashCursor{}, rest.Next, "the last page: no cursor")

	empty, err := r.ListTrash(ctx, "00000000-0000-0000-0000-000000000000", store.TrashCursor{}, 0)
	require.NoError(t, err)
	assert.Empty(t, empty.Rows, "an unknown bundle has no trash")
	other := seedBundle(t, r, "other")
	page, err = r.ListTrash(ctx, other.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	assert.Empty(t, page.Rows, "a base with nothing in the trash answers an empty page")
}

// trashedPaths is the paths of a listing of the trash, in its order.
func trashedPaths(rows []store.TrashedConcept) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Path
	}
	return out
}

// A base with concepts 29, 30 and 31 days in the trash, and the bound at thirty days: the one older than the
// bound is purged — a restore is an unknown one after it — and the two younger stand, each still restorable. The
// purged concept has its audit row, concept.purge, with its path and the version it was deleted at; the two kept
// have none.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func thePurgeTakesWhatIsOlderThanItsBound(t *testing.T, dated datedStore) {
	r, date := dated(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	// The bound is thirty days back: the concept of thirty-one days is older than it, the one of thirty stands on
	// it and is kept — the purge takes what is older than the setting's days, never the day itself — and the one
	// of twenty-nine is younger.
	bound := time.Now().UTC().Add(-30 * day).Truncate(time.Millisecond)
	for path, age := range map[string]int{"old/31": 31, "old/30": 30, "old/29": 29} {
		seedConcept(t, r, b, &concept{path: path, typ: "Note", content: path,
			chunks: []store.ChunkInput{{Heading: "H", Text: "the text of a chunk"}},
			links:  []store.LinkInput{{Kind: "relates", Path: "old/29"}}})
		_, err := r.TrashConcept(ctx, b.ID, path, store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
		require.NoError(t, err)
		date(t, r, "kb/"+path, bound.Add(time.Duration(30-age)*day))
	}
	audit := store.AuditRow{Actor: "system:purge", Action: store.ActionConceptPurge}

	p, err := r.PurgeTrash(ctx, bound, 0, audit)
	require.NoError(t, err)
	assert.Equal(t, int64(1), p.Gone, "the one older than the bound")
	assert.Zero(t, p.Held, "no lease sits in the trash")
	assert.False(t, p.More, "one row was all that stood: no page is full")
	assert.Empty(t, p.Freed, "no asset went: nothing is freed in the file store")
	_, err = r.RestoreConcept(ctx, b.ID, "old/31", store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptRestore})
	assert.ErrorIs(t, err, store.ErrNotFound, "the purged concept is gone for good: as an unknown one")
	page, err := r.ListTrash(ctx, b.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"old/30", "old/29"}, trashedPaths(page.Rows), "the younger stand, and the one on the bound")
	entries, err := r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)
	row := theAction(entries, store.ActionConceptPurge, "old/31")
	require.NotNil(t, row, "the purge has its row")
	assert.Equal(t, "system:purge", row.Actor)
	for _, path := range []string{"old/30", "old/29"} {
		assert.Nil(t, theAction(entries, store.ActionConceptPurge, path), "a kept concept has no row")
	}

	// Later, the bound two days nearer: the rest goes, and a third pass takes nothing.
	p, err = r.PurgeTrash(ctx, bound.Add(2*day), 0, audit)
	require.NoError(t, err)
	assert.Equal(t, int64(2), p.Gone, "thirty and twenty-nine days are older than a bound twenty-eight days back")
	assert.False(t, p.More)
	p, err = r.PurgeTrash(ctx, bound.Add(2*day), 0, audit)
	require.NoError(t, err)
	assert.Zero(t, p.Gone, "an empty trash: nothing to take")
	assert.False(t, p.More)
	page, err = r.ListTrash(ctx, b.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	assert.Empty(t, page.Rows)
}

// The purge is bounded by its page: a base with more in the trash than the limit is purged over passes, the
// oldest first, and a page that comes back full says more stands; the pass that takes the last says none does, and
// the next is idle.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func thePurgeIsBoundedByItsPageAndASecondPassIsIdle(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	for i := range 5 {
		path := fmt.Sprintf("old/%d", i)
		seedConcept(t, r, b, &concept{path: path, typ: "Note", content: path})
		_, err := r.TrashConcept(ctx, b.ID, path, store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
		require.NoError(t, err)
	}
	audit := store.AuditRow{Actor: "system:purge", Action: store.ActionConceptPurge}
	before := time.Now().Add(day)

	p, err := r.PurgeTrash(ctx, before, 2, audit)
	require.NoError(t, err)
	assert.Equal(t, int64(2), p.Gone, "the limit of a pass")
	assert.True(t, p.More, "a page that came back full: the next pass goes on")
	p, err = r.PurgeTrash(ctx, before, 2, audit)
	require.NoError(t, err)
	assert.Equal(t, int64(2), p.Gone)
	assert.True(t, p.More)
	p, err = r.PurgeTrash(ctx, before, 2, audit)
	require.NoError(t, err)
	assert.Equal(t, int64(1), p.Gone, "the last one")
	assert.False(t, p.More, "the page was not full: nothing stands")
	p, err = r.PurgeTrash(ctx, before, 2, audit)
	require.NoError(t, err)
	assert.Zero(t, p.Gone, "a second pass over an empty trash is idle")
	assert.False(t, p.More)
	entries, err := r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)
	n := 0
	for _, e := range entries {
		if e.Action == store.ActionConceptPurge {
			n++
		}
	}
	assert.Equal(t, 5, n, "each purged concept has its row, once")
}

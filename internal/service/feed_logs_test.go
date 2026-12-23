package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// homeBaseID is the id of the base twoLogs stands in the home.
const homeBaseID = "6ec3bd1c-0000-4000-8000-00000000feed"

// twoLogs is a feed over two logs: the base of ownBase — in a database of its own, three rows — beside a base of
// the home, whose rows are the home's log's. The writes alternate after the first three, so the stamps of the
// two logs interleave and a page merged by the stamp differs from either log's order. It answers the service,
// the home's store, the home's address, the base of its own and the rows of the feed in the order of their
// stamps, a row written "slug/path".
func twoLogs(t *testing.T) (svc *Service, home store.Store, dsn string, own *store.Bundle, every []string) {
	t.Helper()
	svc, home, dsn, own, _ = ownBase(t, "ops")
	ctx := t.Context()
	_, err := home.StoreBundle(ctx, &store.Bundle{ID: homeBaseID, Slug: "home-base", Title: "Home base", OKFVersion: "0.3",
		Settings: []byte(`{}`)}, nil)
	require.NoError(t, err)
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, w := range []struct{ slug, path string }{
		{"home-base", "notes/one"}, {"ops", "notes/four"}, {"home-base", "notes/two"},
	} {
		_, _, err := svc.PutConcept(ctx, writer, w.slug, w.path, noteOf(w.slug, w.path))
		require.NoError(t, err)
	}
	return svc, home, dsn, own, []string{
		"ops/notes/one", "ops/notes/two", "ops/notes/three", "home-base/notes/one", "ops/notes/four", "home-base/notes/two",
	}
}

// rowPlaces are a page's rows as "slug/path", in the page's order.
func rowPlaces(page *ChangePage) []string {
	out := make([]string, 0, len(page.Changes))
	for i := range page.Changes {
		row := page.Changes[i]
		out = append(out, row.Bundle+"/"+row.Path)
	}
	return out
}

// writeMore writes one concept in either log, the home's first.
func writeMore(t *testing.T, svc *Service) {
	t.Helper()
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, w := range []struct{ slug, path string }{{"home-base", "notes/three"}, {"ops", "notes/five"}} {
		_, _, err := svc.PutConcept(t.Context(), writer, w.slug, w.path, noteOf(w.slug, w.path))
		require.NoError(t, err)
	}
}

// A feed that names no base spans every log the token may read: with the setting on and a base of the caller's
// outside the home, the home's rows and the base's own are one page, in the order of their stamps, and the page's
// position leaves in next_cursor — a text — with next not written. Before, the home's log alone answered, and
// the base's rows were in no page.
func TestTheFeedOverSeveralLogsShowsEveryRowOfEveryLog(t *testing.T) {
	svc, _, _, own, every := twoLogs(t)
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	from := int64(0)
	page, err := svc.ChangesCursor(ctx, reader, &from, "", "", "", 0)
	require.NoError(t, err)
	assert.Equal(t, every, rowPlaces(page))
	assert.False(t, page.HasMore)
	require.NotEmpty(t, page.NextCursor, "over several logs the position leaves in next_cursor")
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"next_cursor":`)
	assert.NotContains(t, string(raw), `"next"`)

	// The position: an entry a log at its last row shown.
	p, err := decodeFeedPosition(page.NextCursor)
	require.NoError(t, err)
	assert.Equal(t, page.Changes[5].Cursor, p.after(""))
	assert.Equal(t, page.Changes[4].Cursor, p.after(own.Database))

	// Nothing stands past it; a write in either log is the next page's, the home's first by its stamp.
	rest, err := svc.ChangesCursor(ctx, reader, nil, page.NextCursor, "", "", 0)
	require.NoError(t, err)
	assert.Empty(t, rest.Changes)
	assert.False(t, rest.HasMore)
	writeMore(t, svc)
	next, err := svc.ChangesCursor(ctx, reader, nil, page.NextCursor, "", "", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"home-base/notes/three", "ops/notes/five"}, rowPlaces(next))
	assert.False(t, next.HasMore)

	// A token whose every base lives in the home is over one log: to-day's answer, integers and no position.
	inHome := &store.Token{Name: "home-only", Scopes: []string{store.ScopeRead}, BundleIDs: []string{homeBaseID}}
	one, err := svc.ChangesCursor(ctx, inHome, &from, "", "", "", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"home-base/notes/one", "home-base/notes/two", "home-base/notes/three"}, rowPlaces(one))
	assert.Empty(t, one.NextCursor)
	assert.Positive(t, one.Next)
	raw, err = json.Marshal(one)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"next":`)
	assert.NotContains(t, string(raw), `"next_cursor"`)

	// A base named that the token may not read is as an unknown one, and over one log a cursor stands for the home's number.
	_, err = svc.ChangesCursor(ctx, reader, nil, "", "ghost", "", 0)
	assert.ErrorIs(t, err, ErrNoBundle)
}

// A page over several logs is cut once from the logs' merged pages, and the pages that follow show the rest once:
// none missed between two pages and none repeated, at limits that cut the home's page, the base's own and both.
func TestAPageOverSeveralLogsIsFollowedToItsEnd(t *testing.T) {
	svc, _, _, _, every := twoLogs(t)
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	for _, limit := range []int{1, 2, 3, 5, 100} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			from, cursor, got, more := int64(0), "", []string{}, true
			since := &from
			for pages := 0; more; pages++ {
				require.Less(t, pages, 20, "a page never comes again")
				page, err := svc.ChangesCursor(ctx, reader, since, cursor, "", "", limit)
				require.NoError(t, err)
				assert.LessOrEqual(t, len(page.Changes), limit)
				since, got, more, cursor = nil, append(got, rowPlaces(page)...), page.HasMore, page.NextCursor
			}
			assert.Equal(t, every, got)
		})
	}
}

// Over several logs an absent since is the baseline at every head: the position holds an entry a log at its own
// head, the page after it is empty until something is written, and then shows what was written in either log.
func TestTheBaselineOverSeveralLogsIsAHeadALog(t *testing.T) {
	svc, home, _, own, _ := twoLogs(t)
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	homeHead, err := home.AuditHead(ctx)
	require.NoError(t, err)
	st, err := svc.storeOf(ctx, own)
	require.NoError(t, err)
	ownHead, err := st.AuditHead(ctx)
	require.NoError(t, err)

	base, err := svc.ChangesCursor(ctx, reader, nil, "", "", "", 0)
	require.NoError(t, err)
	assert.Empty(t, base.Changes)
	assert.False(t, base.HasMore)
	p, err := decodeFeedPosition(base.NextCursor)
	require.NoError(t, err)
	assert.Equal(t, homeHead, p.after(""))
	assert.Equal(t, ownHead, p.after(own.Database))

	rest, err := svc.ChangesCursor(ctx, reader, nil, base.NextCursor, "", "", 0)
	require.NoError(t, err)
	assert.Empty(t, rest.Changes)
	assert.False(t, rest.HasMore)
	writeMore(t, svc)
	next, err := svc.ChangesCursor(ctx, reader, nil, base.NextCursor, "", "", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"home-base/notes/three", "ops/notes/five"}, rowPlaces(next))
}

// Over several logs the seek runs in every log — a time before the first row opens the beginning of each and a
// time no row is at or after answers the empty page — and the newest page is the newest by the stamp across the
// logs, newest first, with the position at every head after it.
func TestTheSeekAndTheNewestPageOverSeveralLogs(t *testing.T) {
	svc, home, _, own, every := twoLogs(t)
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	sought, err := svc.ChangesAtCursor(ctx, reader, time.Unix(0, 0), "", "", "", 0)
	require.NoError(t, err)
	assert.Equal(t, every, rowPlaces(sought))
	assert.False(t, sought.HasMore)
	assert.NotEmpty(t, sought.NextCursor)
	none, err := svc.ChangesAtCursor(ctx, reader, nobody, "", "", "", 0)
	require.NoError(t, err)
	assert.Empty(t, none.Changes)
	assert.False(t, none.HasMore)
	assert.NotEmpty(t, none.NextCursor)

	newest, err := svc.RecentChangesCursor(ctx, reader, "", "", 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"home-base/notes/two", "ops/notes/four"}, rowPlaces(newest))
	assert.True(t, newest.HasMore, "more rows stand under the newest")
	p, err := decodeFeedPosition(newest.NextCursor)
	require.NoError(t, err)
	homeHead, err := home.AuditHead(ctx)
	require.NoError(t, err)
	st, err := svc.storeOf(ctx, own)
	require.NoError(t, err)
	ownHead, err := st.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, homeHead, p.after(""), "the newest page leaves the position at every head")
	assert.Equal(t, ownHead, p.after(own.Database))

	// The refusals: a number that is not 0 names no log; since beside cursor, a cursor beside the time or on the
	// newest page, and one that does not decode are refused — each a usage error, never read as a position.
	five := int64(5)
	for name, err := range map[string]error{
		"a bare number": feedRefused(func() (*ChangePage, error) { return svc.ChangesCursor(ctx, reader, &five, "", "", "", 0) }),
		"since with cursor": feedRefused(func() (*ChangePage, error) {
			return svc.ChangesCursor(ctx, reader, &five, newest.NextCursor, "", "", 0)
		}),
		"a cursor that decodes not": feedRefused(func() (*ChangePage, error) {
			return svc.ChangesCursor(ctx, reader, nil, "bm90IGEgcG9zaXRpb24", "", "", 0)
		}),
		"a time with cursor": feedRefused(func() (*ChangePage, error) {
			return svc.ChangesAtCursor(ctx, reader, time.Unix(0, 0), newest.NextCursor, "", "", 0)
		}),
		"newest with cursor": feedRefused(func() (*ChangePage, error) {
			return svc.RecentChangesCursor(ctx, reader, newest.NextCursor, "", 0)
		}),
	} {
		t.Run(name, func(t *testing.T) { assert.ErrorIs(t, err, ErrFeedRefusal) })
	}
	assert.ErrorIs(t, feedRefused(func() (*ChangePage, error) { return svc.ChangesCursor(ctx, reader, &five, "", "", "", 0) }), ErrFeedBareSince)
	assert.ErrorIs(t, feedRefused(func() (*ChangePage, error) {
		return svc.ChangesCursor(ctx, reader, nil, "bm90IGEgcG9zaXRpb24", "", "", 0)
	}), ErrBadFeedCursor)
}

// feedRefused answers the error of a read the feed refuses.
func feedRefused(read func() (*ChangePage, error)) error {
	_, err := read()
	return err
}

// A database that cannot be opened is left out of a feed over several logs — the home's rows answer — and its
// entry stays in the position: has_more is true on every page, so a client that pages to the end meets the base's
// log again when it opens and reads its rows from the first, never past them.
func TestADatabaseLeftOutOfTheFeedKeepsItsEntryAndMakesMoreFollow(t *testing.T) {
	svc, home, dsn, own, _ := twoLogs(t)
	require.NoError(t, svc.CloseBaseStores())
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	open, shut := teststore.BaseOpener(t, dsn), true
	gated := func(ctx context.Context, database string) (store.Store, error) {
		if shut && database == own.Database {
			return nil, errors.New("the database was dropped by hand")
		}
		return open(ctx, database)
	}
	dark := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: gated})
	t.Cleanup(func() { _ = dark.CloseBaseStores() })

	from := int64(0)
	page, err := dark.ChangesCursor(ctx, reader, &from, "", "", "", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"home-base/notes/one", "home-base/notes/two"}, rowPlaces(page))
	assert.True(t, page.HasMore, "a log waits")
	next, err := dark.ChangesCursor(ctx, reader, nil, page.NextCursor, "", "", 0)
	require.NoError(t, err)
	assert.Empty(t, next.Changes)
	assert.True(t, next.HasMore, "the page is never the last while a log is left out")
	p, err := decodeFeedPosition(next.NextCursor)
	require.NoError(t, err)
	assert.Equal(t, int64(0), p.after(own.Database), "the position knows no entry for the log left out")

	// The database opens: the next page shows the base's rows from the first, and the feed ends.
	shut = false
	rest, err := dark.ChangesCursor(ctx, reader, nil, next.NextCursor, "", "", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"ops/notes/one", "ops/notes/two", "ops/notes/three", "ops/notes/four"}, rowPlaces(rest))
	assert.False(t, rest.HasMore)
}

// A door that cuts a page by its byte budget resumes after the rows it kept: over several logs CursorAfter answers
// the position moved past the first rows of the page — an entry a log at its last row kept —, and the page from
// there shows the rest once.
func TestAPageCutByTheBudgetOverSeveralLogsResumesAfterItsRows(t *testing.T) {
	svc, _, _, own, every := twoLogs(t)
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	from := int64(0)
	page, err := svc.ChangesCursor(ctx, reader, &from, "", "", "", 0)
	require.NoError(t, err)
	require.Equal(t, every, rowPlaces(page))
	for _, kept := range []int{0, 1, 4, 5, 6} {
		after, err := page.CursorAfter(kept)
		require.NoError(t, err)
		p, err := decodeFeedPosition(after)
		require.NoError(t, err)
		// The home's rows are the fourth and the sixth; the base's own the rest.
		assert.Equal(t, map[int]int64{0: 0, 1: 0, 4: page.Changes[3].Cursor, 5: page.Changes[3].Cursor, 6: page.Changes[5].Cursor}[kept],
			p.after(""), "%d kept: the home's entry", kept)
		assert.Equal(t, map[int]int64{0: 0, 1: page.Changes[0].Cursor, 4: page.Changes[2].Cursor, 5: page.Changes[4].Cursor, 6: page.Changes[4].Cursor}[kept],
			p.after(own.Database), "%d kept: the base's own", kept)
		rest, err := svc.ChangesCursor(ctx, reader, nil, after, "", "", 0)
		require.NoError(t, err)
		assert.Equal(t, every[kept:], rowPlaces(rest), "%d kept: the rest follows once", kept)
		assert.False(t, rest.HasMore)
	}
}

// seekOrder is the home's store with a seam: it notes a seek — the first row since a time — that ran before the
// head was read. No clock and no sleep: the order of the two statements is what it sees.
type seekOrder struct {
	store.Store
	heads, seeks int
	ahead        bool
}

func (s *seekOrder) AuditHead(ctx context.Context) (int64, error) {
	s.heads++
	return s.Store.AuditHead(ctx)
}

func (s *seekOrder) FirstChangeSince(ctx context.Context, at time.Time) (seq int64, ok bool, err error) {
	if s.heads <= s.seeks {
		s.ahead = true
	}
	s.seeks++
	return s.Store.FirstChangeSince(ctx, at)
}

// The seek over several logs reads the head before the row since the time, as one log's path does: where no row
// is at or after the time, the entry is a head read BEFORE the seek — a write that lands after it stands past
// the entry and is shown, never cut out by a head read after the seek.
func TestTheSeekOverSeveralLogsReadsTheHeadBeforeTheSeek(t *testing.T) {
	svc, _, _, _, _ := twoLogs(t)
	probe := &seekOrder{Store: svc.repo}
	svc.repo = probe
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	for name, at := range map[string]time.Time{"a time no row is at or after": nobody, "the beginning": {}} {
		t.Run(name, func(t *testing.T) {
			probe.heads, probe.seeks = 0, 0
			page, err := svc.ChangesAtCursor(t.Context(), reader, at, "", "", "", 0)
			require.NoError(t, err)
			assert.False(t, probe.ahead, "the head was read before the seek")
			assert.Equal(t, probe.seeks, probe.heads, "a head for a seek, the home's log")
			assert.NotEmpty(t, page.NextCursor)
		})
	}
}

// A cursor that holds several logs, with a base named: the entry the page is read after is the base's own log's —
// the database of its own —, never the home's; absent from the position, the log is read from its beginning. Where
// the position knows more than the home, the page answers it again in next_cursor — that entry moved to where the
// page ended, the others as they were. Over the home's log alone the answer is the integers, as it always was.
func TestABaseNamedWithACursorOfSeveralLogsReadsAfterItsOwnEntry(t *testing.T) {
	svc, _, _, own, _ := twoLogs(t)
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	st, err := svc.storeOf(ctx, own)
	require.NoError(t, err)
	ownRows, _, err := st.Changes(ctx, 0, 100, []string{own.ID})
	require.NoError(t, err)
	require.Len(t, ownRows, 4)

	pos := FeedPosition{}
	pos.set("", 410)
	pos.set(own.Database, ownRows[1].Cursor-1)
	cursor, err := pos.encode()
	require.NoError(t, err)
	page, err := svc.ChangesCursor(ctx, reader, nil, cursor, "ops", "", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"ops/notes/two", "ops/notes/three", "ops/notes/four"}, rowPlaces(page), "after the base's own entry, 57 of its log")
	assert.False(t, page.HasMore)
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"next":`, "next is no number here, and is not written")
	p, err := decodeFeedPosition(page.NextCursor)
	require.NoError(t, err)
	assert.Equal(t, int64(410), p.after(""), "the home's entry as it was")
	assert.Equal(t, ownRows[3].Cursor, p.after(own.Database), "the base's own, moved to its last row")

	// The log absent from the position: read from its beginning.
	pos = FeedPosition{}
	pos.set("", 410)
	cursor, err = pos.encode()
	require.NoError(t, err)
	page, err = svc.ChangesCursor(ctx, reader, nil, cursor, "ops", "", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"ops/notes/one", "ops/notes/two", "ops/notes/three", "ops/notes/four"}, rowPlaces(page))

	// Over the home's log alone the cursor is the log's number, and the answer is the integers.
	b, err := svc.bundle(ctx, "home-base")
	require.NoError(t, err)
	homeRows, head, err := svc.repo.Changes(ctx, 0, 100, []string{b.ID})
	require.NoError(t, err)
	require.Len(t, homeRows, 2)
	pos = FeedPosition{}
	pos.set("", homeRows[0].Cursor)
	cursor, err = pos.encode()
	require.NoError(t, err)
	page, err = svc.ChangesCursor(ctx, reader, nil, cursor, "home-base", "", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"home-base/notes/two"}, rowPlaces(page))
	assert.Equal(t, head, page.Next)
	assert.Empty(t, page.NextCursor)

	// The refusals: since beside the cursor, one that decodes not, and a path's — each a usage error.
	pos = FeedPosition{}
	pos.set("", 410)
	pos.set(own.Database, ownRows[1].Cursor-1)
	cursor, err = pos.encode()
	require.NoError(t, err)
	five := int64(5)
	for name, err := range map[string]error{
		"since with cursor": feedRefused(func() (*ChangePage, error) { return svc.ChangesCursor(ctx, reader, &five, cursor, "ops", "", 0) }),
		"a cursor that decodes not": feedRefused(func() (*ChangePage, error) {
			return svc.ChangesCursor(ctx, reader, nil, "bm90LWEgcG9zaXRpb24", "ops", "", 0)
		}),
		"a path with cursor": feedRefused(func() (*ChangePage, error) { return svc.ChangesCursor(ctx, reader, nil, cursor, "ops", "notes/one", 0) }),
	} {
		t.Run(name, func(t *testing.T) { assert.ErrorIs(t, err, ErrFeedRefusal) })
	}
	assert.ErrorIs(t, feedRefused(func() (*ChangePage, error) {
		return svc.ChangesCursor(ctx, reader, nil, cursor, "ops", "notes/one", 0)
	}), ErrFeedPathCursor)
}

// A base named with a cursor of several logs, and a door that cuts its page by the byte budget: the prefix's
// position — CursorAfter — carries the base's own entry moved to its last row kept and the home's as it was,
// and the page from there shows the rest of the base's rows once. Before, the page kept none of what CursorAfter
// reads and answered an empty position: the next request read the base's log from its beginning, and the entry
// of every other log was lost.
func TestABaseNamedWhosePageIsCutResumesAfterTheRowsKept(t *testing.T) {
	svc, _, _, own, _ := twoLogs(t)
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	st, err := svc.storeOf(ctx, own)
	require.NoError(t, err)
	ownRows, _, err := st.Changes(ctx, 0, 100, []string{own.ID})
	require.NoError(t, err)
	require.Len(t, ownRows, 4)
	pos := FeedPosition{}
	pos.set("", 410)
	pos.set(own.Database, ownRows[0].Cursor-1)
	cursor, err := pos.encode()
	require.NoError(t, err)
	page, err := svc.ChangesCursor(ctx, reader, nil, cursor, "ops", "", 0)
	require.NoError(t, err)
	places := rowPlaces(page)
	require.Equal(t, []string{"ops/notes/one", "ops/notes/two", "ops/notes/three", "ops/notes/four"}, places)
	for kept := 1; kept <= len(places); kept++ {
		after, err := page.CursorAfter(kept)
		require.NoError(t, err)
		p, err := decodeFeedPosition(after)
		require.NoError(t, err)
		assert.Equal(t, int64(410), p.after(""), "%d kept: the home's entry as it was", kept)
		assert.Equal(t, page.Changes[kept-1].Cursor, p.after(own.Database), "%d kept: the base's own, moved to its last row kept", kept)
		rest, err := svc.ChangesCursor(ctx, reader, nil, after, "ops", "", 0)
		require.NoError(t, err)
		assert.Equal(t, places[kept:], rowPlaces(rest), "%d kept: the rest follows once", kept)
	}
}

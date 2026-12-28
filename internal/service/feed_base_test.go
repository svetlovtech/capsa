package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// ownBase is a base made with the setting on, in a database of its own, with three concepts; a write of the home's
// stands between the first and the second, and is in the base's log by none. It answers the service, the home, the
// home's address, the base and the head of the base's own log.
func ownBase(t *testing.T, slug string) (svc *Service, home store.Store, dsn string, b *store.Bundle, ownHead int64) {
	t.Helper()
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	ctx := t.Context()
	svc = New(home, nil, slog.New(slog.DiscardHandler), Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn)})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	b, err := svc.CreateBundle(ctx, "agent", slug, "", "")
	require.NoError(t, err)
	teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for i, p := range []string{"notes/one", "notes/two", "notes/three"} {
		_, _, err := svc.PutConcept(ctx, writer, slug, p, noteOf(slug, p))
		require.NoError(t, err)
		if i == 0 {
			require.NoError(t, home.Audit(ctx, "", "cli:x", "token.create", "", "", json.RawMessage(`{}`)))
		}
	}
	st, err := svc.storeOf(ctx, b)
	require.NoError(t, err)
	ownHead, err = st.AuditHead(ctx)
	require.NoError(t, err)
	return svc, home, dsn, b, ownHead
}

// ownPaths are the paths of a page's rows, in the page's order.
func ownPaths(page *ChangePage) []string {
	out := make([]string, 0, len(page.Changes))
	for _, c := range page.Changes { //nolint:gocritic // rangeValCopy: a page's rows read by value, 136 bytes a row; the loop writes through none
		out = append(out, c.Path)
	}
	return out
}

// nobody is a time no row is at or after.
var nobody = time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)

// The feed that names a base reads that base's own log. With the setting on, a base made in a database of its own
// answers its rows from the first — the page, the baseline, the seek by a time and the newest page — under the
// numbers of its own log, and its cursor is its head: before, every one read the home's, an empty page for ever.
func TestTheFeedThatNamesABaseReadsItsOwnLog(t *testing.T) {
	svc, home, _, _, ownHead := ownBase(t, "ops")
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	homeHead, err := home.AuditHead(ctx)
	require.NoError(t, err)
	require.NotEqual(t, ownHead, homeHead, "the two logs stand at different numbers")
	from := int64(0)
	all := []string{"notes/one", "notes/two", "notes/three"}
	for _, tc := range []struct {
		name  string
		read  func() (*ChangePage, error)
		paths []string
		more  bool
	}{
		{"the page from the beginning", func() (*ChangePage, error) { return svc.Changes(ctx, reader, &from, "ops", 0) }, all, false},
		{"the baseline", func() (*ChangePage, error) { return svc.Changes(ctx, reader, nil, "ops", 0) }, []string{}, false},
		{"the seek from before the first row", func() (*ChangePage, error) {
			return svc.changesAt(ctx, reader, time.Unix(0, 0), "ops", 0)
		}, all, false},
		{"the seek from a time no row is at or after", func() (*ChangePage, error) {
			return svc.changesAt(ctx, reader, nobody, "ops", 0)
		}, []string{}, false},
		{"the newest page", func() (*ChangePage, error) { return svc.recentChanges(ctx, reader, "ops", 2) }, []string{"notes/three", "notes/two"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := tc.read()
			require.NoError(t, err)
			assert.Equal(t, tc.paths, ownPaths(page))
			assert.Equal(t, ownHead, page.Next, "the cursor is the head of the base's own log")
			assert.Equal(t, tc.more, page.HasMore)
		})
	}

	// Two pages of two: the cursor is the base's own number, and every row is shown once.
	first := fromZero(t, svc, reader, "ops")
	require.Len(t, first.Changes, 3)
	assert.Equal(t, []string{"concept.put", "concept.put", "concept.put"}, []string{first.Changes[0].Kind, first.Changes[1].Kind, first.Changes[2].Kind})
	second, err := svc.Changes(ctx, reader, &first.Changes[1].Cursor, "ops", 2)
	require.NoError(t, err)
	assert.Equal(t, all[2:], ownPaths(second))
	assert.Equal(t, ownHead, second.Next)
	assert.False(t, second.HasMore)

	// The feed that names no base is the home's, as before: the home's log holds the making and a row of no
	// base — none of the feed's kinds — and its head is its own.
	homeRows, err := svc.Changes(ctx, reader, &from, "", 0)
	require.NoError(t, err)
	assert.Empty(t, homeRows.Changes)
	assert.Equal(t, homeHead, homeRows.Next)

	// The export by --since walks the same log: a whole export prints the base's own head, and a change of the base
	// after it is found and written.
	dir := t.TempDir()
	_, err = svc.ExportBundle(ctx, "ops", dir, false)
	require.NoError(t, err)
	cursor, err := svc.FeedHead(ctx, "ops")
	require.NoError(t, err)
	assert.Equal(t, ownHead, cursor, "the head is the base's own, where its next export by --since starts")
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, _, err = svc.PutConcept(ctx, writer, "ops", "notes/one", noteOf("ops", "notes/one")+"\nChanged after the export.\n")
	require.NoError(t, err)
	delta, err := svc.ExportBundleSince(ctx, "ops", dir, cursor, true)
	require.NoError(t, err)
	assert.Equal(t, 1, delta.Changed, "a change of the base is found")
	file, err := os.ReadFile(filepath.Join(dir, "notes", "one.md"))
	require.NoError(t, err)
	assert.Contains(t, string(file), "Changed after the export.")

	// A base named that the token may not read is as an unknown one.
	stranger := &store.Token{Name: "stranger", Scopes: []string{store.ScopeRead}, BundleIDs: []string{"another-base"}}
	_, err = svc.Changes(ctx, stranger, &from, "ops", 0)
	assert.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.Changes(ctx, reader, &from, "ghost", 0)
	assert.ErrorIs(t, err, ErrNoBundle)
}

// fromZero is the page of the base named from the beginning.
func fromZero(t *testing.T, svc *Service, tok *store.Token, slug string) *ChangePage {
	t.Helper()
	from := int64(0)
	page, err := svc.Changes(t.Context(), tok, &from, slug, 0)
	require.NoError(t, err)
	return page
}

// A base whose database cannot be opened — it was dropped by hand, or its opener refuses it: every read of its feed
// answers ErrBaseDatabase naming it, never a page without the base's rows. The base's row stands in the registry, so
// it is found and allowed first; the refusal is the store's.
func TestTheFeedOfABaseWhoseDatabaseIsClosedAnswersErrBaseDatabase(t *testing.T) {
	_, home, dsn, b, _ := ownBase(t, "closed")
	ctx := t.Context()
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	from := int64(0)
	open := teststore.BaseOpener(t, dsn)
	closed := func(ctx context.Context, database string) (store.Store, error) {
		if database == b.Database {
			return nil, errors.New("the database was dropped by hand")
		}
		return open(ctx, database)
	}
	dark := New(home, nil, slog.New(slog.DiscardHandler), Config{DatabasePerBase: true, OpenDatabase: closed})
	t.Cleanup(func() { _ = dark.CloseBaseStores() })
	for name, read := range map[string]func() (*ChangePage, error){
		"the page":     func() (*ChangePage, error) { return dark.Changes(ctx, reader, &from, "closed", 0) },
		"the baseline": func() (*ChangePage, error) { return dark.Changes(ctx, reader, nil, "closed", 0) },
		"the seek":     func() (*ChangePage, error) { return dark.changesAt(ctx, reader, time.Unix(0, 0), "closed", 0) },
		"the newest":   func() (*ChangePage, error) { return dark.recentChanges(ctx, reader, "closed", 0) },
	} {
		t.Run(name, func(t *testing.T) {
			_, err := read()
			require.ErrorIs(t, err, ErrBaseDatabase)
			assert.ErrorContains(t, err, "closed")
		})
	}
	_, err := dark.FeedHead(ctx, "closed")
	require.ErrorIs(t, err, ErrBaseDatabase)
	assert.ErrorContains(t, err, "closed")
}

// With the setting off a base of the home answers as it did: the JSON of every read that names the base is the
// page the home's own statements make — compared whole — and the head an export answers is the home's.
func TestTheFeedOfABaseOfTheHomeIsTheHomeSPage(t *testing.T) {
	home, _, _ := teststore.StoreOnDB(t)
	svc := New(home, nil, slog.New(slog.DiscardHandler), Config{})
	ctx := t.Context()
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, err := svc.CreateBundle(ctx, "agent", "home-base", "", "")
	require.NoError(t, err)
	for _, p := range []string{"notes/one", "notes/two"} {
		_, _, err := svc.PutConcept(ctx, writer, "home-base", p, noteOf("home-base", p))
		require.NoError(t, err)
	}
	b, err := svc.bundle(ctx, "home-base")
	require.NoError(t, err)
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	from := int64(0)
	rows, head, err := home.Changes(ctx, 0, DefaultChangesLimit+1, []string{b.ID})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	newest, _, err := home.RecentChanges(ctx, DefaultChangesLimit+1, []string{b.ID})
	require.NoError(t, err)
	require.Len(t, newest, 2)
	for _, tc := range []struct {
		name string
		got  func() (*ChangePage, error)
		want *ChangePage
	}{
		{"the page from the beginning", func() (*ChangePage, error) { return svc.Changes(ctx, reader, &from, "home-base", 0) },
			feedPage(rows, head, DefaultChangesLimit)},
		{"the baseline", func() (*ChangePage, error) { return svc.Changes(ctx, reader, nil, "home-base", 0) },
			&ChangePage{Changes: []Change{}, Next: head}},
		{"the seek from before the first row", func() (*ChangePage, error) {
			return svc.changesAt(ctx, reader, time.Unix(0, 0), "home-base", 0)
		}, feedPage(rows, head, DefaultChangesLimit)},
		{"the seek from a time no row is at or after", func() (*ChangePage, error) {
			return svc.changesAt(ctx, reader, nobody, "home-base", 0)
		}, &ChangePage{Changes: []Change{}, Next: head}},
		{"the newest page", func() (*ChangePage, error) { return svc.recentChanges(ctx, reader, "home-base", 0) },
			&ChangePage{Changes: newest, Next: head}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := tc.got()
			require.NoError(t, err)
			assert.Equal(t, tc.want, page)
		})
	}
	own, err := svc.FeedHead(ctx, "home-base")
	require.NoError(t, err)
	assert.Equal(t, head, own, "the head an export of a base of the home answers is the home's")
}

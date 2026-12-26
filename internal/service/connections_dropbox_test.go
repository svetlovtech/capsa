package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/dropbox"
	"github.com/svetlovtech/capsa/internal/source/dropbox/dropboxtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// Dropbox's connection across the pass, over the fake: the folder listed on the first pass behind the provider's
// own cursor, a continuation naming a new file and a deletion, each page kept by its cursor; a deletion makes the
// asset gone and puts its concept in the trash; a file outside the folder is no change; the bytes are never
// fetched in the pass.

// newBoxFixture is the connections' fixture with Dropbox registered and the fake as the provider.
func newBoxFixture(t *testing.T) (*connectionFixture, *dropboxtest.Fake) {
	t.Helper()
	f := newConnectionFixture(t)
	box := dropboxtest.New()
	t.Cleanup(box.Close)
	reg := &source.Registry{}
	reg.Register(dropbox.Name, dropbox.Build)
	f.svc.SetSources(reg)
	f.svc.SetSourceClient(dropboxtest.Client(box))
	return f, box
}

func TestConnectionPassFollowsDropboxBehindItsCursor(t *testing.T) {
	f, box := newBoxFixture(t)
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.Folder("/notes/sub"),
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
	}, Cursor: "c1"})
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box",
		Root: "/notes", MaxMB: 5, Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)

	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1, Changes: 1, Created: 1}, st, "the folder itself is no row")
	a, p, v := f.asset(t, c.ID, "/notes/a.txt")
	assert.Equal(t, "a", p, "the concept's path: the file's name with .md in the place of its extension")
	assert.Equal(t, 1, v)
	assert.Equal(t, store.AssetPending, a.State)
	assert.Equal(t, "h1", a.SourceHash, "the hash as the provider gives it")
	assert.Empty(t, a.SHA256, "the bytes are not fetched in the pass")
	row, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, "c1", row.Cursor, "the provider's own cursor, handed back")
	assert.True(t, ms(f.now.Add(connectionInterval)).Equal(ms(row.NextPassAt)), "a minute to the next pass: %s", row.NextPassAt)
	assert.Equal(t, 0, row.Backoff)

	// The continuation: a new file, a deletion and a file outside the folder; the cursor moved to the page's.
	f.now = row.NextPassAt.Add(time.Second)
	box.SetPages(map[string]dropboxtest.Page{
		"c1": {Entries: []dropboxtest.Metadata{
			dropboxtest.FileMeta("id:b", "/notes/b.txt", 4, "h2"),
			dropboxtest.Deleted("/notes/a.txt"),
			dropboxtest.FileMeta("id:x", "/elsewhere/x.txt", 4, "hx"),
		}, Cursor: "c2", HasMore: true},
		"c2": {Entries: []dropboxtest.Metadata{}, Cursor: "c3"},
	})
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{Changes: 2, Created: 1, Gone: 1}, st.ConnectionCounts, "a file outside the folder is no change")
	_, p2, _ := f.asset(t, c.ID, "/notes/b.txt")
	assert.Equal(t, "b", p2)
	a, _, _ = f.asset(t, c.ID, "/notes/a.txt")
	assert.Equal(t, store.AssetGone, a.State, "the row says gone, as it stands in the trash")
	_, err = f.repo.GetAsset(t.Context(), f.base(t), "a")
	assert.ErrorIs(t, err, store.ErrNotFound, "and the concept is in the trash")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "c2", row.Cursor, "the page's cursor is kept, has_more or not: one page a pass")

	// The next page is empty: the cursor moves all the same, and no row is written.
	head, err := f.repo.AuditHead(t.Context())
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{}, st.ConnectionCounts)
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "c3", row.Cursor)
	after, err := f.repo.AuditHead(t.Context())
	require.NoError(t, err)
	assert.Equal(t, head, after, "a pass that changed nothing writes no row")
}

// An invalidated cursor relists: the continuation answers reset, the listing starts again inside the same call
// and its cursor is kept — the connection active, its backoff at none — and a file the complete listing no
// longer names is gone after its last page. A first pass reconciles nothing.
func TestConnectionPassRelistsAnInvalidatedCursorAndTheAbsentAreGone(t *testing.T) {
	f, box := newBoxFixture(t)
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
		dropboxtest.FileMeta("id:b", "/notes/b.txt", 4, "h2"),
	}, Cursor: "c1"})
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box",
		Root: "/notes", MaxMB: 5, Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)
	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1, Changes: 2, Created: 2}, st)
	row, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, "c1", row.Cursor, "a listing of one page: the change log's cursor is kept at once")
	assert.Equal(t, 0, row.Listing, "a first pass reconciles nothing: the listing is whole and its number cleared")

	// The continuation's reset: the listing again, whole on one page, naming a alone.
	f.now = row.NextPassAt.Add(time.Second)
	box.SetPages(map[string]dropboxtest.Page{"c1": {Reset: true}})
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
	}, Cursor: "c9"})
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1, Changes: 1, Gone: 1}, st)
	a, _, _ := f.asset(t, c.ID, "/notes/a.txt")
	assert.Equal(t, store.AssetPending, a.State, "a file the listing names again, by the same hash, changes nothing")
	b, _, _ := f.asset(t, c.ID, "/notes/b.txt")
	assert.Equal(t, store.AssetGone, b.State, "absent from the complete listing: gone")
	_, err = f.repo.GetAsset(t.Context(), f.base(t), "b")
	assert.ErrorIs(t, err, store.ErrNotFound, "and its concept is in the trash")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "c9", row.Cursor, "the new listing's cursor is kept")
	assert.Equal(t, store.ConnectionActive, row.State)
	assert.Equal(t, 0, row.Backoff, "a relist is never a refusal")
	assert.Equal(t, 0, row.Listing)
}

// The absent go after the last page alone, and a turn of a listing in progress reconciles nothing at its head: a
// relist of three pages names a on its first, b on its second and c on its last; d, absent from all, stands pending
// through the two first turns — gone after the third — and b and c, not named yet, are never taken for absent.
func TestConnectionPassGoesTheAbsentAfterTheLastPageAlone(t *testing.T) {
	f, box := newBoxFixture(t)
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
		dropboxtest.FileMeta("id:b", "/notes/b.txt", 4, "h2"),
		dropboxtest.FileMeta("id:c", "/notes/c.txt", 3, "h3"),
		dropboxtest.FileMeta("id:d", "/notes/d.txt", 5, "h4"),
	}, Cursor: "c1"})
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box",
		Root: "/notes", MaxMB: 5, Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	row, _ := f.repo.GetConnection(t.Context(), c.ID)
	f.now = row.NextPassAt.Add(time.Second)

	box.SetPages(map[string]dropboxtest.Page{
		"c1": {Reset: true},
		"p1": {Entries: []dropboxtest.Metadata{dropboxtest.FileMeta("id:b", "/notes/b.txt", 4, "h2")}, Cursor: "p2", HasMore: true},
		"p2": {Entries: []dropboxtest.Metadata{dropboxtest.FileMeta("id:c", "/notes/c.txt", 3, "h3")}, Cursor: "c9"},
	})
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
	}, Cursor: "p1", HasMore: true})
	pending := func(names ...string) {
		t.Helper()
		for _, name := range names {
			a, _, v := f.asset(t, c.ID, "/notes/"+name+".txt")
			assert.Equal(t, store.AssetPending, a.State, "%s stands pending", name)
			assert.Equal(t, 1, v, "%s is not written again", name)
		}
	}
	for turn, inner := range []string{"p1", "p2"} {
		st, err := f.svc.ConnectionPass(t.Context())
		require.NoError(t, err)
		assert.Equal(t, ConnectionPassStats{Connections: 1, Changes: 1}, st, "the turn %d of a listing in progress takes nothing away", turn+1)
		pending("b", "c", "d")
		row, _ = f.repo.GetConnection(t.Context(), c.ID)
		got, _, last, isListing := source.UnwrapListing(row.Cursor)
		require.True(t, isListing, "the cursor of a listing in progress is kept enveloped: %q", row.Cursor)
		assert.Equal(t, inner, got)
		assert.False(t, last)
		assert.Equal(t, 2, row.Listing, "the second listing of the connection: a number no mark of the first holds")
		f.now = row.NextPassAt.Add(time.Second)
	}

	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1, Changes: 1, Gone: 1}, st, "the last page's turn takes the absent away")
	pending("b", "c")
	d, _, _ := f.asset(t, c.ID, "/notes/d.txt")
	assert.Equal(t, store.AssetGone, d.State, "gone after the last page")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "c9", row.Cursor, "the last page's inner cursor is the change log's")
	assert.Equal(t, 0, row.Listing)
}

// More absent than a page: a turn takes one page of them away and ends, the connection due at once and the
// provider not asked, until none is absent — then the number is cleared and a turn goes on to the provider's page.
func TestConnectionPassTakesTheAbsentAPageATurn(t *testing.T) {
	f, box := newBoxFixture(t)
	f.svc.cfg.ConnectionPage = 1
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
		dropboxtest.FileMeta("id:b", "/notes/b.txt", 4, "h2"),
		dropboxtest.FileMeta("id:c", "/notes/c.txt", 3, "h3"),
	}, Cursor: "c1"})
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box",
		Root: "/notes", MaxMB: 5, Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	row, _ := f.repo.GetConnection(t.Context(), c.ID)
	f.now = row.NextPassAt.Add(time.Second)

	// The folder emptied: the relist's one page names nothing, and three files are absent — a page of one each.
	box.SetPages(map[string]dropboxtest.Page{"c1": {Reset: true}, "c9": {Entries: []dropboxtest.Metadata{}, Cursor: "c9"}})
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{}, Cursor: "c9"})
	for i, ext := range []string{"/notes/a.txt", "/notes/b.txt", "/notes/c.txt"} {
		st, err := f.svc.ConnectionPass(t.Context())
		require.NoError(t, err)
		assert.Equal(t, ConnectionPassStats{Connections: 1, Gone: 1}, st, "the turn %d", i+1)
		row, _ = f.repo.GetConnection(t.Context(), c.ID)
		a, _, _ := f.asset(t, c.ID, ext)
		assert.Equal(t, store.AssetGone, a.State, "the turn %d takes %s", i+1, ext[7:])
		if i < 2 {
			assert.Equal(t, 2, row.Listing, "the number stands while one is absent")
		}
		assert.Equal(t, "c9", row.Cursor)
		f.now = row.NextPassAt.Add(time.Second)
	}
	assert.Equal(t, 0, row.Listing, "none absent: the number is cleared")
	continuations := func() int {
		n := 0
		for _, line := range box.Calls() {
			if strings.Contains(line, "list_folder/continue") {
				n++
			}
		}
		return n
	}
	asked := continuations()
	assert.Equal(t, 1, asked, "the relist's turn alone asked the provider; the turns of the absent asked nothing")
	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1}, st, "the turn goes on to the provider's page, which is empty")
	assert.Equal(t, asked+1, continuations())
}

// A changed root is a first pass again: the cursor stands empty, the next turn lists the new folder, and the old
// root's assets, absent from its listing, are gone after its last page.
func TestConnectionPassListsANewRootAndGoesTheOldRootsAssets(t *testing.T) {
	f, box := newBoxFixture(t)
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
	}, Cursor: "c1"})
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box",
		Root: "/notes", MaxMB: 5, Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	box.SetList("/books", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:z", "/books/z.txt", 3, "hz"),
	}, Cursor: "c5"})
	moved, err := f.svc.UpdateConnection(t.Context(), f.tok, f.slug, c.ID, &ConnectionInput{Provider: dropbox.Name, Title: "the box", Root: "/books", MaxMB: 5})
	require.NoError(t, err)
	assert.Equal(t, "", moved.Cursor, "another root stands the cursor empty")
	assert.Equal(t, "/books", moved.Root)

	f.now = moved.NextPassAt.Add(time.Second)
	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1, Changes: 1, Created: 1, Gone: 1}, st)
	z, _, _ := f.asset(t, c.ID, "/books/z.txt")
	assert.Equal(t, store.AssetPending, z.State)
	a, _, _ := f.asset(t, c.ID, "/notes/a.txt")
	assert.Equal(t, store.AssetGone, a.State, "the old root's file is absent from the new root's listing")
	row, _ := f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "c5", row.Cursor)
	assert.Equal(t, 0, row.Listing)
}

// A listing abandoned by a changed root stands for nothing: its number goes with the cursor, so the new root's
// first turn takes nothing away at its head — the old listing's unmarked file stands until the new listing's last
// page, and goes gone there, as the old root's asset it is.
func TestConnectionPassForgetsAnAbandonedListingOnAnotherRoot(t *testing.T) {
	f, box := newBoxFixture(t)
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
		dropboxtest.FileMeta("id:b", "/notes/b.txt", 4, "h2"),
	}, Cursor: "c1"})
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box",
		Root: "/notes", MaxMB: 5, Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	row, _ := f.repo.GetConnection(t.Context(), c.ID)
	f.now = row.NextPassAt.Add(time.Second)

	// A relist of two pages: the first names a alone and lands; b is not named yet.
	box.SetPages(map[string]dropboxtest.Page{
		"c1": {Reset: true},
		"p2": {Entries: []dropboxtest.Metadata{
			dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
			dropboxtest.FileMeta("id:b", "/notes/b.txt", 4, "h2"),
		}, Cursor: "c9"},
	})
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
	}, Cursor: "p2", HasMore: true})
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	require.Equal(t, 2, row.Listing, "the relist is in progress")

	// The root changes before the listing's last page: the number goes with the cursor.
	box.SetList("/books", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:z", "/books/z.txt", 3, "hz"),
	}, Cursor: "q2", HasMore: true})
	box.SetPages(map[string]dropboxtest.Page{"q2": {Entries: []dropboxtest.Metadata{}, Cursor: "c5"}})
	moved, err := f.svc.UpdateConnection(t.Context(), f.tok, f.slug, c.ID, &ConnectionInput{Provider: dropbox.Name, Title: "the box",
		Root: "/books", MaxMB: 5})
	require.NoError(t, err)
	assert.Equal(t, "", moved.Cursor)
	assert.Equal(t, 0, moved.Listing, "the listing left behind stands for nothing")

	f.now = moved.NextPassAt.Add(time.Second)
	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1, Changes: 1, Created: 1}, st, "the new root's first page: nothing is taken at its head")
	b, _, _ := f.asset(t, c.ID, "/notes/b.txt")
	assert.Equal(t, store.AssetPending, b.State, "the old listing's unmarked file stands until the new listing's last page")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	f.now = row.NextPassAt.Add(time.Second)
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1, Gone: 2}, st, "the old root's two files are absent from the new root's listing")
	a, _, _ := f.asset(t, c.ID, "/notes/a.txt")
	assert.Equal(t, store.AssetGone, a.State)
	b, _, _ = f.asset(t, c.ID, "/notes/b.txt")
	assert.Equal(t, store.AssetGone, b.State)
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "c5", row.Cursor)
	assert.Equal(t, 0, row.Listing)
}

// rootBetween is the store of a pass whose first read of the page's files — after the listing, before its
// landing — is followed by a change of the connection's root.
type rootBetween struct {
	store.Store
	moved func()
	done  bool
}

func (s *rootBetween) AssetByExternal(ctx context.Context, connID int64, ext string) (a *store.Asset, p string, v int, err error) {
	if !s.done {
		s.done = true
		s.moved()
	}
	return s.Store.AssetByExternal(ctx, connID, ext)
}

// A root changed between the listing and its landing: the pass read the connection at one root and built its
// Source over it. The page is that root's, and landed under the empty cursor it would keep the old folder's
// listing cursor and follow the old folder. The store lands a page only where the connection stands at the root
// the pass read: the page is kept not, the cursor stays empty and the listing stands for nothing, the file the
// page wrote is marked by no listing, and the next pass is the new root's first.
func TestConnectionPassKeepsNotAPageListedUnderAnotherRoot(t *testing.T) {
	f, box := newBoxFixture(t)
	box.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:a", "/notes/a.txt", 12, "h1"),
	}, Cursor: "c1"})
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box",
		Root: "/notes", MaxMB: 5, Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)
	row, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	moved := false
	between := &rootBetween{Store: f.repo, moved: func() {
		moved = true
		box.SetList("/books", dropboxtest.Page{Entries: []dropboxtest.Metadata{}, Cursor: "q1"})
		_, err := f.svc.UpdateConnection(t.Context(), f.tok, f.slug, c.ID, &ConnectionInput{Provider: dropbox.Name, Title: "the box",
			Root: "/books", MaxMB: 5})
		require.NoError(t, err)
	}}
	_, status, err := f.svc.passConnection(t.Context(), between, row)
	require.NoError(t, err)
	require.True(t, moved, "the root changed between the listing and its landing")
	assert.Equal(t, "skipped", status, "the page of another root lands not")
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, "", row.Cursor, "the cursor stays the first pass's")
	assert.Equal(t, 0, row.Listing, "no listing was begun")
	// The next pass is the new root's first: its listing, whole and empty, names the file of the old root not —
	// the mark is the store's, and a file no page marked is absent under the number this listing takes.
	f.now = row.NextPassAt.Add(time.Second)
	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1, Gone: 1}, st)
	a, _, _ := f.asset(t, c.ID, "/notes/a.txt")
	assert.Equal(t, store.AssetGone, a.State, "absent from the new root's complete listing")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "q1", row.Cursor, "the new root's listing cursor is kept")
	assert.Equal(t, 0, row.Listing)
}

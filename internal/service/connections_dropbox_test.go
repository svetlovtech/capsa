package service

import (
	"encoding/json"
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

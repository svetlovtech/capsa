package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/yandex"
	"github.com/svetlovtech/capsa/internal/source/yandex/yandextest"
	"github.com/svetlovtech/capsa/internal/store"
)

// Yandex Disk's connection across the pass, over the fake: the folder followed across two pages on the first
// pass — the cursor the newest modified time as it came — a file modified since answered by the pass behind the
// cursor and its asset pending again by its new hash, the same hash changing nothing; a refused page answered by
// the backoff; the bytes never in the pass and fetched on demand by the ref, counted and compared to the
// declared size.

const diskSecret = `{"access_token":"at-disk"}`

// diskListing is the folder as the fake holds it: a folder, three files by their modified time.
func diskListing() []yandextest.Resource {
	return []yandextest.Resource{
		yandextest.Folder("disk:/notes/sub"),
		yandextest.Modified(yandextest.File("disk:/notes/a.txt", 11, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), "2026-12-20T10:00:00+03:00"),
		yandextest.Modified(yandextest.Mime(yandextest.File("disk:/notes/b.pdf", 5, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"), "application/pdf"),
			"2026-12-20T11:00:00+03:00"),
		yandextest.Modified(yandextest.File("disk:/notes/c.txt", 3, "cccccccccccccccccccccccccccccccc"), "2026-12-20T12:00:00+03:00"),
	}
}

// newDiskFixture is the connections' fixture with Yandex Disk registered and the fake as the provider, a page
// of two changes.
func newDiskFixture(t *testing.T) (*connectionFixture, *yandextest.Fake) {
	t.Helper()
	f := newConnectionFixture(t)
	disk := yandextest.New()
	t.Cleanup(disk.Close)
	disk.SetToken("at-disk")
	reg := &source.Registry{}
	reg.Register(yandex.Name, yandex.Build)
	f.svc.SetSources(reg)
	f.svc.SetSourceClient(yandextest.Client(disk))
	f.svc.cfg.ConnectionPage = 2
	return f, disk
}

func (f *connectionFixture) diskConnection(t *testing.T) *store.Connection {
	t.Helper()
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: yandex.Name, Title: "the disk",
		Root: "/notes", MaxMB: 5, Secret: json.RawMessage(diskSecret)})
	require.NoError(t, err)
	return c
}

// downloads counts the calls that followed a download link.
func downloads(disk *yandextest.Fake) int {
	n := 0
	for _, line := range disk.Calls() {
		if len(line) > 8 && line[:8] == "GET /dl/" {
			n++
		}
	}
	return n
}

func TestConnectionPassFollowsYandexDiskByTheModifiedTime(t *testing.T) {
	f, disk := newDiskFixture(t)
	disk.SetRoot("disk:/notes", diskListing()...)
	c := f.diskConnection(t)

	// The first pass: a page of two, the oldest first, and the cursor the second's modified time as it came.
	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionPassStats{Connections: 1, Changes: 2, Created: 2}, st, "the folder itself is no row")
	a, p, _ := f.asset(t, c.ID, "disk:/notes/a.txt")
	assert.Equal(t, "a", p, "the concept's path: the file's name with .md in the place of its extension")
	assert.Equal(t, store.AssetPending, a.State)
	assert.Equal(t, "md5:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", a.SourceHash, "the hash under the provider's scheme")
	assert.Empty(t, a.SHA256, "the bytes are not fetched in the pass")
	assert.Zero(t, downloads(disk))
	row, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-20T11:00:01+03:00", row.Cursor, "the second after the second's modified time, which is over: cut at n, the next pass finds the rest")
	assert.True(t, ms(f.now.Add(connectionInterval)).Equal(ms(row.NextPassAt)), "a minute to the next pass: %s", row.NextPassAt)

	// The next pass behind the cursor: the third file alone, and the cursor past its second.
	f.now = row.NextPassAt.Add(time.Second)
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{Changes: 1, Created: 1}, st.ConnectionCounts)
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "2026-12-20T12:00:01+03:00", row.Cursor)

	// Nothing newer: no change, and the cursor as it came; no row is written.
	head, err := f.repo.AuditHead(t.Context())
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{}, st.ConnectionCounts)
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "2026-12-20T12:00:01+03:00", row.Cursor)
	after, err := f.repo.AuditHead(t.Context())
	require.NoError(t, err)
	assert.Equal(t, head, after, "a pass that changed nothing writes no row")

	// A file modified since with a new hash: answered alone, and its asset pending again by that hash.
	items := diskListing()
	items[1] = yandextest.Modified(yandextest.File("disk:/notes/a.txt", 12, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab"), "2026-12-21T09:00:00+03:00")
	disk.SetRoot("disk:/notes", items...)
	f.now = row.NextPassAt.Add(time.Second)
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{Changes: 1, Updated: 1}, st.ConnectionCounts)
	a, _, v := f.asset(t, c.ID, "disk:/notes/a.txt")
	assert.Equal(t, store.AssetPending, a.State)
	assert.Equal(t, "md5:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab", a.SourceHash)
	assert.Equal(t, 2, v)
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "2026-12-21T09:00:01+03:00", row.Cursor)

	// The same file again, its time moved but its hash not: nothing changes.
	items[1] = yandextest.Modified(items[1], "2026-12-21T10:00:00+03:00")
	disk.SetRoot("disk:/notes", items...)
	f.now = row.NextPassAt.Add(time.Second)
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{Changes: 1}, st.ConnectionCounts, "the same hash is no change: answered, and nothing written")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "2026-12-21T10:00:01+03:00", row.Cursor, "and the cursor walked past it all the same")

	// A refused page: the backoff grows, the cursor stands.
	disk.RefuseAPI(503)
	f.now = row.NextPassAt.Add(time.Second)
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, st.Failed, "%+v", st)
	got, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, row.Cursor, got.Cursor)
	assert.Equal(t, "2026-12-21T10:00:01+03:00", got.Cursor)
	assert.True(t, got.NextPassAt.After(f.now.Add(connectionInterval)), "the backoff: %s", got.NextPassAt)
	disk.RefuseAPI(0)

	// A refused credential: the connection is refused until a hand changes its secret.
	f.now = got.NextPassAt.Add(time.Second)
	disk.SetToken("another")
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	got, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, store.ConnectionRefused, got.State)
}

// A listing's 404 — a folder renamed, or a root mistyped at the make — is the provider's refusal: the backoff
// grows and the pass goes on to the next connection. A download's 404 stays the file's (source.ErrUnknownFile).
func TestConnectionPassAnswersTheListingsNotFoundAsARefusal(t *testing.T) {
	f, disk := newDiskFixture(t)
	disk.SetRoot("disk:/notes", diskListing()...)
	gone, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: yandex.Name,
		Title: "a folder that is not", Root: "/mistyped", MaxMB: 5, Secret: json.RawMessage(diskSecret)})
	require.NoError(t, err)
	kept := f.diskConnection(t)

	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err, "the pass does not stop at the connection")
	assert.Equal(t, 2, st.Connections)
	assert.Equal(t, 1, st.Failed)
	assert.Equal(t, 2, st.Created, "the next connection was read: its page of two")
	row, err := f.repo.GetConnection(t.Context(), gone.ID)
	require.NoError(t, err)
	assert.Empty(t, row.Cursor)
	assert.True(t, row.NextPassAt.After(f.now.Add(connectionInterval)), "the backoff: %s", row.NextPassAt)
	row, err = f.repo.GetConnection(t.Context(), kept.ID)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-20T11:00:01+03:00", row.Cursor)
}

func TestConnectionYandexDiskAssetIsFetchedOnDemand(t *testing.T) {
	f, disk := newDiskFixture(t)
	f.svc.SetFileDir(t.TempDir())
	b, err := f.svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	disk.SetRoot("disk:/notes", diskListing()...)
	body := []byte("hello-disks")
	disk.SetFiles(map[string][]byte{"disk:/notes/a.txt": body, "disk:/notes/c.txt": []byte("ab")})
	c := f.diskConnection(t)
	f.svc.cfg.ConnectionPage = 100
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	_, p, _ := f.asset(t, c.ID, "disk:/notes/a.txt")
	assert.Zero(t, downloads(disk), "the pass asked for no bytes")

	// The first ask: fetched by the ref, stored, the row written; the bytes are the file's.
	row, rc, err := f.svc.OpenAsset(t.Context(), f.tok, f.slug, p)
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, body, got)
	assert.Equal(t, store.AssetRead, row.State)
	sum := sha256.Sum256(body)
	assert.Equal(t, hex.EncodeToString(sum[:]), row.SHA256)
	assert.Equal(t, 1, downloads(disk), "the ask followed the link once")

	// The second ask: the store's, and the source is asked nothing more.
	_, rc, err = f.svc.OpenAsset(t.Context(), f.tok, f.slug, p)
	require.NoError(t, err)
	_, err = io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, 1, downloads(disk))

	// A file whose bytes are fewer than its declared size: refused whole, and nothing stored.
	_, short, _ := f.asset(t, c.ID, "disk:/notes/c.txt")
	_, _, err = f.svc.OpenAsset(t.Context(), f.tok, f.slug, short)
	assert.ErrorIs(t, err, source.ErrRefused, "the size compared: %v", err)
	kept, err := f.repo.GetAsset(t.Context(), b, short)
	require.NoError(t, err)
	assert.Empty(t, kept.SHA256, "nothing was written for it")

	// A file the source has no more: unknown.
	disk.SetFiles(map[string][]byte{})
	_, _, err = f.svc.OpenAsset(t.Context(), f.tok, f.slug, short)
	assert.ErrorIs(t, err, source.ErrUnknownFile)
}

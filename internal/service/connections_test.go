package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/gdrive"
	"github.com/svetlovtech/capsa/internal/source/gdrive/gdrivetest"
	"github.com/svetlovtech/capsa/internal/store"
)

// A connection's pass and its doors, over the fake of the provider's API: two pages followed across passes,
// the cursor kept, a deletion gone and in the trash, the same hash changing nothing, a refused page answered
// by the backoff and nothing written past it, a page another replica kept first. No account, no credential.

const driveSecret = `{"client_id":"id-1.apps","client_secret":"s-1","refresh_token":"rt-1"}`

type connectionFixture struct {
	serviceFixture
	fake *gdrivetest.Fake
	tok  *store.Token
	// now is the service's clock: a fixed instant a test moves.
	now time.Time
}

func newConnectionFixture(t *testing.T) *connectionFixture {
	t.Helper()
	f := &connectionFixture{newServiceFixture(t), nil, nil, time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}
	f.svc.now = func() time.Time { return f.now }
	f.tok = &store.Token{Name: "admin", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
	_, err := f.svc.CreateBundle(t.Context(), "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	reg := &source.Registry{}
	reg.Register(gdrive.Name, gdrive.Build)
	f.svc.SetSources(reg)
	f.fake = gdrivetest.New("start-1")
	t.Cleanup(f.fake.Close)
	f.svc.SetSourceClient(gdrivetest.Client(f.fake))
	f.fake.SetList(map[string]gdrivetest.ListPage{"": {}}) // an empty folder, until a test says otherwise
	return f
}

func (f *connectionFixture) driveFile(id, name, size, md5 string) gdrivetest.File {
	return gdrivetest.File{ID: id, Name: name, MimeType: "text/plain", Size: size, MD5: md5, Parents: []string{"root-folder"}}
}

func (f *connectionFixture) connect(t *testing.T) *store.Connection {
	t.Helper()
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: gdrive.Name, Title: "the folder",
		Root: "root-folder", MaxMB: 5, Secret: json.RawMessage(driveSecret)})
	require.NoError(t, err)
	return c
}

func (f *connectionFixture) asset(t *testing.T, connID int64, ext string) (a *store.Asset, p string, v int) {
	t.Helper()
	a, p, v, err := f.repo.AssetByExternal(t.Context(), connID, ext)
	require.NoError(t, err, "the asset %s", ext)
	return a, p, v
}

func TestConnectionPassListsTheFolderThenFollowsTheChangeLog(t *testing.T) {
	f := newConnectionFixture(t)
	f.fake.SetList(map[string]gdrivetest.ListPage{"": {Files: []gdrivetest.File{f.driveFile("f1", "notes.txt", "12", "aa")}}})
	c := f.connect(t)

	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, connectionPassStats{Connections: 1, Changes: 1, Created: 1}, st)
	a, p, v := f.asset(t, c.ID, "f1")
	assert.Equal(t, "notes", p, "the concept's path: the file's name with .md in the place of its extension")
	assert.Equal(t, 1, v)
	assert.Equal(t, store.AssetPending, a.State)
	assert.Equal(t, "aa", a.SourceHash)
	assert.Empty(t, a.SHA256, "the bytes are not fetched in the pass")
	assert.Equal(t, store.AssetConnection, a.Kind)
	row, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, `{"k":"chg","p":"start-1"}`, row.Cursor, "the listing ended: the change log behind the start token")
	assert.True(t, ms(f.now.Add(connectionInterval)).Equal(ms(row.NextPassAt)), "a minute to the next pass: %s", row.NextPassAt)
	assert.Equal(t, 0, row.Backoff)

	// Two pages across two passes: a new file and a changed one, then the first gone.
	f.now = row.NextPassAt.Add(time.Second)
	f.fake.SetPages(map[string]gdrivetest.Page{
		"start-1": {Changes: []gdrivetest.Entry{
			{FileID: "f2", File: &[]gdrivetest.File{f.driveFile("f2", "second.txt", "4", "dd")}[0]},
			{FileID: "f1", File: &[]gdrivetest.File{f.driveFile("f1", "notes.txt", "13", "aa2")}[0]},
		}, Next: "p2"},
		"p2": {Changes: []gdrivetest.Entry{{FileID: "f1", Removed: true}}, NewStart: "ns-1"},
	})
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{Changes: 2, Created: 1, Updated: 1}, st.ConnectionCounts)
	_, p2, _ := f.asset(t, c.ID, "f2")
	assert.Equal(t, "second", p2)
	a, _, v = f.asset(t, c.ID, "f1")
	assert.Equal(t, "aa2", a.SourceHash, "a new hash: pending anew")
	assert.Equal(t, 2, v)
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, `{"k":"chg","p":"p2"}`, row.Cursor)

	f.now = row.NextPassAt.Add(time.Second)
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{Changes: 1, Gone: 1}, st.ConnectionCounts)
	a, _, _ = f.asset(t, c.ID, "f1")
	assert.Equal(t, store.AssetGone, a.State, "the row says gone, as it stands in the trash")
	_, err = f.repo.GetAsset(t.Context(), f.base(t), "notes")
	assert.ErrorIs(t, err, store.ErrNotFound, "and the concept is in the trash")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, `{"k":"chg","p":"ns-1"}`, row.Cursor, "the last page's newStartPageToken is kept")

	// The same hash again changes nothing: no write, no row of the pass.
	head, err := f.repo.AuditHead(t.Context())
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)
	f.fake.SetPages(map[string]gdrivetest.Page{"ns-1": {Changes: []gdrivetest.Entry{
		{FileID: "f2", File: &[]gdrivetest.File{f.driveFile("f2", "second.txt", "4", "dd")}[0]},
		{FileID: "f9", Removed: true},
	}, NewStart: "ns-2"}})
	st, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{Changes: 2}, st.ConnectionCounts, "a file never taken, gone, is nothing")
	after, err := f.repo.AuditHead(t.Context())
	require.NoError(t, err)
	assert.Equal(t, head, after, "a pass that changed nothing writes no row")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, `{"k":"chg","p":"ns-2"}`, row.Cursor, "the cursor is kept all the same")
}

func TestConnectionPassRefusedPageAnswersBackoffAndWritesNothingPastIt(t *testing.T) {
	f := newConnectionFixture(t)
	c := f.connect(t)
	_, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	row, _ := f.repo.GetConnection(t.Context(), c.ID)
	head, _ := f.repo.AuditHead(t.Context())

	f.now = row.NextPassAt.Add(time.Second)
	f.fake.SetPages(map[string]gdrivetest.Page{"start-1": {Status: http.StatusServiceUnavailable}})
	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err, "a refusal is counted, never the pass's error")
	assert.Equal(t, connectionPassStats{Connections: 1, Failed: 1}, st)
	row2, _ := f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, row.Cursor, row2.Cursor, "the cursor stands where the last page that stood left it")
	assert.Equal(t, 1, row2.Backoff)
	assert.WithinDuration(t, time.Now().Add(connectionMinDelay), row2.NextPassAt, 10*time.Second, "the database's clock, a minute")
	after, _ := f.repo.AuditHead(t.Context())
	assert.Equal(t, head, after, "nothing was written")

	// The delay doubles, an hour at most.
	f.now = row2.NextPassAt.Add(time.Second)
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	row3, _ := f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, 2, row3.Backoff)
	assert.WithinDuration(t, time.Now().Add(2*connectionMinDelay), row3.NextPassAt, 10*time.Second, "doubled")
	for n, want := range map[int]time.Duration{0: time.Minute, 1: time.Minute, 2: 2 * time.Minute, 5: 16 * time.Minute, 6: 32 * time.Minute,
		7: time.Hour, 40: time.Hour} {
		assert.Equal(t, want, connectionDelay(n), "the failure %d", n)
	}
}

// TestConnectionPassNamesTheClassOfAPageThatDidNotCome pins the line of a failed page by what happened: the
// connection stopped mid-request, a route that holds the request until the client gives up, and a 403 — three
// lines, three classes, and the word «refused» on the first two nowhere: an outage read as the provider's
// refusal sent the operator to the credential.
func TestConnectionPassNamesTheClassOfAPageThatDidNotCome(t *testing.T) {
	f := newConnectionFixture(t)
	var logs bytes.Buffer
	f.svc.logger = slog.New(slog.NewTextHandler(&logs, nil))
	c := f.connect(t)
	for _, tc := range []struct {
		name   string
		set    func()
		class  string
		text   string
		refuse bool
	}{
		{"stopped mid-request", func() { f.fake.Manner(gdrivetest.Drops) }, "unreachable", "capsa: the source did not answer", false},
		{"timing out", func() { f.fake.Manner(gdrivetest.Stalls) }, "timeout", "capsa: the source did not answer in time", false},
		{"answering 403", func() { f.fake.Manner(gdrivetest.Answers); f.fake.Refuse(0, http.StatusForbidden) }, "refused",
			"the provider answered 403", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			tc.set()
			row, err := f.repo.GetConnection(t.Context(), c.ID)
			require.NoError(t, err)
			f.now = row.NextPassAt.Add(time.Second)
			_, err = f.svc.ConnectionPass(t.Context())
			require.NoError(t, err, "a page that did not come is counted, never the pass's error")
			var line string
			for l := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
				if strings.Contains(l, "backoff") {
					require.Empty(t, line, "one line of the failed page: %s", logs.String())
					line = l
				}
			}
			require.NotEmpty(t, line, "the pass wrote its line of the failed page: %s", logs.String())
			assert.Contains(t, line, "connection="+strconv.FormatInt(c.ID, 10))
			assert.Contains(t, line, "provider="+gdrive.Name, "the connection's provider is named")
			assert.Contains(t, line, "class="+tc.class, "the line names the class of the failure")
			assert.Contains(t, line, tc.text, "the error names what happened")
			if !tc.refuse {
				assert.NotContains(t, line, "refused", "an outage or a timeout is not the provider's refusal")
			}
			assert.NotContains(t, logs.String(), f.fake.URL, "no address in the log")
		})
	}
}

func TestConnectionPassMarksARefusedCredential(t *testing.T) {
	f := newConnectionFixture(t)
	c := f.connect(t)
	f.fake.Refuse(http.StatusBadRequest, 0)
	_, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	row, _ := f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, store.ConnectionRefused, row.State)
	assert.Equal(t, 0, row.Backoff, "a refused credential is not a backoff")

	st, err := f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, st.Connections, "a connection refused is not due: a hand changes its secret and makes it active")
}

// rivalProvider is a provider whose page is read by two replicas at once: its Changes moves the cursor as
// another replica's write would, before the pass keeps its own.
type rivalProvider struct {
	moved func()
	seen  int
}

func (r *rivalProvider) Changes(context.Context, string, int) ([]source.Change, string, error) {
	r.seen++
	r.moved()
	return nil, "rival-cursor", nil
}

func (r *rivalProvider) Fetch(context.Context, source.Ref) (io.ReadCloser, source.Facts, error) {
	return nil, source.Facts{}, source.ErrUnknownFile
}

func TestConnectionPassEndsWhereAnotherReplicaKeptThePage(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &rivalProvider{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.moved = func() {
		_, err := f.repo.ConnectionSynced(t.Context(), c.ID, "", "the-rival's", time.Now(), nil, nil)
		require.NoError(t, err)
	}
	counts, status, err := f.svc.passConnection(t.Context(), f.repo, c)
	require.NoError(t, err)
	assert.Equal(t, "skipped", status)
	assert.Equal(t, ConnectionCounts{}, counts)
	row, _ := f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "the-rival's", row.Cursor, "the rival's cursor stands; the pass wrote nothing over it")
}

func TestConnectionDoors(t *testing.T) {
	f := newConnectionFixture(t)
	writer := &store.Token{Name: "writer", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, err := f.svc.Connections(t.Context(), writer, f.slug)
	assert.ErrorIs(t, err, ErrForbidden, "the doors are the admin API's alone")

	_, err = f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "no-such", Title: "t", Root: "r", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	assert.ErrorIs(t, err, ErrForbidden, "a provider nothing stands under")
	_, err = f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: gdrive.Name, Title: "t", Root: "r", MaxMB: 1})
	assert.ErrorIs(t, err, source.ErrInvalidSecret, "the secret is due at the make")
	_, err = f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: gdrive.Name, Title: "t", Root: "r", MaxMB: 1,
		Secret: json.RawMessage(`{"client_id":"i"}`)})
	assert.ErrorIs(t, err, source.ErrInvalidSecret, "the provider takes not a secret without its fields")
	assert.Empty(t, f.fake.Calls(), "and nothing was asked of the provider")

	made := f.connect(t)
	listed, err := f.svc.Connections(t.Context(), f.tok, f.slug)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	b, _ := json.Marshal(listed)
	assert.NotContains(t, string(b), "s-1")
	assert.NotContains(t, string(b), "refresh_token")
	assert.NotContains(t, string(b), "start-1", "the cursor's value is in no answer")
	assert.Contains(t, string(b), `"backoff":0`)

	changed, err := f.svc.UpdateConnection(t.Context(), f.tok, f.slug, made.ID, &ConnectionInput{Title: "renamed", Root: "root-folder", MaxMB: 2, State: store.ConnectionPaused})
	require.NoError(t, err)
	assert.Equal(t, "renamed", changed.Title)
	assert.Equal(t, gdrive.Name, changed.Provider, "the provider stays")
	assert.Equal(t, store.ConnectionPaused, changed.State)
	_, err = f.svc.UpdateConnection(t.Context(), f.tok, f.slug, made.ID, &ConnectionInput{Title: "x", Root: "r", MaxMB: 1, Provider: "other"})
	assert.ErrorIs(t, err, ErrForbidden, "the provider is the connection's own")
	_, err = f.svc.SyncConnection(t.Context(), f.tok, f.slug, made.ID)
	assert.ErrorIs(t, err, ErrForbidden, "a paused connection is not synced")
	active, err := f.svc.UpdateConnection(t.Context(), f.tok, f.slug, made.ID, &ConnectionInput{Title: "renamed", Root: "root-folder", MaxMB: 2, State: store.ConnectionActive})
	require.NoError(t, err)
	assert.True(t, active.NextPassAt.Before(time.Now().Add(time.Second)), "made active again: due at once")

	counts, err := f.svc.SyncConnection(t.Context(), f.tok, f.slug, made.ID)
	require.NoError(t, err)
	assert.Equal(t, ConnectionCounts{}, *counts, "the folder is empty: a page kept, nothing written")

	_, err = f.svc.Connections(t.Context(), f.tok, "no-such-bundle")
	assert.ErrorIs(t, err, ErrNoBundle)
	_, err = f.svc.UpdateConnection(t.Context(), f.tok, "no-such-bundle", made.ID, &ConnectionInput{Title: "x", Root: "r", MaxMB: 1})
	assert.ErrorIs(t, err, ErrNoBundle)

	restricted := &store.Token{Name: "other-base", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, BundleIDs: []string{"another"}}
	_, err = f.svc.Connections(t.Context(), restricted, f.slug)
	assert.ErrorIs(t, err, ErrNoBundle, "a foreign bundle is as an unknown one")
	err = f.svc.DeleteConnection(t.Context(), restricted, f.slug, made.ID)
	assert.ErrorIs(t, err, ErrNoBundle)

	require.NoError(t, f.svc.DeleteConnection(t.Context(), f.tok, f.slug, made.ID))
	_, err = f.repo.GetConnection(t.Context(), made.ID)
	assert.ErrorIs(t, err, store.ErrNotFound)
	err = f.svc.DeleteConnection(t.Context(), f.tok, f.slug, made.ID)
	assert.ErrorIs(t, err, store.ErrNotFound)

	entries, err := f.repo.AuditAfter(t.Context(), 0, 20)
	require.NoError(t, err)
	actions := make([]string, 0, len(entries))
	for _, e := range entries {
		actions = append(actions, e.Action)
	}
	assert.Equal(t, []string{"bundle.create", store.ActionConnectionCreate, store.ActionConnectionUpdate, store.ActionConnectionUpdate,
		store.ActionConnectionDelete}, actions, "oldest first; a refused door writes no row, and a sync that changed nothing writes no row")
	for _, e := range entries {
		detail, _ := json.Marshal(e.Detail)
		assert.NotContains(t, string(detail), "s-1", "the audit's detail carries identifiers alone")
		assert.False(t, strings.Contains(string(detail), "refresh_token"), "never a credential")
	}
}

// ms is an instant as the database keeps it: a millisecond.
func ms(t time.Time) time.Time { return t.Truncate(time.Millisecond) }

func TestRefusedByRule(t *testing.T) {
	assert.True(t, refusedByRule(&policyError{reason: "x", cause: ErrForbidden}))
	assert.True(t, refusedByRule(ErrInvalidPath))
	assert.False(t, refusedByRule(fmt.Errorf("%w: a path", store.ErrLeaseHeld)), "a lease held by another token ends the pass: the page is read again")
	assert.True(t, refusedForNow(fmt.Errorf("%w: a path", store.ErrLeaseHeld)), "the reconciliation alone goes on past it")
	assert.True(t, refusedForNow(ErrVersionConflict), "a rule's refusal is refused for now too")
	assert.False(t, refusedByRule(errors.New("the store's")))
	assert.False(t, refusedByRule(nil))
}

// A fetch on demand: the asset's bytes are not in the pass's way; the first ask fetches the file from the source,
// counts it under the connection's bound, stores it by its hash and writes the row's sha256 under the guard of
// the ask's read; the second ask opens the store and asks the source nothing. A file the source lost answers as
// unknown and stores nothing. A with-the-server test: the pass and the ask write.
func TestConnectionAssetIsFetchedOnDemand(t *testing.T) {
	f := newConnectionFixture(t)
	f.svc.SetFileDir(t.TempDir())
	b, err := f.svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	f.fake.SetList(map[string]gdrivetest.ListPage{"": {Files: []gdrivetest.File{
		f.driveFile("f1", "notes.txt", "12", "aa"), f.driveFile("f2", "gone.txt", "3", "cc"),
	}}})
	f.fake.SetFiles(map[string]gdrivetest.File{
		"f1": {ID: "f1", Name: "notes.txt", MimeType: "text/plain", Size: "12", MD5: "aa", Parents: []string{"root-folder"}},
	}, map[string][]byte{"f1": []byte("hello, drive")})
	c := f.connect(t)
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	a, p, _ := f.asset(t, c.ID, "f1")
	assert.Empty(t, a.SHA256, "the pass fetched nothing")
	media := 0
	for _, line := range f.fake.Calls() {
		if strings.Contains(line, "alt=media") {
			media++
		}
	}
	assert.Zero(t, media, "no media was asked in the pass")

	// The first ask: fetched, stored, the row written; the bytes are the file's.
	row, rc, err := f.svc.OpenAsset(t.Context(), f.tok, f.slug, p)
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, "hello, drive", string(got))
	assert.Equal(t, store.AssetRead, row.State)
	sum := sha256.Sum256([]byte("hello, drive"))
	assert.Equal(t, hex.EncodeToString(sum[:]), row.SHA256)
	kept, err := f.repo.GetAsset(t.Context(), b, p)
	require.NoError(t, err)
	assert.Equal(t, row.SHA256, kept.SHA256)
	assert.Equal(t, store.AssetRead, kept.State)
	media = 0
	for _, line := range f.fake.Calls() {
		if strings.Contains(line, "alt=media") {
			media++
		}
	}
	assert.Equal(t, 1, media, "the ask fetched the media once")

	// The second ask: the store's, and the source is asked nothing more.
	_, rc, err = f.svc.OpenAsset(t.Context(), f.tok, f.slug, p)
	require.NoError(t, err)
	got, err = io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, "hello, drive", string(got))
	media = 0
	for _, line := range f.fake.Calls() {
		if strings.Contains(line, "alt=media") {
			media++
		}
	}
	assert.Equal(t, 1, media, "the second ask opened the store")

	// A file the source has no more: unknown, and nothing stored.
	_, gone, _ := f.asset(t, c.ID, "f2")
	_, _, err = f.svc.OpenAsset(t.Context(), f.tok, f.slug, gone)
	assert.ErrorIs(t, err, source.ErrUnknownFile, "the source has no such file: %v", err)
	lost, err := f.repo.GetAsset(t.Context(), b, gone)
	require.NoError(t, err)
	assert.Empty(t, lost.SHA256, "nothing was written for it")
}

// mediaRival is the source's client with another writer's step between an ask's read of the row and its
// completion: under answers once, as the media the ask fetched has come back.
type mediaRival struct {
	rt    http.RoundTripper
	under func()
	armed bool
	err   error
}

func (r *mediaRival) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.rt.RoundTrip(req)
	if r.armed && strings.Contains(req.URL.RawQuery, "alt=media") {
		r.armed = false
		r.under()
	}
	return resp, err
}

// A fetch on demand under a write: the file moved on to another source hash between the ask's read of the row and
// its completion — a change's write or the unchanged lane's renewal sets the row anew, pending and with no hash
// still. The bytes the ask fetched are not the row's: nothing is written, the ask is refused, and the row stands
// for the next ask. A with-the-server test: the pass, the ask and the rival's write.
func TestConnectionAssetFetchIsRefusedWhereTheHashMovedUnderTheAsk(t *testing.T) {
	f := newConnectionFixture(t)
	f.svc.SetFileDir(t.TempDir())
	b, err := f.svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	f.fake.SetList(map[string]gdrivetest.ListPage{"": {Files: []gdrivetest.File{f.driveFile("f1", "notes.txt", "12", "aa")}}})
	f.fake.SetFiles(map[string]gdrivetest.File{
		"f1": {ID: "f1", Name: "notes.txt", MimeType: "text/plain", Size: "12", MD5: "aa", Parents: []string{"root-folder"}},
	}, map[string][]byte{"f1": []byte("hello, drive")})
	c := f.connect(t)
	_, err = f.svc.ConnectionPass(t.Context())
	require.NoError(t, err)
	_, p, _ := f.asset(t, c.ID, "f1")

	// The rival's write lands as the media comes back: the row anew under another source hash, pending, with no hash.
	rival := &mediaRival{rt: gdrivetest.Client(f.fake).Transport, armed: true}
	rival.under = func() {
		_, rival.err = f.db.ExecContext(t.Context(), `UPDATE assets SET source_hash = 'bb', sha256 = NULL, state = $1
			WHERE connection_id = $2 AND external_id = 'f1'`, store.AssetPending, c.ID)
	}
	f.svc.SetSourceClient(&http.Client{Transport: rival})

	_, _, err = f.svc.OpenAsset(t.Context(), f.tok, f.slug, p)
	require.NoError(t, rival.err, "the rival's write")
	assert.ErrorIs(t, err, ErrVersionConflict, "the file changed under the ask: %v", err)
	kept, err := f.repo.GetAsset(t.Context(), b, p)
	require.NoError(t, err)
	assert.Empty(t, kept.SHA256, "the bytes the ask fetched are not the row's: nothing was written")
	assert.Equal(t, store.AssetPending, kept.State)
	assert.Equal(t, "bb", kept.SourceHash)
}

// A fetch on demand under a relist, and of a file whose source gives no hash: the row moved under the ask in the
// two ways its source hash does not tell — a listing's reconciliation set it gone with the hash as it was, and a
// write set a hashless row anew at another size. The bytes the ask fetched are no row's: the ask is refused, nothing
// is written, and the row stands for the next ask or the pass. A with-the-server test.
func TestConnectionAssetFetchIsRefusedWhereTheRowMovedUnderTheAsk(t *testing.T) {
	cases := []struct {
		name  string
		md5   string
		set   string
		state string
		size  int64
	}{
		{name: "gone under the ask, its hash unmoved", md5: "aa", set: `state = $1, sha256 = NULL`, state: store.AssetGone, size: 12},
		{name: "no hash, another size under the ask", md5: "", set: `size = 13, sha256 = NULL, state = $1`, state: store.AssetPending, size: 13},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newConnectionFixture(t)
			f.svc.SetFileDir(t.TempDir())
			b, err := f.svc.bundle(t.Context(), f.slug)
			require.NoError(t, err)
			f.fake.SetList(map[string]gdrivetest.ListPage{"": {Files: []gdrivetest.File{f.driveFile("f1", "notes.txt", "12", tc.md5)}}})
			f.fake.SetFiles(map[string]gdrivetest.File{
				"f1": {ID: "f1", Name: "notes.txt", MimeType: "text/plain", Size: "12", MD5: tc.md5, Parents: []string{"root-folder"}},
			}, map[string][]byte{"f1": []byte("hello, drive")})
			c := f.connect(t)
			_, err = f.svc.ConnectionPass(t.Context())
			require.NoError(t, err)
			_, p, _ := f.asset(t, c.ID, "f1")

			// The rival's write lands as the media comes back.
			rival := &mediaRival{rt: gdrivetest.Client(f.fake).Transport, armed: true}
			rival.under = func() {
				_, rival.err = f.db.ExecContext(t.Context(), `UPDATE assets SET `+tc.set+`
					WHERE connection_id = $2 AND external_id = 'f1'`, tc.state, c.ID)
			}
			f.svc.SetSourceClient(&http.Client{Transport: rival})

			_, _, err = f.svc.OpenAsset(t.Context(), f.tok, f.slug, p)
			require.NoError(t, rival.err, "the rival's write")
			assert.ErrorIs(t, err, ErrVersionConflict, "the row moved under the ask: %v", err)
			kept, err := f.repo.GetAsset(t.Context(), b, p)
			require.NoError(t, err)
			assert.Empty(t, kept.SHA256, "the bytes the ask fetched are no row's: nothing was written")
			assert.Equal(t, tc.state, kept.State, "the row stands as the rival's write left it")
			assert.EqualValues(t, tc.size, kept.Size)
			assert.Equal(t, tc.md5, kept.SourceHash)
		})
	}
}

// listingRival is a provider whose pages of a listing a test names, each a function: one keeps the page before
// the pass does, as another replica's write of the same page would.
type listingRival struct {
	pages []func() ([]source.Change, string, error)
	seen  int
}

func (r *listingRival) Changes(context.Context, string, int) ([]source.Change, string, error) {
	i := r.seen
	r.seen++
	if i >= len(r.pages) {
		return nil, "rival-cursor", nil
	}
	return r.pages[i]()
}

func (r *listingRival) Fetch(context.Context, source.Ref) (io.ReadCloser, source.Facts, error) {
	return nil, source.Facts{}, source.ErrUnknownFile
}

// A listing's last page that another replica kept first reconciles nothing: the marks and the cursor land
// together or not at all, and the file the relist did not name stands as it was; a listing of two pages, so the
// number the rival left standing is not the zero a one-page listing would clear.
func TestConnectionPassEndsWhereAnotherReplicaKeptTheListingsLastPage(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{{ExternalID: "id:a", Name: "a.txt", MediaType: "text/plain", Size: 3, Hash: "h1"}}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			_, err := f.repo.ConnectionSynced(t.Context(), c.ID, source.WrapListing("c1", true, false), "the-rival's", time.Now(), nil, nil)
			require.NoError(t, err)
			require.NoError(t, err)
			return []source.Change{}, source.WrapListing("c2", false, true), nil
		},
	}
	counts, status, err := f.svc.passConnection(t.Context(), f.repo, c)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Changes: 1, Created: 1}, counts)
	row, _ := f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, source.WrapListing("c1", true, false), row.Cursor, "the first page's cursor, enveloped: the listing goes on")

	counts, status, err = f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "skipped", status)
	assert.Equal(t, ConnectionCounts{}, counts)
	a, _, _ := f.asset(t, c.ID, "id:a")
	assert.Equal(t, store.AssetPending, a.State, "nothing is reconciled by a replica that kept not the page")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "the-rival's", row.Cursor)
	assert.Equal(t, 1, row.Listing, "the number stands: the rival landed the last page without its marks, and the next turn reads the absent")
}

// The rival lands the last page as a pass does, with its marks: the file the page named carries the standing number.
// The replica that kept not the page still reconciles nothing, and the turn after — the change log behind the
// rival's cursor — asks the absent at its head, finds the file named and clears the number: a file the listing named
// is never taken for absent, where a rival landing without its marks left it so.
func TestConnectionPassEndsWhereAnotherReplicaKeptTheListingsLastPageWithItsMarks(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{{ExternalID: "id:a", Name: "a.txt", MediaType: "text/plain", Size: 3, Hash: "h1"}}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			landed, err := f.repo.ConnectionSynced(t.Context(), c.ID, source.WrapListing("c1", true, false), "the-rival's", time.Now(), nil,
				&store.ListingPage{IDs: []string{"id:a"}})
			require.NoError(t, err)
			require.True(t, landed, "the rival lands the last page")
			return []source.Change{}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{}, "the-log's", nil
		},
	}
	counts, status, err := f.svc.passConnection(t.Context(), f.repo, c)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Changes: 1, Created: 1}, counts)
	row, _ := f.repo.GetConnection(t.Context(), c.ID)
	f.now = row.NextPassAt.Add(time.Second)

	counts, status, err = f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "skipped", status)
	assert.Equal(t, ConnectionCounts{}, counts)
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "the-rival's", row.Cursor)
	assert.Equal(t, 1, row.Listing, "the number stands until a turn reconciles under it")
	f.now = row.NextPassAt.Add(time.Second)

	counts, status, err = f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{}, counts)
	a, _, _ := f.asset(t, c.ID, "id:a")
	assert.Equal(t, store.AssetPending, a.State, "a file the listing named is not taken for absent")
	row, _ = f.repo.GetConnection(t.Context(), c.ID)
	assert.Equal(t, "the-log's", row.Cursor)
	assert.Zero(t, row.Listing, "nothing is absent: the number is cleared")
}

// rivalFile is a file a rival's page names.
func rivalFile(id string) source.Change {
	return source.Change{ExternalID: "id:" + id, Name: id + ".txt", MediaType: "text/plain", Size: 3, Hash: "h-" + id}
}

// aHashAloneRival is a connection of the rival's provider with one file its log named once, and the pass's
// change of that file under the hash named: the name, the type, the size and the time are the concept's body,
// the hash is the row's — so a change of the hash alone builds the stored concept byte for byte.
func aHashAloneRival(t *testing.T) (f *connectionFixture, c *store.Connection, bundle *store.Bundle, change func(hash string) ConnectionCounts) {
	t.Helper()
	f = newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	bundle, err = f.repo.BundleByID(t.Context(), c.BundleID)
	require.NoError(t, err)
	change = func(hash string) ConnectionCounts {
		t.Helper()
		ch := rivalFile("b")
		ch.Hash = hash
		counts := ConnectionCounts{}
		skipped, err := f.svc.applyChange(t.Context(), f.repo, bundle, c, &ch, &counts)
		require.NoError(t, err)
		require.False(t, skipped)
		return counts
	}
	assert.Equal(t, ConnectionCounts{Changes: 1, Created: 1}, change("h-b"), "the log named the file once")
	return f, c, bundle, change
}

// A change whose hash alone differs writes the concept nothing, and the store sets the file's row anew by its
// facts: pending, the new hash, to be fetched again. The pass counts it updated; the concept's version stands.
// Before, the row kept its old hash and the new bytes were never fetched.
func TestConnectionPassSetsTheRowAnewWhereTheHashAloneMoved(t *testing.T) {
	f, c, _, change := aHashAloneRival(t)
	_, p, v := f.asset(t, c.ID, "id:b")
	assert.Equal(t, ConnectionCounts{Changes: 1, Updated: 1}, change("h-b-again"), "counted updated")
	a, again, version := f.asset(t, c.ID, "id:b")
	assert.Equal(t, p, again, "the same concept")
	assert.Equal(t, v, version, "the concept's version stands: the write changed nothing")
	assert.Equal(t, "h-b-again", a.SourceHash, "the row carries the new hash")
	assert.Equal(t, store.AssetPending, a.State)
}

// The same change over a concept a hand put in the trash between the pages: the write of the content the concept
// holds brings it back, and the row is written with it — pending, the new hash, one version on. Before, the
// revival marked the row alone and the file stayed as the trash found it.
func TestConnectionPassBringsATrashedFileBackWithTheHashAloneMoved(t *testing.T) {
	f, c, bundle, change := aHashAloneRival(t)
	_, p, v := f.asset(t, c.ID, "id:b")
	_, err := f.repo.TrashConcept(t.Context(), bundle.ID, p, store.WriteOptions{ExpectedVersion: v}, store.AuditRow{Action: store.ActionConceptDelete})
	require.NoError(t, err, "a hand put the concept in the trash between the pages")
	assert.Equal(t, ConnectionCounts{Changes: 1, Updated: 1}, change("h-b-once-more"), "counted updated")
	a, _, version := f.asset(t, c.ID, "id:b")
	assert.Equal(t, v+1, version, "live again, one version on")
	assert.Equal(t, "h-b-once-more", a.SourceHash, "the row carries the new hash")
	assert.Equal(t, store.AssetPending, a.State)
	_, err = f.repo.GetConcept(t.Context(), bundle.ID, p)
	require.NoError(t, err, "the concept is live, not in the trash")
}

// markedBeforeTrash is the store of a pass whose own gone-write landed and whose trash after it comes behind a
// page's mark: the mark lands through the inner store before the trash is asked.
type markedBeforeTrash struct {
	store.Store
	mark func()
	done bool
}

//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *markedBeforeTrash) TrashConcept(ctx context.Context, bundleID, p string, o store.WriteOptions, audit store.AuditRow) (*store.Concept, error) {
	if !s.done && o.Asset != nil && o.Asset.UnderListing > 0 {
		s.done = true
		s.mark()
	}
	return s.Store.TrashConcept(ctx, bundleID, p, o, audit)
}

// A page's mark between the pass's own gone-write and its trash: the gone-write landed — the row gone, the concept
// live with the gone body — and the trash finds the mark and trashes nothing. The listing names the file, and the
// pass writes it back in the turn, as it does after a reread: the row pending, the concept live with the live body,
// counted updated, never gone — where before the row stood gone and marked, named by no listing again.
func TestConnectionPassBringsAFileBackWhoseTrashAPagesMarkRefused(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 2)
	bundle, err := f.repo.BundleByID(t.Context(), row.BundleID)
	require.NoError(t, err)
	_, pb, _ := f.asset(t, c.ID, "id:b")
	marked := false
	between := &markedBeforeTrash{Store: f.repo, mark: func() {
		marked = true
		standing, err := f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
		landed, err := f.repo.ConnectionSynced(t.Context(), c.ID, standing.Cursor, "c-page", standing.NextPassAt, nil,
			&store.ListingPage{IDs: []string{"id:b"}})
		require.NoError(t, err)
		require.True(t, landed, "the page landed its mark")
	}}
	// The relist names a alone: b is absent, its gone-write lands, and a page marks it before the pass's trash.
	counts, status, err := f.svc.passConnection(t.Context(), between, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.True(t, marked, "the mark landed between the gone-write and its trash")
	assert.Zero(t, counts.Gone, "the trash held to the listing was refused: the page named the file")
	assert.Equal(t, 1, counts.Updated, "and the file was written back in the turn")
	a, _, v := f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetPending, a.State, "the row is pending again")
	concept, err := f.repo.GetConcept(t.Context(), bundle.ID, pb)
	require.NoError(t, err, "the concept is live, not in the trash")
	assert.Equal(t, v, concept.Version)
	assert.Contains(t, concept.Content, "The file b.txt", "the live body, not the gone one")
	standing, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	absent, err := f.repo.ConnectionAbsent(t.Context(), c.ID, standing.Listing, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, absent, "the file is not absent: the number clears")
	assert.Zero(t, standing.Listing, "nothing is absent: the number is cleared")
}

// A write-back that does not land — a rule refuses it, here a row the rules refuse as a version met or a lease
// would — leaves the file gone over a live concept, marked with the listing's number: the asset is absent still
// whatever its mark, so the listing stands, and the next pass asks again and writes the file back — the listing is
// whole then. Before, such a row was asked by no listing until one named the file again.
func TestConnectionPassAsksAgainAWriteBackThatDidNotLand(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	f.svc.cfg.ConnectionPage = 1
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
	}
	row := rivalTurns(t, f, c, 2)
	bundle, err := f.repo.BundleByID(t.Context(), row.BundleID)
	require.NoError(t, err)
	_, pb, _ := f.asset(t, c.ID, "id:b")
	// Between the gone-write and its trash a page marks the file, and the row becomes one the rules refuse: the
	// trash is refused as named, and the write-back that follows is skipped.
	mediaType := func(v string) {
		_, err := f.db.ExecContext(t.Context(), `UPDATE assets SET media_type = $1 WHERE connection_id = $2 AND external_id = 'id:b'`, v, c.ID)
		require.NoError(t, err)
	}
	between := &markedBeforeTrash{Store: f.repo, mark: func() {
		standing, err := f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
		landed, err := f.repo.ConnectionSynced(t.Context(), c.ID, standing.Cursor, "c-page", standing.NextPassAt, nil,
			&store.ListingPage{IDs: []string{"id:b"}})
		require.NoError(t, err)
		require.True(t, landed, "the page landed its mark")
		mediaType("not a type")
	}}
	counts, status, err := f.svc.passConnection(t.Context(), between, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	assert.Zero(t, counts.Gone, "the trash held to the listing was refused")
	assert.Zero(t, counts.Updated, "nothing was written back")
	a, _, _ := f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetGone, a.State, "the row stays gone")
	_, err = f.repo.GetConcept(t.Context(), bundle.ID, pb)
	require.NoError(t, err, "the concept is live, not in the trash")
	standing, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, standing.Listing, "the listing stands while the file is not brought back")
	absent, err := f.repo.ConnectionAbsent(t.Context(), c.ID, standing.Listing, 0, 10)
	require.NoError(t, err)
	assert.Len(t, absent, 1, "gone over a live concept, the file is absent still")

	// The rule refuses it no more: the next pass asks again, the file is written back and the listing is whole.
	mediaType("text/plain")
	counts, status, err = f.svc.passConnection(t.Context(), f.repo, standing)
	require.NoError(t, err)
	require.Equal(t, "", status)
	assert.Equal(t, 1, counts.Updated, "the file was written back")
	a, _, _ = f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetPending, a.State, "the row is pending again")
	standing, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Zero(t, standing.Listing, "nothing is absent: the number is cleared")
}

// relistLeavingBBehind lists a and b in two pages, then relists the folder with one page that names a alone: b is
// absent, and its concept is a Task another token holds the lease of, so its gone-write is refused and b is left
// as it stands — the second listing's number stands on the connection. The page of one each makes every absent a
// whole page. The claim is the store's own: the service's claim wants a token the store knows.
func relistLeavingBBehind(t *testing.T, f *connectionFixture, rival *listingRival) (c, row *store.Connection) {
	t.Helper()
	f.svc.cfg.ConnectionPage = 1
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, false), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("b")}, source.WrapListing("c2", false, true), nil
		},
		func() ([]source.Change, string, error) {
			return []source.Change{rivalFile("a")}, source.WrapListing("c9", true, true), nil
		},
	}
	row = c
	for range 2 {
		_, status, err := f.svc.passConnection(t.Context(), f.repo, row)
		require.NoError(t, err)
		require.Equal(t, "", status)
		row, err = f.repo.GetConnection(t.Context(), c.ID)
		require.NoError(t, err)
	}
	_, pb, _ := f.asset(t, c.ID, "id:b")
	_, _, err = f.svc.PutConcept(t.Context(), f.tok, f.slug, pb, "---\ntype: Task\ntitle: b\nstatus: open\n---\nwork\n")
	require.NoError(t, err)
	concept, err := f.repo.GetConcept(t.Context(), c.BundleID, pb)
	require.NoError(t, err)
	_, ok, err := f.repo.ClaimTaskRowBy(t.Context(), concept.ID, "another-token", store.Claimant{Holder: "another", Session: "session-1"}, time.Hour)
	require.NoError(t, err)
	require.True(t, ok, "the task is claimed by another token")

	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.Equal(t, 0, counts.Gone, "the absent is refused: nothing is gone")
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	require.Equal(t, 2, row.Listing, "the second listing's number stands while one is absent")
	return c, row
}

// An absent asset whose gone-write a rule refuses — a Task another token holds the lease of — is left as it
// stands and counted, and the pass goes on: full is said of the assets TAKEN, so a page of refused alone does not
// end the turn: the provider is asked, and the refused is asked again next pass.
func TestConnectionPassGoesOnPastAnAbsentARefusalKeeps(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	c, row := relistLeavingBBehind(t, f, rival)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) { return nil, "log-1", nil },
	}
	rival.seen = 0

	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{}, counts)
	assert.Equal(t, 1, rival.seen, "the provider is asked: a page of refused is not a full page")
	b, _, _ := f.asset(t, c.ID, "id:b")
	assert.Equal(t, store.AssetPending, b.State, "the refused absent is left as it stands")
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, row.Listing, "the number stands while one is absent")
	assert.Equal(t, "log-1", row.Cursor, "the turn went on to the provider's page and kept its cursor")
}

// A file the change log makes while a listing's number stands is marked with the number, as a listing's page
// marks its files: the turn after does not take it for absent.
func TestConnectionPassMarksAChangePagesFilesWhileTheNumberStands(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	c, row := relistLeavingBBehind(t, f, rival)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) { return []source.Change{rivalFile("c")}, "log-2", nil },
		func() ([]source.Change, string, error) { return nil, "log-3", nil },
	}
	rival.seen = 0

	counts, status, err := f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	require.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Changes: 1, Created: 1}, counts)
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)

	counts, status, err = f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{}, counts, "only the refused absent is asked: the new file is in the folder")
	made, _, _ := f.asset(t, c.ID, "id:c")
	assert.Equal(t, store.AssetPending, made.State, "a file the change log made while the number stood is not absent")
}

// A relist of more than one page carries its fact on the row of the pass that begins it, written changed or not;
// the row that ends the listing is the reconcile's, with its counts, and says relisted where the relist is one
// page. The row says relisted beside the connection's id and its counts — identifiers and numbers alone. The first
// pass's row says nothing of it: a folder listed for the first time is no relist.
func TestConnectionPassWritesRelistedOnTheRowThatBeginsARelist(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){
		func() ([]source.Change, string, error) {
			return []source.Change{{ExternalID: "id:a", Name: "a.txt", MediaType: "text/plain", Size: 3, Hash: "h1"}}, source.WrapListing("c0", true, true), nil
		},
		func() ([]source.Change, string, error) { return nil, source.WrapListing("c1", true, false), nil },
		func() ([]source.Change, string, error) { return nil, source.WrapListing("c2", false, true), nil },
		func() ([]source.Change, string, error) { return nil, source.WrapListing("c3", true, false), nil },
		func() ([]source.Change, string, error) { return nil, source.WrapListing("c4", false, true), nil },
	}
	syncRows := func() []map[string]any {
		t.Helper()
		entries, err := f.repo.AuditAfter(t.Context(), 0, 20)
		require.NoError(t, err)
		out := []map[string]any{}
		for _, e := range entries {
			if e.Action != store.ActionConnectionSync {
				continue
			}
			detail := map[string]any{}
			require.NoError(t, json.Unmarshal(e.Detail, &detail), "the row's detail is a JSON object")
			out = append(out, detail)
		}
		return out
	}
	turn := func(c *store.Connection) (ConnectionCounts, string) {
		t.Helper()
		counts, status, err := f.svc.passConnection(t.Context(), f.repo, c)
		require.NoError(t, err)
		return counts, status
	}

	// The first pass: the folder listed on one page, one file made.
	counts, status := turn(c)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Changes: 1, Created: 1}, counts)
	rows := syncRows()
	require.Len(t, rows, 1, "the first pass's row")
	assert.NotContains(t, rows[0], "relisted", "a folder listed for the first time is no relist")

	// The provider no longer knows the cursor: the relist's first page, changed nothing, writes its row.
	row, err := f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)
	counts, status = turn(row)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{}, counts, "the page changed nothing")
	rows = syncRows()
	require.Len(t, rows, 2, "the pass that begins the relist writes its row, changed or not")
	assert.Equal(t, true, rows[1]["relisted"], "and the row says so: %v", rows[1])
	assert.Equal(t, float64(c.ID), rows[1]["connection"])
	assert.Equal(t, float64(0), rows[1]["gone"])

	// The relist's last page names nothing: the file is absent, gone — the reconcile's row, with the count; the
	// fact of the relist is carried by the row that began it.
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)
	counts, status = turn(row)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Gone: 1}, counts, "the file the relist did not name is gone")
	rows = syncRows()
	require.Len(t, rows, 3, "the pass that ends the relist writes the reconcile's row")
	assert.Equal(t, float64(1), rows[2]["gone"])
	assert.NotContains(t, rows[2], "relisted", "a relist of more than one page is said by the row that began it")
	a, _, _ := f.asset(t, c.ID, "id:a")
	assert.Equal(t, store.AssetGone, a.State)

	// A second relist over a folder with nothing left: its first page writes its row changed or not; its last
	// page — nothing absent, nothing changed — writes none.
	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)
	counts, status = turn(row)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{}, counts, "the page changed nothing")
	rows = syncRows()
	require.Len(t, rows, 4, "the pass that begins a relist writes its row, changed or not")
	assert.Equal(t, true, rows[3]["relisted"], "and the row says so: %v", rows[3])
	assert.Equal(t, float64(c.ID), rows[3]["connection"])
	assert.Equal(t, float64(0), rows[3]["gone"])

	row, err = f.repo.GetConnection(t.Context(), c.ID)
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)
	counts, status = turn(row)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{}, counts)
	assert.Len(t, syncRows(), 4, "the pass that ends the relist writes no row of its own")
}

// A connection dropped and made again under the same title lists the same files: the concept's body is its own, so
// the write changes nothing — and the row, which the drop left with no connection, is taken by the new one in that
// write. Found by its external id from then on, marked by the page that lands after, and asked as absent by no
// listing; where before it was nobody's — found by no connection, marked by no page, written "created" at every pass.
func TestConnectionPassTakesTheFilesOfADroppedConnectionMadeAgainUnderItsTitle(t *testing.T) {
	f := newConnectionFixture(t)
	rival := &listingRival{}
	reg := &source.Registry{}
	reg.Register("rival", func(source.Options, json.RawMessage) (source.Source, error) { return rival, nil })
	f.svc.SetSources(reg)
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	page := func() ([]source.Change, string, error) {
		return []source.Change{rivalFile("a")}, source.WrapListing("c1", true, true), nil
	}
	log := func() ([]source.Change, string, error) { return []source.Change{}, "c9", nil }
	rival.pages = []func() ([]source.Change, string, error){page}
	counts, status, err := f.svc.passConnection(t.Context(), f.repo, c)
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.Equal(t, 1, counts.Created)
	require.NoError(t, f.svc.DeleteConnection(t.Context(), f.tok, f.slug, c.ID))

	again, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug, &ConnectionInput{Provider: "rival", Title: "r", Root: "x", MaxMB: 1, Secret: json.RawMessage(`{}`)})
	require.NoError(t, err)
	rival.pages = []func() ([]source.Change, string, error){page, page, log} // the rival's pages are taken in turn: the second listing is the next one
	counts, status, err = f.svc.passConnection(t.Context(), f.repo, again)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{Changes: 1, Created: 1}, counts, "the file was nobody's: the pass writes it as created, once")
	a, _, version := f.asset(t, again.ID, "id:a")
	require.NotNil(t, a.ConnectionID)
	assert.Equal(t, again.ID, *a.ConnectionID, "the row is the new connection's")
	assert.Equal(t, store.AssetPending, a.State)
	assert.Equal(t, 1, version, "the concept was not written again")
	row, err := f.repo.GetConnection(t.Context(), again.ID)
	require.NoError(t, err)
	f.now = row.NextPassAt.Add(time.Second)

	// The page's marks landed after the write took the row: the listing names the file, and nothing is absent.
	counts, status, err = f.svc.passConnection(t.Context(), f.repo, row)
	require.NoError(t, err)
	assert.Equal(t, "", status)
	assert.Equal(t, ConnectionCounts{}, counts)
	a, _, _ = f.asset(t, again.ID, "id:a")
	assert.Equal(t, store.AssetPending, a.State, "a file the listing named is not taken for absent")
	row, _ = f.repo.GetConnection(t.Context(), again.ID)
	assert.Zero(t, row.Listing, "nothing is absent: the number is cleared")
}

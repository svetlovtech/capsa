package gdrive

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/gdrive/gdrivetest"
)

// The Source is pinned on the fake of the provider's API: the shape of what it asks and of what it answers.
// No account, no credential: the fake's stand-ins are words.

const secret = `{"client_id":"id-1.apps","client_secret":"s-1","refresh_token":"rt-1"}`

func newSource(t *testing.T, f *gdrivetest.Fake, o source.Options) source.Source {
	t.Helper()
	if o.Client == nil {
		o.Client = gdrivetest.Client(f)
	}
	if o.Root == "" {
		o.Root = "root-folder"
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = 1 << 20
	}
	s, err := Build(o, json.RawMessage(secret))
	require.NoError(t, err)
	return s
}

func inRoot(id, name, mt, size, md5 string) gdrivetest.File {
	return gdrivetest.File{ID: id, Name: name, MimeType: mt, Size: size, MD5: md5, Modified: "2026-12-20T10:00:00Z",
		Parents: []string{"root-folder"}, Link: "https://drive.google.com/file/d/" + id}
}

func TestBuildRefusesBeforeAnyRequest(t *testing.T) {
	f := gdrivetest.New("s")
	defer f.Close()
	o := source.Options{Root: "folder-1", MaxBytes: 10, Client: gdrivetest.Client(f)}
	for name, sec := range map[string]string{
		"not JSON":            `{`,
		"no id":               `{"client_secret":"s","refresh_token":"r"}`,
		"no secret":           `{"client_id":"i","refresh_token":"r"}`,
		"no refresh token":    `{"client_id":"i","client_secret":"s"}`,
		"the token's shape":   `{"access_token":"a"}`,
		"the wrong key names": `{"clientID":"i","clientSecret":"s","refreshToken":"r"}`,
	} {
		_, err := Build(o, json.RawMessage(sec))
		assert.ErrorIs(t, err, source.ErrInvalidSecret, name)
	}
	for name, root := range map[string]string{"empty": "", "a quote": "a'b", "root": "root", "a space": "a b", "long": strings.Repeat("a", 1025)} {
		_, err := Build(source.Options{Root: root, MaxBytes: 10}, json.RawMessage(secret))
		assert.ErrorIs(t, err, source.ErrInvalidOptions, name)
	}
	_, err := Build(source.Options{Root: "folder-1", MaxBytes: -1}, json.RawMessage(secret))
	assert.ErrorIs(t, err, source.ErrInvalidOptions)
	_, err = Build(source.Options{Root: "folder-1", MaxBytes: 1, MimeTypes: []string{"text/plain", ""}}, json.RawMessage(secret))
	assert.ErrorIs(t, err, source.ErrInvalidOptions)
	assert.Empty(t, f.Calls(), "nothing was asked of the provider")
}

func TestTheClientTalksToTheProvidersHostsAlone(t *testing.T) {
	f := gdrivetest.New("s")
	defer f.Close()
	c := gdrivetest.Client(f)
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:1/drive/v3/files", http.NoBody)
	require.NoError(t, err)
	_, err = c.Transport.RoundTrip(req) //nolint:bodyclose // refused before the network: no answer, no body
	assert.ErrorIs(t, err, gdrivetest.ErrForeignHost)
}

func TestChangesFirstPassListsTheFolderThenKeepsTheStartToken(t *testing.T) {
	f := gdrivetest.New("start-1")
	defer f.Close()
	f.SetList(map[string]gdrivetest.ListPage{
		"": {Files: []gdrivetest.File{
			inRoot("f1", "notes.txt", "text/plain", "12", "aa"),
			inRoot("f2", "a Google document", "application/vnd.google-apps.document", "", ""),
			inRoot("f3", "raw.bin", "application/octet-stream", "1024", "bb"),
			inRoot("f4", "an image", "image/png", "10", "cc"),
			inRoot("f7", "too-big.bin", "application/octet-stream", "2097152", "ee"),
			{ID: "f5", Name: "elsewhere.txt", MimeType: "text/plain", Size: "3", Parents: []string{"other-folder"}},
		}, Next: "list-2"},
		"list-2": {Files: []gdrivetest.File{inRoot("f6", "second.txt", "text/plain", "4", "dd")}},
	})
	s := newSource(t, f, source.Options{MimeTypes: []string{"text/*", "application/octet-stream"}})

	changes, cur, err := s.Changes(context.Background(), "", 100)
	require.NoError(t, err)
	require.Len(t, changes, 2)
	assert.Equal(t, "f1", changes[0].ExternalID)
	assert.Equal(t, source.Change{ExternalID: "f1", Name: "notes.txt", Path: "notes.txt", MediaType: "text/plain", Size: 12,
		Hash: "aa", ModifiedAt: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), Link: "https://drive.google.com/file/d/f1"}, changes[0])
	assert.Equal(t, "f3", changes[1].ExternalID, "the provider's own format, a filtered type and an over-bound size are no change")
	inner, _, last, ok := source.UnwrapListing(cur)
	require.True(t, ok, "the listing's cursor is in the envelope")
	assert.False(t, last, "the listing goes on")
	var c cursor
	require.NoError(t, json.Unmarshal([]byte(inner), &c))
	assert.Equal(t, cursor{K: kList, S: "start-1", P: "list-2"}, c)

	changes, cur, err = s.Changes(context.Background(), cur, 100)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, "f6", changes[0].ExternalID)
	inner, _, last, ok = source.UnwrapListing(cur)
	require.True(t, ok)
	assert.True(t, last, "the listing ended with this page")
	assert.Equal(t, encode(cursor{K: kChg, P: "start-1"}), inner, "the change log behind the start token")
	// The cursor handed back is the change log's: the page's own token, not the listing's again.
	f.SetPages(map[string]gdrivetest.Page{"start-1": {NewStart: "start-2"}})
	changes, cur, err = s.Changes(context.Background(), cur, 100)
	require.NoError(t, err)
	assert.Empty(t, changes)
	assert.Equal(t, encode(cursor{K: kChg, P: "start-2"}), cur, "the change log's page answers the source's own cursor")
	assert.Contains(t, f.Calls()[len(f.Calls())-1], "pageToken=start-1", "an ended listing's cursor is the change log's")

	calls := f.Calls()
	require.Len(t, calls, 5)
	assert.Equal(t, "POST /token client_id=id-1.apps client_secret grant_type=refresh_token refresh_token", calls[0],
		"the refresh grant; the keys of a credential without their values")
	assert.Equal(t, "GET /drive/v3/changes/startPageToken", calls[1])
	assert.Contains(t, calls[2], "GET /drive/v3/files?")
	assert.Contains(t, calls[2], "q=%27root-folder%27+in+parents+and+trashed+%3D+false")
	assert.Contains(t, calls[2], "pageSize=100")
	assert.Contains(t, calls[2], "fields=files%28id%2Cname%2CmimeType%2Csize%2Cmd5Checksum%2CmodifiedTime%2Cparents%2Ctrashed%2CwebViewLink%29%2CnextPageToken")
	assert.Contains(t, calls[3], "pageToken=list-2")
	assert.Equal(t, 1, f.TokenCalls(), "one exchange for the four requests")
	assert.Zero(t, f.BadAuth())
}

// A bare listing cursor — a first pass in progress before the envelope was — is answered bare, as it was followed
// before; the envelope is answered to a cursor that came in one, or to none. A bare cursor taken for the
// envelope's would mark the pages applied before it as absent.
func TestChangesAnswersABareListingCursorBare(t *testing.T) {
	f := gdrivetest.New("start-1")
	defer f.Close()
	f.SetList(map[string]gdrivetest.ListPage{
		"list-2": {Files: []gdrivetest.File{inRoot("f6", "second.txt", "text/plain", "4", "dd")}},
	})
	s := newSource(t, f, source.Options{MimeTypes: []string{"text/*"}})
	bare := encode(cursor{K: kList, S: "start-1", P: "list-2"})
	last := encode(cursor{K: kChg, P: "start-1"})

	_, cur, err := s.Changes(context.Background(), bare, 100)
	require.NoError(t, err)
	_, _, _, enveloped := source.UnwrapListing(cur)
	assert.False(t, enveloped, "a bare cursor is answered bare: %q", cur)
	assert.Equal(t, last, cur, "the last page's cursor is the change log's")

	_, cur, err = s.Changes(context.Background(), source.WrapListing(bare, false, false), 100)
	require.NoError(t, err)
	inner, _, isLast, enveloped := source.UnwrapListing(cur)
	assert.True(t, enveloped, "the envelope is answered to a cursor that came in one: %q", cur)
	assert.True(t, isLast)
	assert.Equal(t, last, inner)
}

func TestChangesWalksTheChangeLog(t *testing.T) {
	f := gdrivetest.New("start-1")
	defer f.Close()
	f.SetPages(map[string]gdrivetest.Page{
		"p1": {Changes: []gdrivetest.Entry{
			{FileID: "f1", File: &[]gdrivetest.File{inRoot("f1", "notes.txt", "text/plain", "12", "aa")}[0], ChangeType: "file"},
			{FileID: "f2", File: &[]gdrivetest.File{{ID: "f2", Name: "trashed.txt", MimeType: "text/plain", Size: "1", MD5: "bb",
				Parents: []string{"root-folder"}, Trashed: true}}[0], ChangeType: "file"},
		}, Next: "p2"},
		"p2": {Changes: []gdrivetest.Entry{
			{FileID: "f3", Removed: true, ChangeType: "file"},
			{FileID: "f4", File: &[]gdrivetest.File{{ID: "f4", Name: "moved.txt", MimeType: "text/plain", Size: "2",
				Parents: []string{"other-folder"}}}[0], ChangeType: "file"},
			{FileID: "f5", File: &[]gdrivetest.File{inRoot("f5", "an image", "image/png", "10", "cc")}[0], ChangeType: "file"},
		}, NewStart: "new-1"},
	})
	s := newSource(t, f, source.Options{})

	changes, cur, err := s.Changes(context.Background(), encode(cursor{K: kChg, P: "p1"}), 2)
	require.NoError(t, err)
	require.Len(t, changes, 2)
	assert.Equal(t, "f1", changes[0].ExternalID)
	assert.False(t, changes[0].Deleted)
	assert.Equal(t, source.Change{ExternalID: "f2", Deleted: true}, changes[1], "trashed: gone, and nothing else of it")
	assert.Equal(t, encode(cursor{K: kChg, P: "p2"}), cur)
	assert.Contains(t, f.Calls()[1], "GET /drive/v3/changes?fields=nextPageToken%2CnewStartPageToken%2Cchanges%28fileId%2Cremoved%2Cfile%28"+
		"id%2Cname%2CmimeType%2Csize%2Cmd5Checksum%2CmodifiedTime%2Cparents%2Ctrashed%2CwebViewLink%29%29&includeRemoved=true&pageSize=2&pageToken=p1&restrictToMyDrive=true")

	changes, cur, err = s.Changes(context.Background(), cur, 2)
	require.NoError(t, err)
	require.Len(t, changes, 3)
	assert.Equal(t, source.Change{ExternalID: "f3", Deleted: true}, changes[0], "removed: no file in the page")
	assert.Equal(t, source.Change{ExternalID: "f4", Deleted: true}, changes[1], "out of the folder")
	assert.Equal(t, "f5", changes[2].ExternalID)
	assert.Equal(t, encode(cursor{K: kChg, P: "new-1"}), cur, "the last page's newStartPageToken is kept")
}

func TestChangesRefusedAndCredentialRefused(t *testing.T) {
	f := gdrivetest.New("start-1")
	defer f.Close()
	f.SetPages(map[string]gdrivetest.Page{"p1": {Changes: []gdrivetest.Entry{}, Status: 503}})
	s := newSource(t, f, source.Options{})
	_, cur, err := s.Changes(context.Background(), encode(cursor{K: kChg, P: "p1"}), 10)
	assert.ErrorIs(t, err, source.ErrRefused)
	assert.Empty(t, cur)
	assert.Contains(t, err.Error(), "503")
	assert.NotContains(t, err.Error(), "fake refused", "the body never reaches the error")

	f.Refuse(0, 401)
	_, _, err = s.Changes(context.Background(), encode(cursor{K: kChg, P: "p1"}), 10)
	assert.ErrorIs(t, err, source.ErrCredential)
	assert.Equal(t, 2, f.TokenCalls(), "the first refusal renewed the token once; the second is the credential's")

	_, _, err = s.Changes(context.Background(), "not a cursor", 10)
	assert.Error(t, err)
	assert.NotErrorIs(t, err, source.ErrRefused)
}

func TestChangesRenewsARunOutTokenOnce(t *testing.T) {
	f := gdrivetest.New("start-1")
	defer f.Close()
	f.SetPages(map[string]gdrivetest.Page{"p1": {Changes: []gdrivetest.Entry{}, NewStart: "n"}})
	s := newSource(t, f, source.Options{})
	_, _, err := s.Changes(context.Background(), encode(cursor{K: kChg, P: "p1"}), 10)
	require.NoError(t, err)
	// The token in memory is not the provider's any more: the first answer is 401, the exchange makes another.
	f.SetToken("at-2")
	_, _, err = s.Changes(context.Background(), encode(cursor{K: kChg, P: "p1"}), 10)
	require.NoError(t, err)
	assert.Equal(t, 2, f.TokenCalls())
}

func TestTheTokenEndpointsRefusalIsTheCredentials(t *testing.T) {
	f := gdrivetest.New("start-1")
	defer f.Close()
	f.Refuse(http.StatusBadRequest, 0)
	s := newSource(t, f, source.Options{})
	_, _, err := s.Changes(context.Background(), encode(cursor{K: kChg, P: "p1"}), 10)
	assert.ErrorIs(t, err, source.ErrCredential)
	assert.ErrorContains(t, err, "400")
	f.Refuse(http.StatusServiceUnavailable, 0)
	_, _, err = s.Changes(context.Background(), encode(cursor{K: kChg, P: "p1"}), 10)
	assert.ErrorIs(t, err, source.ErrRefused)
}

func TestFetchAnswersTheMediaWithTheFacts(t *testing.T) {
	f := gdrivetest.New("start-1")
	defer f.Close()
	notes := inRoot("f1", "notes.txt", "text/plain", "12", "aa")
	f.SetFiles(map[string]gdrivetest.File{
		"f1":      notes,
		"f2":      inRoot("f2", "big.bin", "application/octet-stream", "2097152", "bb"),
		"f3":      {ID: "f3", Name: "moved.txt", MimeType: "text/plain", Size: "2", Parents: []string{"other-folder"}},
		"f4":      inRoot("f4", "a Google document", "application/vnd.google-apps.document", "", ""),
		"no-type": {ID: "no-type", Name: "raw", Size: "1", Parents: []string{"root-folder"}},
	}, map[string][]byte{"f1": []byte("hello, drive"), "no-type": []byte("x")})
	s := newSource(t, f, source.Options{MaxBytes: 1 << 20})

	rc, facts, err := s.Fetch(context.Background(), source.Ref{Root: "root-folder", ExternalID: "f1"})
	require.NoError(t, err)
	b, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, "hello, drive", string(b))
	assert.Equal(t, source.Facts{Name: "notes.txt", MediaType: "text/plain", Size: 12,
		ModifiedAt: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), Link: "https://drive.google.com/file/d/f1"}, facts)
	calls := f.Calls()
	require.Len(t, calls, 3)
	assert.Contains(t, calls[1], "GET /drive/v3/files/f1?fields=")
	assert.Equal(t, "GET /drive/v3/files/f1?alt=media", calls[2])

	rc, facts, err = s.Fetch(context.Background(), source.Ref{ExternalID: "no-type"})
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, "application/octet-stream", facts.MediaType, "a file the provider types not is the stream's")

	for id, want := range map[string]error{"f2": source.ErrTooLarge, "f3": source.ErrUnknownFile, "f4": source.ErrUnknownFile,
		"no-such": source.ErrUnknownFile, "a'b": source.ErrUnknownFile} {
		_, _, err := s.Fetch(context.Background(), source.Ref{ExternalID: id})
		assert.ErrorIs(t, err, want, id)
	}

	f.Refuse(0, 503)
	_, _, err = s.Fetch(context.Background(), source.Ref{ExternalID: "f1"})
	assert.ErrorIs(t, err, source.ErrRefused)
}

func TestFetchTakesTheConnectionsTypes(t *testing.T) {
	f := gdrivetest.New("start-1")
	defer f.Close()
	f.SetFiles(map[string]gdrivetest.File{"f1": inRoot("f1", "notes.txt", "text/plain", "12", "aa")},
		map[string][]byte{"f1": []byte("hello")})
	s := newSource(t, f, source.Options{MimeTypes: []string{"image/*"}})
	_, _, err := s.Fetch(context.Background(), source.Ref{ExternalID: "f1"})
	assert.ErrorIs(t, err, source.ErrUnknownFile)
}

// TestAFailedExchangeKeepsItsCauseAndNamesItsClass pins the three ways a page does not come, over the fake's
// server: the connection stopped mid-request, a route that holds the request until the client gives up, and
// a 403. Each is the pass's refusal — source.ErrRefused, the backoff — and each keeps its own cause for
// errors.Is; the text names what happened and carries no address: the client's error, where it is kept, has
// the address whole.
func TestAFailedExchangeKeepsItsCauseAndNamesItsClass(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(f *gdrivetest.Fake)
		cause error
		class source.Class
		text  string
	}{
		{"stopped mid-request", func(f *gdrivetest.Fake) { f.Manner(gdrivetest.Drops) }, io.EOF,
			source.ClassUnreachable, "capsa: the source did not answer"},
		{"timing out", func(f *gdrivetest.Fake) { f.Manner(gdrivetest.Stalls) }, context.DeadlineExceeded,
			source.ClassTimeout, "capsa: the source did not answer in time"},
		{"answering 403", func(f *gdrivetest.Fake) { f.Refuse(0, http.StatusForbidden) }, source.ErrRefused,
			source.ClassRefused, "the provider answered 403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := gdrivetest.New("start-1")
			defer f.Close()
			f.SetList(map[string]gdrivetest.ListPage{"": {}})
			s := newSource(t, f, source.Options{})
			tc.set(f)
			_, _, err := s.Changes(t.Context(), "", 10)
			require.Error(t, err)
			assert.ErrorIs(t, err, source.ErrRefused, "a page that did not come is the pass's refusal: the backoff")
			assert.NotErrorIs(t, err, source.ErrCredential, "and never the credential's refusal")
			assert.ErrorIs(t, err, tc.cause, "the cause travels: errors.Is reads it")
			assert.Equal(t, tc.class, source.ClassOf(err), "three failures, three classes")
			assert.Equal(t, tc.text, err.Error(), "the text names what happened")
			assert.NotContains(t, err.Error(), f.URL, "the transport's error — an address in it — is not the text")
			assert.NotContains(t, err.Error(), "?", "no query of an address in the text")
		})
	}
	// A status is classed by its code: the credential's, a refusal, a server's error.
	f := gdrivetest.New("start-1")
	defer f.Close()
	f.SetList(map[string]gdrivetest.ListPage{"": {}})
	s := newSource(t, f, source.Options{})
	for status, class := range map[int]source.Class{http.StatusForbidden: source.ClassRefused,
		http.StatusTooManyRequests: source.ClassRefused, http.StatusServiceUnavailable: source.ClassOther,
		http.StatusUnauthorized: source.ClassUnauthorized} {
		f.Refuse(0, status)
		_, _, err := s.Changes(t.Context(), encode(cursor{K: kChg, P: "p1"}), 10)
		assert.Equal(t, class, source.ClassOf(err), "the status %d", status)
	}
}

// TestARequestToAProviderThatIsDownKeepsTheCause: the fake's server is gone before the request, and the
// transport refuses the connection. The error is the pass's refusal, keeps the transport's error for errors.Is,
// and says the class and the door asked — the token endpoint; the transport's own text, an address in it, is
// not the error's.
func TestARequestToAProviderThatIsDownKeepsTheCause(t *testing.T) {
	f := gdrivetest.New("start-1")
	s := newSource(t, f, source.Options{})
	f.Close()
	_, _, err := s.Changes(t.Context(), encode(cursor{K: kChg, P: "p1"}), 10)
	assert.ErrorIs(t, err, source.ErrRefused)
	assert.ErrorIs(t, err, syscall.ECONNREFUSED, "the transport's error is kept for errors.Is")
	assert.Equal(t, "capsa: the source did not answer: the token endpoint", err.Error(),
		"the transport's error — an address in it — is not the text")
	assert.Equal(t, source.ClassUnreachable, source.ClassOf(err))
}

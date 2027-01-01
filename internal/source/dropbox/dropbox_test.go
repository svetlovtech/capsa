package dropbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/dropbox/dropboxtest"
)

const secret = `{"client_id":"app-1","client_secret":"s-1","refresh_token":"r-1"}`

func newSource(t *testing.T, f *dropboxtest.Fake, o source.Options) source.Source {
	t.Helper()
	if o.Client == nil {
		o.Client = dropboxtest.Client(f)
	}
	if o.Root == "" {
		o.Root = "/notes"
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = 1 << 20
	}
	s, err := Build(o, []byte(secret))
	require.NoError(t, err)
	return s
}

func TestBuildRefusesBeforeAnyRequest(t *testing.T) {
	f := dropboxtest.New()
	defer f.Close()
	for name, sec := range map[string]string{
		"no id":                `{"client_secret":"s","refresh_token":"r"}`,
		"no secret":            `{"client_id":"i","refresh_token":"r"}`,
		"no refresh token":     `{"client_id":"i","client_secret":"s"}`,
		"the token's shape":    `{"access_token":"a"}`,
		"the wrong key names":  `{"app_key":"i","app_secret":"s","refresh_token":"r"}`,
		"an account not an id": `{"client_id":"i","client_secret":"s","refresh_token":"r","account_id":"a b"}`,
		"not JSON":             `app`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Build(source.Options{Root: "/notes", Client: dropboxtest.Client(f)}, []byte(sec))
			assert.ErrorIs(t, err, source.ErrInvalidSecret)
		})
	}
	for name, o := range map[string]source.Options{
		"a path without the slash":  {Root: "notes"},
		"a path not clean":          {Root: "/notes/"},
		"an id":                     {Root: "id:a4ayc_80"},
		"the root with two slashes": {Root: "//notes"},
		"a negative bound":          {Root: "", MaxBytes: -1},
		"an empty type":             {Root: "", MimeTypes: []string{""}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Build(o, []byte(secret))
			assert.ErrorIs(t, err, source.ErrInvalidOptions)
		})
	}
	// The empty root is the root of the account; an optional account id is read and not asked for.
	_, err := Build(source.Options{Client: dropboxtest.Client(f)}, []byte(`{"client_id":"i","client_secret":"s","refresh_token":"r","account_id":"dbid:1"}`))
	assert.NoError(t, err)
	assert.Empty(t, f.Calls(), "nothing is asked before the first change")
}

func TestChangesFirstPassListsTheFolderAndKeepsTheProvidersCursor(t *testing.T) {
	f := dropboxtest.New()
	defer f.Close()
	f.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:1", "/notes/a.txt", 5, "h-1"),
		dropboxtest.Folder("/notes/sub"),
		dropboxtest.FileMeta("id:2", "/notes/b.txt", 0, ""),
	}, Cursor: "cur-1", HasMore: true})
	s := newSource(t, f, source.Options{})

	changes, cur, err := s.Changes(context.Background(), "", 50)
	require.NoError(t, err)
	inner, _, last, ok := source.UnwrapListing(cur)
	require.True(t, ok, "the listing's cursor is in the envelope")
	assert.False(t, last, "the listing goes on: has_more")
	assert.Equal(t, "cur-1", inner, "the provider's cursor is kept inside the envelope")
	require.Len(t, changes, 2)
	assert.Equal(t, source.Change{ExternalID: "/notes/a.txt", Name: "a.txt", Path: "/notes/a.txt",
		MediaType: "application/octet-stream", Size: 5, Hash: "h-1",
		ModifiedAt: changes[0].ModifiedAt}, changes[0])
	assert.Equal(t, "2026-12-20T10:00:00Z", changes[0].ModifiedAt.UTC().Format(timeLayout))
	assert.Empty(t, changes[1].Hash, "no content hash: the hash is empty")

	calls := f.Calls()
	require.Len(t, calls, 2)
	assert.Equal(t, "POST /oauth2/token client_id=app-1 client_secret grant_type=refresh_token refresh_token", calls[0])
	assert.Equal(t, "POST /2/files/list_folder path=/notes", calls[1], "the folder by its path")
	assert.Equal(t, 1, f.TokenCalls(), "one exchange for the request")
}

func TestChangesContinuesBehindTheCursorAndSeesADeletion(t *testing.T) {
	f := dropboxtest.New()
	defer f.Close()
	f.SetList("/notes", dropboxtest.Page{Cursor: "cur-1"})
	f.SetPages(map[string]dropboxtest.Page{"cur-1": {Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:3", "/notes/c.txt", 3, "h-3"),
		dropboxtest.Deleted("/notes/a.txt"),
	}, Cursor: "cur-2", HasMore: true}})
	s := newSource(t, f, source.Options{})

	changes, cur, err := s.Changes(context.Background(), "cur-1", 50)
	require.NoError(t, err)
	assert.Equal(t, "cur-2", cur)
	require.Len(t, changes, 2)
	assert.Equal(t, "/notes/c.txt", changes[0].ExternalID)
	assert.Equal(t, source.Change{ExternalID: "/notes/a.txt", Name: "a.txt", Path: "/notes/a.txt", Deleted: true}, changes[1],
		"a deletion is told by its path: the provider gives no id for it")
	assert.Contains(t, f.Calls()[1], "POST /2/files/list_folder/continue cursor=cur-1")
}

func TestChangesTakesNotAFileOverTheBoundOrOfATypeFilteredOut(t *testing.T) {
	f := dropboxtest.New()
	defer f.Close()
	no := false
	over := dropboxtest.FileMeta("id:4", "/notes/big.bin", 9, "")
	own := dropboxtest.FileMeta("id:5", "/notes/doc.gdoc", 1, "")
	own.IsDownloadable = &no
	f.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{
		dropboxtest.FileMeta("id:6", "/notes/a.txt", 5, ""),
		over, own,
	}, Cursor: "cur-1"})
	s := newSource(t, f, source.Options{MaxBytes: 8})
	changes, _, err := s.Changes(context.Background(), "", 50)
	require.NoError(t, err)
	require.Len(t, changes, 1, "a file over the bound and one the provider keeps in its own format are no row")
	assert.Equal(t, "/notes/a.txt", changes[0].ExternalID)

	typed := newSource(t, f, source.Options{MimeTypes: []string{"text/plain"}})
	changes, _, err = typed.Changes(context.Background(), "", 50)
	require.NoError(t, err)
	assert.Empty(t, changes, "the provider says no media type: a list of other types takes nothing")

	typed = newSource(t, f, source.Options{MaxBytes: 8, MimeTypes: []string{"application/*"}})
	changes, _, err = typed.Changes(context.Background(), "", 50)
	require.NoError(t, err)
	assert.Len(t, changes, 1)
}

func TestChangesAResetCursorListsTheFolderAgain(t *testing.T) {
	f := dropboxtest.New()
	defer f.Close()
	f.SetList("/notes", dropboxtest.Page{Entries: []dropboxtest.Metadata{dropboxtest.FileMeta("id:1", "/notes/a.txt", 5, "")}, Cursor: "cur-9"})
	f.SetPages(map[string]dropboxtest.Page{"cur-old": {Reset: true}})
	s := newSource(t, f, source.Options{})

	// The cursor is the listing's own, a page that is not its first: the call reads a listing and begins another.
	changes, cur, err := s.Changes(context.Background(), source.WrapListing("cur-old", false, false), 50)
	require.NoError(t, err)
	inner, first, last, ok := source.UnwrapListing(cur)
	require.True(t, ok, "the listing again answers the envelope: the caller sees the page is a listing's")
	assert.True(t, first, "and that it begins a listing: the one asked for is left behind, its marks mean nothing")
	assert.True(t, last, "the listing has one page")
	assert.Equal(t, "cur-9", inner)
	assert.Len(t, changes, 1)
	assert.Contains(t, f.Calls()[1], "cursor=cur-old")
	assert.Contains(t, f.Calls()[2], "POST /2/files/list_folder path=/notes", "the listing starts again")
}

func TestChangesRefusedAndCredentialRefused(t *testing.T) {
	f := dropboxtest.New()
	defer f.Close()
	f.SetList("/notes", dropboxtest.Page{Cursor: "cur-1"})
	s := newSource(t, f, source.Options{})
	f.Refuse(0, http.StatusTooManyRequests)
	_, _, err := s.Changes(context.Background(), "", 50)
	assert.ErrorIs(t, err, source.ErrRefused)
	assert.NotErrorIs(t, err, source.ErrCredential)

	f.Refuse(0, http.StatusServiceUnavailable)
	_, _, err = s.Changes(context.Background(), "", 50)
	assert.ErrorIs(t, err, source.ErrRefused)

	f.Refuse(0, http.StatusUnauthorized)
	_, _, err = s.Changes(context.Background(), "", 50)
	assert.ErrorIs(t, err, source.ErrCredential)
	assert.Equal(t, 2, f.TokenCalls(), "the first refusal dropped the token once; the second is the credential's")
	assert.Equal(t, 0, f.BadAuth(), "every request carried the token: the refusal is the provider's status")

	f.Refuse(http.StatusBadRequest, 0)
	s = newSource(t, f, source.Options{})
	_, _, err = s.Changes(context.Background(), "", 50)
	assert.ErrorIs(t, err, source.ErrCredential)
	assert.NotErrorIs(t, err, source.ErrRefused)
	assert.Equal(t, source.ErrCredential, errors.Unwrap(err), "the status alone is said")
}

func TestFetchAsksTheMetadataThenTheBytes(t *testing.T) {
	f := dropboxtest.New()
	defer f.Close()
	a := dropboxtest.FileMeta("id:1", "/notes/a.txt", 5, "h-1")
	f.SetFiles(map[string]dropboxtest.File{"/notes/a.txt": {Meta: a, Bytes: []byte("hello")},
		"/other/b.txt": {Meta: dropboxtest.FileMeta("id:2", "/other/b.txt", 1, ""), Bytes: []byte("b")}})
	s := newSource(t, f, source.Options{MaxBytes: 8})

	body, facts, err := s.Fetch(context.Background(), source.Ref{ExternalID: "/notes/a.txt"})
	require.NoError(t, err)
	b, err := io.ReadAll(body)
	require.NoError(t, err)
	_ = body.Close()
	assert.Equal(t, "hello", string(b))
	assert.Equal(t, source.Facts{Name: "a.txt", MediaType: "application/octet-stream", Size: 5, ModifiedAt: a2Time()}, facts)
	calls := f.Calls()
	require.Len(t, calls, 3)
	assert.Equal(t, "POST /2/files/get_metadata path=/notes/a.txt", calls[1])
	assert.Equal(t, "POST /2/files/download path=/notes/a.txt", calls[2])

	// Over the bound: said after the metadata, before a byte flows.
	f.SetFiles(map[string]dropboxtest.File{"/notes/a.txt": {Meta: dropboxtest.FileMeta("id:1", "/notes/a.txt", 9, ""), Bytes: nil}})
	_, _, err = s.Fetch(context.Background(), source.Ref{ExternalID: "/notes/a.txt"})
	assert.ErrorIs(t, err, source.ErrTooLarge)
	assert.Len(t, f.Calls(), 4, "the metadata alone was asked")

	// Gone, outside the folder, or not a path: unknown, and nothing is asked for what is not the folder's.
	f.SetFiles(map[string]dropboxtest.File{})
	_, _, err = s.Fetch(context.Background(), source.Ref{ExternalID: "/notes/gone.txt"})
	assert.ErrorIs(t, err, source.ErrUnknownFile)
	n := len(f.Calls())
	for _, p := range []string{"/other/b.txt", "notes/a.txt", "", "id:1", "/notes/sub/a.txt"} {
		_, _, err = s.Fetch(context.Background(), source.Ref{ExternalID: p})
		assert.ErrorIs(t, err, source.ErrUnknownFile, p)
	}
	assert.Len(t, f.Calls(), n, "a path that is not the folder's file is refused before any request")
}

func a2Time() time.Time {
	t, _ := time.Parse(timeLayout, "2026-12-20T10:00:00Z")
	return t
}

func TestFetchRefused(t *testing.T) {
	f := dropboxtest.New()
	defer f.Close()
	f.SetFiles(map[string]dropboxtest.File{"/notes/a.txt": {Meta: dropboxtest.FileMeta("id:1", "/notes/a.txt", 5, ""), Bytes: []byte("hello")}})
	s := newSource(t, f, source.Options{})
	f.Refuse(0, http.StatusServiceUnavailable)
	_, _, err := s.Fetch(context.Background(), source.Ref{ExternalID: "/notes/a.txt"})
	assert.ErrorIs(t, err, source.ErrRefused)
}

// failingTransport is the fake's client under a cause: once one is set, every request fails with it before
// the network — as it does where the provider's host is not reached.
type failingTransport struct {
	base  http.RoundTripper
	cause error
}

func (f *failingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if f.cause != nil {
		return nil, f.cause
	}
	return f.base.RoundTrip(r)
}

// TestAFailedExchangeKeepsItsCauseAndNamesItsClass: the provider's own request fails at the transport, the
// token in memory. The error is the pass's refusal, keeps the cause for errors.Is and says the class — never
// the cause's text, where a client's error carries the address whole.
func TestAFailedExchangeKeepsItsCauseAndNamesItsClass(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		class source.Class
		text  string
	}{
		{"not reached", errors.New("a test's transport: dial tcp 203.0.113.9:443: connect: connection refused"),
			source.ClassUnreachable, "capsa: the source did not answer"},
		{"out of time", fmt.Errorf("a test's transport: %w", context.DeadlineExceeded), source.ClassTimeout,
			"capsa: the source did not answer in time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := dropboxtest.New()
			defer f.Close()
			f.SetList("/notes", dropboxtest.Page{Cursor: "cur-1"})
			tr := &failingTransport{base: dropboxtest.Client(f).Transport}
			s := newSource(t, f, source.Options{Client: &http.Client{Transport: tr}})
			if _, _, err := s.Changes(t.Context(), "", 50); err != nil {
				t.Fatalf("the token's exchange: %v", err)
			}
			tr.cause = tc.cause
			_, _, err := s.Changes(t.Context(), "", 50)
			require.Error(t, err)
			assert.ErrorIs(t, err, source.ErrRefused, "a page that did not come is the pass's refusal: the backoff")
			assert.NotErrorIs(t, err, source.ErrCredential)
			assert.ErrorIs(t, err, tc.cause, "the cause travels: errors.Is reads it")
			assert.Equal(t, tc.class, source.ClassOf(err))
			assert.Equal(t, tc.text, err.Error(), "the text names the class")
			assert.NotContains(t, err.Error(), "203.0.113.9", "the cause's text — an address in it — is not the error's")
		})
	}
	// A status is classed by its code.
	f := dropboxtest.New()
	defer f.Close()
	f.SetList("/notes", dropboxtest.Page{Cursor: "cur-1"})
	s := newSource(t, f, source.Options{})
	for status, class := range map[int]source.Class{http.StatusForbidden: source.ClassRefused,
		http.StatusTooManyRequests: source.ClassRefused, http.StatusServiceUnavailable: source.ClassOther} {
		f.Refuse(0, status)
		_, _, err := s.Changes(t.Context(), "", 50)
		assert.Equal(t, class, source.ClassOf(err), "the status %d", status)
	}
}

// A path outside the folder is refused before anything is read of it: the folder's prefix is asked first. The
// folder's own files alone pass — a file under a folder of it is not the connection's, as at the other provider.
func TestInRootTakesTheFoldersOwnFilesAlone(t *testing.T) {
	for name, in := range map[string]struct {
		root   string
		take   []string
		refuse []string
	}{
		"a folder":           {"/notes", []string{"/notes/a.txt", "/notes/b c.txt"}, []string{"/outside.txt", "/notes.txt", "/notes/sub/a.txt", "/notesx/a.txt", "notes/a.txt"}},
		"the account's root": {"", []string{"/a.txt"}, []string{"a.txt", "/notes/a.txt", "/sub/a.txt"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := &src{root: in.root}
			for _, p := range in.take {
				assert.True(t, s.inRoot(p), p)
			}
			for _, p := range in.refuse {
				assert.False(t, s.inRoot(p), p)
			}
		})
	}
}

// The connection's filter is asked of the metadata before the download: a pending asset whose type the filter
// no longer takes is refused as unknown and nothing is downloaded. An empty filter and application/* take.
func TestFetchAsksTheTypeFilterBeforeTheBytes(t *testing.T) {
	f := dropboxtest.New()
	defer f.Close()
	f.SetFiles(map[string]dropboxtest.File{"/notes/a.txt": {Meta: dropboxtest.FileMeta("id:1", "/notes/a.txt", 5, ""), Bytes: []byte("hello")}})
	s := newSource(t, f, source.Options{MimeTypes: []string{"text/plain"}})
	_, _, err := s.Fetch(context.Background(), source.Ref{ExternalID: "/notes/a.txt"})
	assert.ErrorIs(t, err, source.ErrUnknownFile)
	calls := f.Calls()
	assert.Equal(t, "POST /2/files/get_metadata path=/notes/a.txt", calls[len(calls)-1], "the metadata alone was asked")
	assert.Empty(t, f.APIArgs(), "nothing was downloaded")

	for _, filter := range [][]string{{}, {"application/*"}, {"application/octet-stream", "text/plain"}} {
		s := newSource(t, f, source.Options{MimeTypes: filter})
		body, _, err := s.Fetch(context.Background(), source.Ref{ExternalID: "/notes/a.txt"})
		if assert.NoError(t, err, "%v", filter) {
			_ = body.Close()
		}
	}
	assert.Len(t, f.APIArgs(), 3)
}

// The Dropbox-API-Arg header is ASCII alone, as the provider's page on the encoding of JSON arguments asks:
// é is \u00e9, a character outside the BMP is the two escapes of its surrogate pair, and 0x7F — which
// encoding/json writes raw — is \u007f. Over the wire the fake refuses a header that is not ASCII, as the
// provider does, and answers the bytes for one that is.
func TestFetchSendsTheArgumentHeaderInASCII(t *testing.T) {
	for _, in := range []struct{ name, path, header string }{
		{"a letter with an accent", "/notes/r\u00e9sum\u00e9.txt", `{"path":"/notes/r\u00e9sum\u00e9.txt"}`},
		{"outside the BMP", "/notes/\U0001F600.txt", `{"path":"/notes/\ud83d\ude00.txt"}`},
		{"DEL", "/notes/a\x7fb.txt", `{"path":"/notes/a\u007fb.txt"}`},
	} {
		got, ok := headerArg(pathArg{Path: in.path})
		require.True(t, ok, in.name)
		assert.Equal(t, in.header, got, in.name)
	}

	f := dropboxtest.New()
	defer f.Close()
	for _, p := range []string{"/notes/r\u00e9sum\u00e9.txt", "/notes/\U0001F600.txt"} {
		f.SetFiles(map[string]dropboxtest.File{p: {Meta: dropboxtest.FileMeta("id:1", p, 5, ""), Bytes: []byte("hello")}})
		s := newSource(t, f, source.Options{})
		body, _, err := s.Fetch(context.Background(), source.Ref{ExternalID: p})
		if assert.NoError(t, err, "%q: %v", p, f.Calls()) {
			_ = body.Close()
		}
	}
	assert.Equal(t, []string{`{"path":"/notes/r\u00e9sum\u00e9.txt"}`, `{"path":"/notes/\ud83d\ude00.txt"}`}, f.APIArgs(),
		"the header as it came")
}

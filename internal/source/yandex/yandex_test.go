package yandex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/yandex"
	"github.com/svetlovtech/capsa/internal/source/yandex/yandextest"
)

const fixed = `{"access_token":"at-1"}`

// build stands the source over the fake: the fixed token, the folder /notes.
func build(t *testing.T, f *yandextest.Fake, secret, root string, mimes ...string) source.Source {
	t.Helper()
	src, err := yandex.Build(source.Options{Root: root, MaxBytes: 1 << 20, MimeTypes: mimes, Client: yandextest.Client(f)},
		json.RawMessage(secret))
	require.NoError(t, err)
	return src
}

func listing() []yandextest.Resource {
	return []yandextest.Resource{
		yandextest.Folder("disk:/notes/sub"),
		yandextest.Modified(yandextest.File("disk:/notes/c.txt", 3, "cccccccccccccccccccccccccccccccc"), "2026-12-20T12:00:00+03:00"),
		yandextest.Modified(yandextest.File("disk:/notes/a.txt", 11, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"), "2026-12-20T10:00:00+03:00"),
		yandextest.Modified(yandextest.Mime(yandextest.File("disk:/notes/b.pdf", 5, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"), "application/pdf"),
			"2026-12-20T11:00:00+03:00"),
	}
}

func TestBuildReadsTheSecretAndTheRoot(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	for name, in := range map[string]struct{ secret, root string }{
		"nothing":         {`{}`, ""},
		"not JSON":        {`at-1`, ""},
		"the two mixed":   {`{"access_token":"a","refresh_token":"r","client_id":"c","client_secret":"s"}`, ""},
		"a grant short":   {`{"refresh_token":"r","client_id":"c"}`, ""},
		"a root unclean":  {fixed, "/notes/"},
		"a root relative": {fixed, "notes"},
		"a disk not one":  {fixed, "disk:notes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := yandex.Build(source.Options{Root: in.root, Client: yandextest.Client(f)}, json.RawMessage(in.secret))
			if in.secret == fixed {
				assert.ErrorIs(t, err, source.ErrInvalidOptions)
			} else {
				assert.ErrorIs(t, err, source.ErrInvalidSecret)
			}
		})
	}
	_, err := yandex.Build(source.Options{Root: "/notes", MaxBytes: -1}, json.RawMessage(fixed))
	assert.ErrorIs(t, err, source.ErrInvalidOptions)

	// The three ways of one folder are one root: a.txt is of /notes alone.
	f.SetRoot("disk:/notes")
	for root, requests := range map[string]int{"": 0, "/": 0, "/notes": 1, "disk:/notes": 1} {
		src := build(t, f, fixed, root)
		before := len(f.Calls())
		_, _, err := src.Fetch(t.Context(), source.Ref{ExternalID: "disk:/notes/a.txt"})
		assert.ErrorIs(t, err, source.ErrUnknownFile, root)
		assert.Len(t, f.Calls(), before+requests, root, "outside the folder: refused before any request")
	}

	_, err = yandex.Build(source.Options{Root: "/elsewhere"}, json.RawMessage(`{"client_id":"c","client_secret":"s","refresh_token":"r"}`))
	require.NoError(t, err, "no client: the grant is built, nothing is asked")
}

func TestChangesListsTheFolderAcrossPagesBehindTheCursor(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	f.SetToken("at-1")
	f.SetRoot("disk:/notes", listing()...)
	src := build(t, f, fixed, "/notes")

	// The first pass: n is the page's size and the cap — two of the three files, the oldest first — a listing's
	// first page: the cursor in the envelope, and inside it the second's modified time as it came.
	changes, cursor, err := src.Changes(t.Context(), "", 2)
	require.NoError(t, err)
	require.Len(t, changes, 2)
	assert.Equal(t, "disk:/notes/a.txt", changes[0].ExternalID, "the id is the path")
	assert.Equal(t, "md5:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", changes[0].Hash, "the hash under its scheme")
	assert.Equal(t, "a.txt", changes[0].Name)
	assert.Equal(t, int64(11), changes[0].Size)
	assert.Equal(t, "application/octet-stream", changes[0].MediaType, "a type the provider names not")
	assert.False(t, changes[0].Deleted, "a listing sees no deletion")
	assert.Equal(t, "application/pdf", changes[1].MediaType)
	inner, first, last, ok := source.UnwrapListing(cursor)
	require.True(t, ok, "a first pass's page answers the envelope")
	assert.True(t, first)
	assert.False(t, last, "cut at n: the listing goes on")
	assert.Equal(t, "2026-12-20T11:00:01+03:00", inner, "a second that is over: the cursor is the one after it")
	assert.Contains(t, f.Calls()[0], "limit=2&offset=0&path=disk%3A%2Fnotes&sort=modified")

	// Behind the cursor — the page's own envelope, handed back: the third alone, the listing's last page, and
	// the inner moves past it; the pass keeps the inner alone there.
	changes, cursor, err = src.Changes(t.Context(), cursor, 2)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, "disk:/notes/c.txt", changes[0].ExternalID)
	inner, first, last, ok = source.UnwrapListing(cursor)
	require.True(t, ok)
	assert.False(t, first, "a page behind an envelope continues the listing")
	assert.True(t, last, "the folder's end")
	assert.Equal(t, "2026-12-20T12:00:01+03:00", inner)
	cursor = inner

	// Nothing newer: no change, and the cursor as it came.
	changes, next, err := src.Changes(t.Context(), cursor, 2)
	require.NoError(t, err)
	assert.Empty(t, changes)
	assert.Equal(t, cursor, next)

	// A file modified since: it alone.
	items := listing()
	items[1] = yandextest.Modified(items[1], "2026-12-21T09:00:00+03:00")
	f.SetRoot("disk:/notes", items...)
	changes, next, err = src.Changes(t.Context(), cursor, 2)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, "disk:/notes/c.txt", changes[0].ExternalID)
	assert.Equal(t, "2026-12-21T09:00:01+03:00", next)

	_, _, err = src.Changes(t.Context(), "not-a-time", 2)
	assert.ErrorIs(t, err, source.ErrRefused, "a cursor that is not a modified time")
}

func TestChangesWalksPastWhatTheConnectionTakesNot(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	f.SetRoot("disk:/notes", listing()...)
	src := build(t, f, fixed, "/notes", "application/octet-stream")

	// The pdf is filtered out and the cursor still walks past it: the next pass finds what is newer. One page
	// of ten is the listing's first and last, and the pass keeps the inner alone.
	changes, cursor, err := src.Changes(t.Context(), "", 10)
	require.NoError(t, err)
	require.Len(t, changes, 2, "the octet-stream files alone")
	inner, first, last, ok := source.UnwrapListing(cursor)
	require.True(t, ok)
	assert.True(t, first)
	assert.True(t, last)
	assert.Equal(t, "2026-12-20T12:00:01+03:00", inner, "the newest file walked past, taken or not, its second over")
	cursor = inner

	f.SetRoot("disk:/notes", append(listing(), yandextest.Modified(yandextest.File("disk:/notes/other/x.txt", 1, ""), "2026-12-22T12:00:00+03:00"))...)
	changes, _, err = src.Changes(t.Context(), cursor, 10)
	require.NoError(t, err)
	assert.Empty(t, changes, "a file under a folder is not the connection's")

	over := build(t, f, fixed, "disk:/notes")
	f.SetRoot("disk:/notes", yandextest.Modified(yandextest.File("disk:/notes/big.txt", 2<<20, ""), "2026-12-20T10:00:00+03:00"))
	changes, _, err = over.Changes(t.Context(), "", 10)
	require.NoError(t, err)
	assert.Empty(t, changes, "a file over the bound is no row")
}

func TestFetchAsksTheLinkAndFollowsItOnce(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	f.SetToken("at-1")
	f.SetRoot("disk:/notes", listing()...)
	body := []byte("hello-disks")
	f.SetFiles(map[string][]byte{"disk:/notes/a.txt": body})
	src := build(t, f, fixed, "disk:/notes")

	rc, facts, err := src.Fetch(t.Context(), source.Ref{ExternalID: "disk:/notes/a.txt"})
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, body, got)
	assert.Equal(t, "a.txt", facts.Name)
	assert.Equal(t, int64(11), facts.Size, "the declared size")
	assert.Equal(t, "application/octet-stream", facts.MediaType)
	assert.Equal(t, "2026-12-20T10:00:00+03:00", facts.ModifiedAt.Format("2006-01-02T15:04:05Z07:00"))
	calls := f.Calls()
	require.Len(t, calls, 3)
	assert.Contains(t, calls[0], "fields=name%2Cpath%2Ctype%2Cmime_type")
	assert.Contains(t, calls[1], "/v1/disk/resources/download?fields=href%2Cmethod%2Ctemplated")
	assert.Equal(t, "GET /dl/disk:/notes/a.txt @api", calls[2], "the link asked once")

	for name, ref := range map[string]source.Ref{
		"gone":           {ExternalID: "disk:/notes/none.txt"},
		"outside":        {ExternalID: "disk:/elsewhere/a.txt"},
		"under a folder": {ExternalID: "disk:/notes/sub/a.txt"},
		"no disk":        {ExternalID: "/notes/a.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := src.Fetch(t.Context(), ref)
			assert.ErrorIs(t, err, source.ErrUnknownFile)
		})
	}
	_, _, err = src.Fetch(t.Context(), source.Ref{ExternalID: "disk:/notes/b.pdf"})
	assert.ErrorIs(t, err, source.ErrUnknownFile, "a file with no bytes has no link: the provider's 404")

	pdf := build(t, f, fixed, "disk:/notes", "application/pdf")
	_, _, err = pdf.Fetch(t.Context(), source.Ref{ExternalID: "disk:/notes/a.txt"})
	assert.ErrorIs(t, err, source.ErrUnknownFile, "a type the connection takes not")

	small := source.Options{Root: "/notes", MaxBytes: 2, Client: yandextest.Client(f)}
	tiny, err := yandex.Build(small, json.RawMessage(fixed))
	require.NoError(t, err)
	_, _, err = tiny.Fetch(t.Context(), source.Ref{ExternalID: "disk:/notes/a.txt"})
	assert.ErrorIs(t, err, source.ErrTooLarge, "before a byte flows")

	// A length that is not the declared size: refused whole, and nothing flows.
	f.SetRoot("disk:/notes", yandextest.Modified(yandextest.File("disk:/notes/a.txt", 3, ""), "2026-12-20T10:00:00+03:00"))
	_, _, err = src.Fetch(t.Context(), source.Ref{ExternalID: "disk:/notes/a.txt"})
	assert.ErrorIs(t, err, source.ErrRefused)
}

// A cut at n never splits a second: three files in one second and n = 2 — the pass answers the third too,
// for the next pass asks that second again and would be cut at the same two.
func TestChangesAnswersASecondWholeAtTheCut(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	items := []yandextest.Resource{
		yandextest.Modified(yandextest.File("disk:/notes/x.txt", 1, strings.Repeat("a", 32)), "2026-12-20T12:00:00+03:00"),
		yandextest.Modified(yandextest.File("disk:/notes/y.txt", 2, strings.Repeat("b", 32)), "2026-12-20T12:00:00+03:00"),
		yandextest.Modified(yandextest.File("disk:/notes/z.txt", 3, strings.Repeat("c", 32)), "2026-12-20T12:00:00+03:00"),
		yandextest.Modified(yandextest.File("disk:/notes/later.txt", 4, strings.Repeat("d", 32)), "2026-12-20T12:00:01+03:00"),
	}
	f.SetRoot("disk:/notes", items...)
	src := build(t, f, fixed, "/notes")

	changes, cursor, err := src.Changes(t.Context(), "", 2)
	require.NoError(t, err)
	require.Len(t, changes, 3)
	assert.Equal(t, "disk:/notes/z.txt", changes[2].ExternalID)
	inner, first, last, ok := source.UnwrapListing(cursor)
	require.True(t, ok)
	assert.True(t, first)
	assert.False(t, last, "a cut page is never the listing's last")
	assert.Equal(t, "2026-12-20T12:00:01+03:00", inner, "the second after the cut's, which is over")

	// The next pass, the cut page's envelope handed back: what is later alone — the second of three does not
	// hold the cursor for good — and the listing ends there.
	changes, cursor, err = src.Changes(t.Context(), cursor, 2)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, "disk:/notes/later.txt", changes[0].ExternalID)
	inner, _, last, ok = source.UnwrapListing(cursor)
	require.True(t, ok)
	assert.True(t, last)
	assert.Equal(t, "2026-12-20T12:00:02+03:00", inner)

	// A second not over yet is asked again: the file lands now, and is answered twice, harmless by the hash.
	now := time.Now().UTC().Truncate(time.Second).Add(time.Hour).Format(time.RFC3339)
	f.SetRoot("disk:/notes", yandextest.Modified(yandextest.File("disk:/notes/fresh.txt", 5, strings.Repeat("e", 32)), now))
	changes, cursor, err = src.Changes(t.Context(), "", 10)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	inner, first, last, ok = source.UnwrapListing(cursor)
	require.True(t, ok)
	assert.True(t, first && last, "one page: the listing begins and ends with it")
	assert.Equal(t, now, inner, "as it came")
	cursor = inner
	changes, again, err := src.Changes(t.Context(), cursor, 10)
	require.NoError(t, err)
	require.Len(t, changes, 1, "asked again")
	assert.Equal(t, cursor, again)

	// A resource whose modified is not a timestamp is walked past, and the files around it are answered.
	items[1] = yandextest.Modified(items[1], "yesterday")
	f.SetRoot("disk:/notes", items...)
	changes, _, err = src.Changes(t.Context(), "", 10)
	require.NoError(t, err)
	assert.Len(t, changes, 3)
}

// A first pass — an empty cursor — is a listing's first page: cut at n, the cursor in the envelope with the
// time handBack answers to-day inside, first and never last. Handed back, the envelope is unwrapped to its
// time before the parse, the walk starts at offset 0 again, and the page continues the listing to the folder's
// end, never a first page again. The requests a cut listing costs are read from the fake's log.
func TestChangesAnswersAFirstPassInTheEnvelopeAndContinuesByIt(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	f.SetToken("at-1")
	f.SetRoot("disk:/notes", listing()...)
	src := build(t, f, fixed, "/notes")

	changes, cursor, err := src.Changes(t.Context(), "", 2)
	require.NoError(t, err)
	require.Len(t, changes, 2)
	assert.Equal(t, "disk:/notes/a.txt", changes[0].ExternalID)
	assert.Equal(t, "disk:/notes/b.pdf", changes[1].ExternalID)
	inner, first, last, ok := source.UnwrapListing(cursor)
	require.True(t, ok, "a first pass's page carries the envelope")
	assert.True(t, first)
	assert.False(t, last, "cut at n: never the listing's last")
	assert.Equal(t, "2026-12-20T11:00:01+03:00", inner, "handBack's answer of to-day")
	calls := f.Calls()
	require.Len(t, calls, 2, "a cut page costs the walk to the cut: two requests")
	assert.Contains(t, calls[0], "offset=0")
	assert.Contains(t, calls[1], "offset=2")

	changes, cursor, err = src.Changes(t.Context(), cursor, 2)
	require.NoError(t, err, "an envelope handed back is read, never refused")
	require.Len(t, changes, 1)
	assert.Equal(t, "disk:/notes/c.txt", changes[0].ExternalID)
	inner, first, last, ok = source.UnwrapListing(cursor)
	require.True(t, ok)
	assert.False(t, first, "the page behind an envelope continues the listing")
	assert.True(t, last, "the folder's end")
	assert.Equal(t, "2026-12-20T12:00:01+03:00", inner)
	assert.Equal(t, source.WrapListing("2026-12-20T12:00:01+03:00", false, true), cursor)
	calls = f.Calls()
	require.Len(t, calls, 4, "the continuation walks from the first page again: two requests more")
	assert.Contains(t, calls[2], "offset=0", "the continuation's first request: the walk starts at offset 0 again")
	assert.Contains(t, calls[3], "offset=2")

	// A bare cursor is a change page as it always was: the answer bare.
	changes, cursor, err = src.Changes(t.Context(), inner, 2)
	require.NoError(t, err)
	assert.Empty(t, changes)
	_, _, _, ok = source.UnwrapListing(cursor)
	assert.False(t, ok, "a page behind a bare cursor answers bare")
	assert.Equal(t, inner, cursor)
}

// A listing of one page — n at the folder's size — is the listing's first and last; and where the pass walked
// past no file the envelope's inner is the zero time, which the parse takes and a change page takes as
// everything: handed back bare it is a change page, never a refusal.
func TestChangesAnswersOnePageAndAnEmptyFolderInTheEnvelope(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	f.SetRoot("disk:/notes", listing()...)
	src := build(t, f, fixed, "/notes")

	changes, cursor, err := src.Changes(t.Context(), "", 3)
	require.NoError(t, err)
	require.Len(t, changes, 3)
	inner, first, last, ok := source.UnwrapListing(cursor)
	require.True(t, ok)
	assert.True(t, first && last, "one page: the listing begins and ends with it")
	assert.Equal(t, "2026-12-20T12:00:01+03:00", inner)
	calls := f.Calls()
	require.Len(t, calls, 2, "the page is one; its walk reads the listing to the folder's end")
	assert.Contains(t, calls[1], "offset=3")

	for name, items := range map[string][]yandextest.Resource{
		"empty":       nil,
		"a folder":    {yandextest.Folder("disk:/notes/sub")},
		"no modified": {yandextest.Modified(yandextest.File("disk:/notes/a.txt", 11, ""), "yesterday")},
	} {
		t.Run(name, func(t *testing.T) {
			f.SetRoot("disk:/notes", items...)
			changes, cursor, err := src.Changes(t.Context(), "", 2)
			require.NoError(t, err)
			assert.Empty(t, changes)
			inner, first, last, ok := source.UnwrapListing(cursor)
			require.True(t, ok, "the envelope is answered")
			assert.True(t, first && last)
			assert.Equal(t, time.Time{}.Format(time.RFC3339), inner, "the zero time: the inner is never empty")
			_, err = time.Parse(time.RFC3339, inner)
			require.NoError(t, err)

			_, next, err := src.Changes(t.Context(), inner, 2)
			require.NoError(t, err, "handed back bare, it is a change page")
			_, _, _, ok = source.UnwrapListing(next)
			assert.False(t, ok)
			assert.Equal(t, inner, next)
		})
	}
}

// The pages of one call are bounded and each says the offset it was asked at: a page off by one is a refusal,
// and a folder over maxPages pages is refused whole — never answered in part.
func TestChangesRefusesAMispagedOrAnOverlongListing(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	f.SetRoot("disk:/notes", listing()...)
	src := build(t, f, fixed, "/notes")
	f.Mispage()
	_, _, err := src.Changes(t.Context(), "", 2)
	require.ErrorIs(t, err, source.ErrRefused)
	f.Mispage()
	_, _, err = src.Changes(t.Context(), "", 2)
	require.NoError(t, err, "the knob off again")

	many := make([]yandextest.Resource, 0, 102)
	for i := range 102 {
		many = append(many, yandextest.File("disk:/notes/"+strconv.Itoa(i)+".txt", 1, ""))
	}
	f.SetRoot("disk:/notes", many...)
	_, _, err = src.Changes(t.Context(), "", 1)
	require.ErrorIs(t, err, source.ErrRefused, "102 entries by one a page: over the cap")
	f.SetRoot("disk:/notes", many[:100]...)
	changes, _, err := src.Changes(t.Context(), "", 1)
	require.NoError(t, err, "100 entries by one a page: the cap itself is walked")
	assert.Len(t, changes, 100, "and the cut's second is answered whole")
}

func TestTheRefusalsAreToldApart(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	f.SetRoot("disk:/notes", listing()...)
	src := build(t, f, fixed, "/notes")

	for name, status := range map[string]int{"a page refused": 503, "too many": 429, "maintenance": 423} {
		t.Run(name, func(t *testing.T) {
			f.RefuseAPI(status)
			_, _, err := src.Changes(t.Context(), "", 10)
			require.ErrorIs(t, err, source.ErrRefused)
			assert.False(t, errors.Is(err, source.ErrCredential))
			_, _, err = src.Fetch(t.Context(), source.Ref{ExternalID: "disk:/notes/a.txt"})
			assert.ErrorIs(t, err, source.ErrRefused)
			f.RefuseAPI(0)
		})
	}

	// The listing's 404 is a refusal: the folder's own; a download's stays the file's.
	elsewhere := build(t, f, fixed, "/elsewhere")
	_, _, err := elsewhere.Changes(t.Context(), "", 10)
	require.ErrorIs(t, err, source.ErrRefused)
	assert.False(t, errors.Is(err, source.ErrUnknownFile))

	f.SetToken("another")
	_, _, err = src.Changes(t.Context(), "", 10)
	require.ErrorIs(t, err, source.ErrCredential)
	assert.Equal(t, 2, f.BadAuth(), "a 401 is asked again once")
	assert.NotContains(t, err.Error(), "another", "the error says the status alone")

	// The grant: one exchange, kept in memory; the endpoint's refusals.
	g := build(t, f, `{"client_id":"c","client_secret":"s","refresh_token":"r"}`, "/notes")
	f.SetToken("at-9")
	f.SetFiles(map[string][]byte{"disk:/notes/a.txt": []byte("hello-disks")})
	_, facts, err := g.Fetch(t.Context(), source.Ref{ExternalID: "disk:/notes/a.txt"})
	require.NoError(t, err)
	assert.Equal(t, int64(11), facts.Size)
	_, _, err = g.Changes(t.Context(), "", 10)
	require.NoError(t, err)
	assert.Equal(t, 1, f.TokenCalls(), "the token is kept for its lifetime")
	f.RefuseToken(400)
	src = build(t, f, `{"client_id":"c","client_secret":"s","refresh_token":"r2"}`, "/notes")
	_, _, err = src.Changes(t.Context(), "", 10)
	assert.ErrorIs(t, err, source.ErrCredential, "an invalidated refresh token")
	f.RefuseToken(503)
	src = build(t, f, `{"client_id":"c","client_secret":"s","refresh_token":"r3"}`, "/notes")
	_, _, err = src.Changes(t.Context(), "", 10)
	assert.ErrorIs(t, err, source.ErrRefused)
	f.RefuseToken(0)
}

// failingTransport is the fake's client under a cause: a request of the door it fails — the API's host for a
// page, any other for a download — fails with the cause before the network, as it does where the host is not
// reached; the rest go on to the fake.
type failingTransport struct {
	base  http.RoundTripper
	cause error
	api   bool
}

func (f *failingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if (r.URL.Host == "cloud-api.yandex.net") == f.api {
		return nil, f.cause
	}
	return f.base.RoundTrip(r)
}

// TestAFailedExchangeKeepsItsCauseAndNamesItsClass: a page's request and a download's fail at the transport.
// Each is the pass's refusal, keeps the cause for errors.Is and says the class — never the cause's text, where
// a client's error carries the address whole and, in its query, a file's path.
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
		t.Run("a page "+tc.name, func(t *testing.T) {
			f := yandextest.New()
			defer f.Close()
			f.SetRoot("disk:/notes", listing()...)
			tr := &failingTransport{base: yandextest.Client(f).Transport, cause: tc.cause, api: true}
			src, err := yandex.Build(source.Options{Root: "/notes", MaxBytes: 1 << 20, Client: &http.Client{Transport: tr}},
				json.RawMessage(fixed))
			require.NoError(t, err)
			_, _, err = src.Changes(t.Context(), "", 10)
			require.Error(t, err)
			assert.ErrorIs(t, err, source.ErrRefused, "a page that did not come is the pass's refusal: the backoff")
			assert.NotErrorIs(t, err, source.ErrCredential)
			assert.ErrorIs(t, err, tc.cause, "the cause travels: errors.Is reads it")
			assert.Equal(t, tc.class, source.ClassOf(err))
			assert.Equal(t, tc.text, err.Error(), "the text names the class")
			assert.NotContains(t, err.Error(), "203.0.113.9", "the cause's text — an address in it — is not the error's")
		})
		t.Run("a download "+tc.name, func(t *testing.T) {
			f := yandextest.New()
			defer f.Close()
			f.SetToken("at-1")
			f.SetRoot("disk:/notes", listing()...)
			f.SetFiles(map[string][]byte{"disk:/notes/a.txt": []byte("hello-disks")})
			f.RedirectDownloads()
			tr := &failingTransport{base: yandextest.Client(f).Transport, cause: tc.cause}
			src, err := yandex.Build(source.Options{Root: "/notes", MaxBytes: 1 << 20, Client: &http.Client{Transport: tr}},
				json.RawMessage(fixed))
			require.NoError(t, err)
			rc, _, err := src.Fetch(t.Context(), source.Ref{ExternalID: "disk:/notes/a.txt"})
			require.Error(t, err)
			assert.Nil(t, rc, "nothing flows")
			assert.ErrorIs(t, err, source.ErrRefused)
			assert.NotErrorIs(t, err, source.ErrCredential, "a storage host that did not answer is not the credential's refusal")
			assert.ErrorIs(t, err, tc.cause, "the cause travels: errors.Is reads it")
			assert.Equal(t, tc.class, source.ClassOf(err))
			assert.Equal(t, tc.text, err.Error(), "the text names the class")
			assert.NotContains(t, err.Error(), "203.0.113.9", "the cause's text — an address in it — is not the error's")
		})
	}
	// A status is classed by its code: the credential's, a refusal, a server's error.
	f := yandextest.New()
	defer f.Close()
	f.SetRoot("disk:/notes", listing()...)
	src := build(t, f, fixed, "/notes")
	for status, class := range map[int]source.Class{http.StatusForbidden: source.ClassRefused,
		http.StatusTooManyRequests: source.ClassRefused, http.StatusServiceUnavailable: source.ClassOther,
		http.StatusUnauthorized: source.ClassUnauthorized} {
		f.RefuseAPI(status)
		_, _, err := src.Changes(t.Context(), "", 10)
		assert.Equal(t, class, source.ClassOf(err), "the status %d", status)
	}
	f.RefuseAPI(0)
}

// The download link is followed once, to the storage host the reference names and without the token; a link
// that is not https, or a redirect to any other host, is a refusal; a body that flows slowly lands whole — the
// client waits for the headers and never cuts the stream.
func TestFetchFollowsTheLinkOnceToTheStorageHost(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	f.SetToken("at-1")
	f.SetRoot("disk:/notes", listing()...)
	body := []byte("hello-disks")
	f.SetFiles(map[string][]byte{"disk:/notes/a.txt": body})
	src := build(t, f, fixed, "/notes")
	ref := source.Ref{ExternalID: "disk:/notes/a.txt"}

	f.RedirectDownloads()
	f.Trickle(20 * time.Millisecond)
	rc, facts, err := src.Fetch(t.Context(), ref)
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, body, got, "the whole file, its body in chunks")
	assert.Equal(t, int64(11), facts.Size)
	calls, withToken := f.StorageCalls()
	assert.Equal(t, 1, calls, "one hop")
	assert.Zero(t, withToken, "the storage address needs no token")
	require.Len(t, f.Calls(), 4)
	assert.Equal(t, "GET /dl/disk:/notes/a.txt @storage", f.Calls()[3])

	// A redirect to another host: refused, and the storage host is not asked again.
	f.RedirectDownloads("cloud-api.yandex.net")
	_, _, err = src.Fetch(t.Context(), ref)
	require.ErrorIs(t, err, source.ErrRefused)
	calls, _ = f.StorageCalls()
	assert.Equal(t, 1, calls)
	assert.NotContains(t, err.Error(), "dl/", "the error never says the address")

	// A link over http: refused before it is followed.
	f.RedirectDownloads()
	f.InsecureDownloads()
	_, _, err = src.Fetch(t.Context(), ref)
	require.ErrorIs(t, err, source.ErrRefused)
	require.Len(t, f.Calls(), 9, "the meta-information and the link were asked, the link not followed")
}

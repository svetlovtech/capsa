package yandex_test

import (
	"encoding/json"
	"errors"
	"io"
	"testing"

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

	// The first pass: n is the page's size and the cap — two of the three files, the oldest first, and the
	// cursor is the second's modified time as it came.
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
	assert.Equal(t, "2026-12-20T11:00:00+03:00", cursor)
	assert.Contains(t, f.Calls()[0], "limit=2&offset=0&path=disk%3A%2Fnotes&sort=modified")

	// Behind the cursor: the third alone, and the cursor moves to it.
	changes, cursor, err = src.Changes(t.Context(), cursor, 2)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, "disk:/notes/c.txt", changes[0].ExternalID)
	assert.Equal(t, "2026-12-20T12:00:00+03:00", cursor)

	// Nothing newer: no change, the cursor as it came.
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
	assert.Equal(t, "2026-12-21T09:00:00+03:00", next)

	_, _, err = src.Changes(t.Context(), "not-a-time", 2)
	assert.ErrorIs(t, err, source.ErrRefused, "a cursor that is not a modified time")
}

func TestChangesWalksPastWhatTheConnectionTakesNot(t *testing.T) {
	f := yandextest.New()
	defer f.Close()
	f.SetRoot("disk:/notes", listing()...)
	src := build(t, f, fixed, "/notes", "application/octet-stream")

	// The pdf is filtered out and the cursor still walks past it: the next pass finds what is newer.
	changes, cursor, err := src.Changes(t.Context(), "", 10)
	require.NoError(t, err)
	require.Len(t, changes, 2, "the octet-stream files alone")
	assert.Equal(t, "2026-12-20T12:00:00+03:00", cursor, "the newest file walked past, taken or not")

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
	assert.Equal(t, "GET /dl/disk:/notes/a.txt", calls[2], "the link followed once")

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

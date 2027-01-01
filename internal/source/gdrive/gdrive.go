// Package gdrive is Google Drive as a source (docs/files.md §3): the folder a connection names by its id, its
// changes walked by the changes collection behind a cursor, and a file's bytes by its id. The addresses are the
// provider's documented ones and nothing else — a file, a row and a request name no host: the client a test
// hands is the one way a request goes elsewhere, and the service builds it in code.
//
// Read on 2026-12-20: [Retrieve changes](https://developers.google.com/workspace/drive/api/guides/manage-changes),
// [changes.list](https://developers.google.com/workspace/drive/api/reference/rest/v3/changes/list),
// [files.get](https://developers.google.com/workspace/drive/api/reference/rest/v3/files/get),
// [files.list](https://developers.google.com/workspace/drive/api/reference/rest/v3/files/list) and
// [OAuth for web servers](https://developers.google.com/identity/protocols/oauth2/web-server).
//
// The provider's pages say what stands here:
//   - A page of changes ends with nextPageToken, and the last one with newStartPageToken, to keep; the start
//     page token is «the page token for the current state of the account» — so a pass that walks the change log
//     alone never sees the files already in the folder. An empty cursor is a connection's first pass: the source
//     reads the start token, then lists the folder behind it, and keeps the start token when the listing ends. A
//     file changed in between is walked again by the change log: the same hash changes nothing.
//   - A change carries the file's parents as ids, never as names: the path of a file is its name alone, and the
//     folder's own files are the connection's — a file in a folder under it is not seen.
//   - The change log is the account's, restricted to My Drive: a file the folder no longer holds is answered as
//     gone — the caller finds no asset for one it never took, and takes one it did away.
//   - A Google document, sheet or folder is kept in the provider's own format: no size, no media (files.export
//     answers it) — never a row.
//   - An access token is exchanged for the refresh token at the token endpoint — source.RefreshGrant, the step
//     every provider's source shares — and kept in memory for its lifetime as the answer's expires_in says it;
//     the page states no fixed lifetime. A 401 drops it and the next request exchanges it again, once.
package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/source"
)

// Name is the provider's name in the registry.
const Name = "gdrive"

// The provider's documented addresses, read on 2026-12-20: the API and the token endpoint.
const (
	apiBase       = "https://www.googleapis.com/drive/v3"
	oauthEndpoint = "https://oauth2.googleapis.com/token"
	maxPage       = 1000
	jsonBound     = 8 << 20
	maxIDBytes    = 1024
	// googleApps is the prefix of a type the provider keeps in its own format.
	googleApps   = "application/vnd.google-apps."
	octetStream  = "application/octet-stream"
	fileFields   = "id,name,mimeType,size,md5Checksum,modifiedTime,parents,trashed,webViewLink"
	changeFields = "nextPageToken,newStartPageToken,changes(fileId,removed,file(" + fileFields + "))"
)

// Credential is the secret's shape — the JSON an administrator pastes once: the application's id and secret and
// the refresh token the application was given for the scope drive.readonly. No access token is kept: one runs
// out within the hour, and the grant exchanges the refresh token for it when it is asked for.
type credential struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
}

// Build is the source.Build the registry stands under Name: the secret read before any request — one field
// missing is source.ErrInvalidSecret — and the root a folder's id as the provider writes it, never «root» (the
// parents of a file name the folder by its id): the other settings are refused as source.ErrInvalidOptions.
func Build(o source.Options, secret json.RawMessage) (source.Source, error) {
	var c credential
	if json.Unmarshal(secret, &c) != nil || c.ClientID == "" || c.ClientSecret == "" || c.RefreshToken == "" {
		return nil, source.ErrInvalidSecret
	}
	if !iD(o.Root) || o.Root == "root" || o.MaxBytes < 0 || slices.Contains(o.MimeTypes, "") {
		return nil, source.ErrInvalidOptions
	}
	client := o.Client
	if client == nil {
		client = source.NewClient()
	}
	token := source.NewRefreshGrant(client, oauthEndpoint,
		source.Grant{ClientID: c.ClientID, ClientSecret: c.ClientSecret, RefreshToken: c.RefreshToken})
	return &src{root: o.Root, max: o.MaxBytes, types: source.Options{MimeTypes: o.MimeTypes}.Takes, client: client, token: token}, nil
}

// idRunes are the characters an id takes.
const idRunes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"

// ID says whether s is an id as the provider writes one — a folder's or a file's: the characters alone, so no
// id carries a quote into the listing's query.
func iD(s string) bool {
	if s == "" || len(s) > maxIDBytes {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return !strings.ContainsRune(idRunes, r) })
}

type src struct {
	root string
	max  int64
	// types is the connection's mime types' filter — source.Options.Takes over the list the connection names.
	types  func(string) bool
	client *http.Client
	// token is the refresh grant at the provider's token endpoint: the access token in memory is its own.
	token *source.RefreshGrant
}

// The cursor the source writes: JSON, short. A listing's page carries the start token beside the page's own.
const (
	kList = "list"
	kChg  = "chg"
)

type cursor struct {
	K string `json:"k"`
	S string `json:"s,omitempty"`
	P string `json:"p"`
}

var errCursor = errors.New("gdrive: the cursor is not one this source wrote")

func encode(c cursor) string {
	b, _ := json.Marshal(c)
	return string(b)
}

// Changes is source.Source.Changes. n is the page's size as the provider takes it: 100 when none is named, 1000
// at most. Every page of the listing — the first pass's, and the one a cursor the provider no longer knows starts
// again — answers its cursor in the envelope of a listing (source.WrapListing); the last page's inner cursor is
// the change log's — to a cursor that came in the envelope or empty; a bare listing cursor, of a first pass in
// progress before the envelope was, is answered bare. The other pages answer the source's own cursor. A change log's page token the provider no
// longer knows stands refused: the provider's pages name no answer for one (changes.list and its guide, read on
// 2026-12-21, say the tokens do not expire and name no status), so the source takes the backoff and stands.
func (s *src) Changes(ctx context.Context, cur string, n int) ([]source.Change, string, error) {
	if n <= 0 {
		n = 100
	}
	if n > maxPage {
		n = maxPage
	}
	// The envelope is answered to a cursor that came in one, or to none: a bare listing cursor — a first pass in
	// progress before the envelope was — is followed as it was, its pages bare.
	inListing := cur == ""
	_, _, _, enveloped := source.UnwrapListing(cur)
	cur, _, _, _ = source.UnwrapListing(cur)
	inListing = inListing || enveloped
	if cur == "" {
		start, err := s.start(ctx)
		if err != nil {
			return nil, "", err
		}
		return s.list(ctx, cursor{K: kList, S: start}, n, true, true, inListing)
	}
	var c cursor
	if json.Unmarshal([]byte(cur), &c) != nil || c.P == "" || (c.K != kList && c.K != kChg) || c.K == kList && c.S == "" {
		return nil, "", errCursor
	}
	if c.K == kList {
		return s.list(ctx, c, n, false, true, enveloped)
	}
	return s.changePage(ctx, c, n)
}

func (s *src) start(ctx context.Context) (string, error) {
	var out struct {
		Start string `json:"startPageToken"`
	}
	if err := s.get(ctx, "/changes/startPageToken", nil, &out); err != nil {
		return "", err
	}
	if out.Start == "" {
		return "", fmt.Errorf("%w: no start page token", source.ErrRefused)
	}
	return out.Start, nil
}

// list reads one page of the folder's listing — the folder's files alone, not trashed. A page token the provider
// refuses starts the listing again from its first page, once: the files seen again change nothing, and the page
// answered is the new listing's first — first says it of a page, restart that a refused token may start again. The
// cursor answered is the listing's, in the envelope: the next listing page's, or — at the end, the page that says
// last — the change log behind the start token.
func (s *src) list(ctx context.Context, c cursor, n int, first, restart, enveloped bool) ([]source.Change, string, error) {
	q := "'" + s.root + "' in parents and trashed = false"
	var out struct {
		Files []file `json:"files"`
		Next  string `json:"nextPageToken"`
	}
	v := url.Values{"q": {q}, "pageSize": {strconv.Itoa(n)}, "pageToken": {c.P}, "fields": {"files(" + fileFields + "),nextPageToken"}}
	err := s.get(ctx, "/files", v, &out)
	var se *statusError
	if restart && c.P != "" && errors.As(err, &se) && se.Code >= 400 && se.Code < 500 &&
		se.Code != http.StatusUnauthorized && se.Code != http.StatusForbidden && se.Code != http.StatusTooManyRequests {
		c.P = ""
		return s.list(ctx, c, n, true, false, enveloped)
	}
	if err != nil {
		return nil, "", err
	}
	changes := []source.Change{}
	for i := range out.Files {
		f := &out.Files[i]
		if ch, ok := s.take(f); ok && s.inRoot(f) {
			changes = append(changes, ch)
		}
	}
	if out.Next != "" {
		c.P = out.Next
		return changes, listed(encode(c), first, false, enveloped), nil
	}
	return changes, listed(encode(cursor{K: kChg, P: c.S}), first, true, enveloped), nil
}

// listed answers a listing page's cursor: in the envelope where the listing was asked by one or by no cursor, bare
// where a bare listing cursor was followed.
func listed(inner string, first, last, enveloped bool) string {
	if enveloped {
		return source.WrapListing(inner, first, last)
	}
	return inner
}

// changePage reads one page of the change log behind the page token. The cursor kept is the next page's token, or
// the new start token at the end — the page's own token where it names neither.
func (s *src) changePage(ctx context.Context, c cursor, n int) ([]source.Change, string, error) {
	var out struct {
		Changes  []entry `json:"changes"`
		Next     string  `json:"nextPageToken"`
		NewStart string  `json:"newStartPageToken"`
	}
	v := url.Values{"pageToken": {c.P}, "pageSize": {strconv.Itoa(n)}, "includeRemoved": {"true"},
		"restrictToMyDrive": {"true"}, "fields": {changeFields}}
	if err := s.get(ctx, "/changes", v, &out); err != nil {
		return nil, "", err
	}
	changes := []source.Change{}
	for _, e := range out.Changes {
		if e.File == nil {
			if e.FileID != "" {
				changes = append(changes, source.Change{ExternalID: e.FileID, Deleted: true})
			}
			continue
		}
		f := *e.File
		if f.ID == "" {
			f.ID = e.FileID
		}
		if f.ID == "" {
			continue
		}
		if e.Removed || f.Trashed || !s.inRoot(&f) {
			changes = append(changes, source.Change{ExternalID: f.ID, Deleted: true})
			continue
		}
		if ch, ok := s.take(&f); ok {
			changes = append(changes, ch)
		}
	}
	switch {
	case out.Next != "":
		c.P = out.Next
	case out.NewStart != "":
		c.P = out.NewStart
	}
	return changes, encode(c), nil
}

// Fetch is source.Source.Fetch: the file's metadata — the filters asked there, before a byte flows — then its
// media by the same id. A file gone, outside the folder, or one the connection takes not, is
// source.ErrUnknownFile; one over the bound source.ErrTooLarge.
func (s *src) Fetch(ctx context.Context, ref source.Ref) (io.ReadCloser, source.Facts, error) {
	if !iD(ref.ExternalID) {
		return nil, source.Facts{}, source.ErrUnknownFile
	}
	p := "/files/" + url.PathEscape(ref.ExternalID)
	var f file
	err := s.get(ctx, p, url.Values{"fields": {fileFields}}, &f)
	if isStatus(err, http.StatusNotFound) {
		return nil, source.Facts{}, source.ErrUnknownFile
	}
	if err != nil {
		return nil, source.Facts{}, err
	}
	if f.size() > s.max {
		return nil, source.Facts{}, source.ErrTooLarge
	}
	ch, ok := s.take(&f)
	if !ok || !s.inRoot(&f) {
		return nil, source.Facts{}, source.ErrUnknownFile
	}
	res, err := s.open(ctx, p, url.Values{"alt": {"media"}})
	if isStatus(err, http.StatusNotFound) {
		return nil, source.Facts{}, source.ErrUnknownFile
	}
	if err != nil {
		return nil, source.Facts{}, err
	}
	if res.ContentLength > s.max {
		_ = res.Body.Close()
		return nil, source.Facts{}, source.ErrTooLarge
	}
	return res.Body, source.Facts{Name: f.Name, MediaType: ch.MediaType, Size: f.size(), ModifiedAt: f.modifiedAt(), Link: f.Link}, nil
}

// take maps a file the connection takes to a change; a file it takes not — the provider's own format, a type
// filtered out, a size over the bound — is no row.
func (s *src) take(f *file) (source.Change, bool) {
	if f.ID == "" || strings.HasPrefix(f.MimeType, googleApps) || f.size() > s.max || !s.types(f.MimeType) {
		return source.Change{}, false
	}
	mt := f.MimeType
	if mt == "" {
		mt = octetStream
	}
	return source.Change{ExternalID: f.ID, Name: f.Name, Path: f.Name, MediaType: mt, Size: f.size(), Hash: f.MD5,
		ModifiedAt: f.modifiedAt(), Link: f.Link}, true
}

func (s *src) inRoot(f *file) bool { return slices.Contains(f.Parents, s.root) }

// file and entry are the provider's resources, the fields read alone.
type file struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	MimeType string   `json:"mimeType"`
	Size     string   `json:"size"`
	MD5      string   `json:"md5Checksum"`
	Modified string   `json:"modifiedTime"`
	Parents  []string `json:"parents"`
	Trashed  bool     `json:"trashed"`
	Link     string   `json:"webViewLink"`
}

func (f *file) size() int64 {
	n, err := strconv.ParseInt(f.Size, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func (f *file) modifiedAt() time.Time {
	t, err := time.Parse(time.RFC3339, f.Modified)
	if err != nil {
		return time.Time{}
	}
	return t
}

type entry struct {
	FileID  string `json:"fileId"`
	Removed bool   `json:"removed"`
	File    *file  `json:"file"`
}

// statusError is what the provider answered that is not an answer: the status alone — never the body, which can
// carry a file's name. 401 is the credential's refusal; every other status is a refusal now.
type statusError struct{ Code int }

func (e *statusError) Error() string { return "the provider answered " + strconv.Itoa(e.Code) }

// Status is the code the provider answered, for source.ClassOf.
func (e *statusError) Status() int { return e.Code }

func (e *statusError) Unwrap() error {
	if e.Code == http.StatusUnauthorized {
		return source.ErrCredential
	}
	return source.ErrRefused
}

func isStatus(err error, code int) bool {
	var se *statusError
	return errors.As(err, &se) && se.Code == code
}

// get reads one answer as JSON.
func (s *src) get(ctx context.Context, p string, v url.Values, out any) error {
	res, err := s.open(ctx, p, v)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if err := json.NewDecoder(io.LimitReader(res.Body, jsonBound)).Decode(out); err != nil {
		return fmt.Errorf("%w: the answer is not in the provider's shape", source.ErrRefused)
	}
	return nil
}

// open is one GET with the access token. A 401 renews the token once — it ran out between two requests, or was
// revoked — and asks again: the second refusal is the credential's.
func (s *src) open(ctx context.Context, p string, v url.Values) (*http.Response, error) {
	res, err := s.send(ctx, p, v)
	if isStatus(err, http.StatusUnauthorized) {
		s.token.Drop()
		res, err = s.send(ctx, p, v)
	}
	return res, err
}

// send is one GET with the access token.
func (s *src) send(ctx context.Context, p string, v url.Values) (*http.Response, error) {
	at, err := s.token.Token(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the grant's own error, worded under the endpoint's status, wrapping the source's sentinel
	}
	u := apiBase + p
	if len(v) > 0 {
		u += "?" + v.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, source.ErrRefused
	}
	req.Header.Set("Authorization", "Bearer "+at)
	res, err := s.client.Do(req)
	if err != nil {
		return nil, &source.TransportError{Err: err}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		_ = res.Body.Close()
		return nil, &statusError{Code: res.StatusCode}
	}
	return res, nil
}

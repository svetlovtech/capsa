// Package yandex is Yandex Disk as a source (docs/files.md §3): the folder a connection names by its path,
// listed on every pass — the provider names no change log and no webhook — and walked by the modified time
// behind the cursor the connection keeps, and a file's bytes by its path: the download link asked for first and
// followed once. The addresses are the provider's documented ones and nothing else — a file, a row and a
// request name no host: the client a test hands is the one way a request goes elsewhere, and the service builds
// it in code.
//
// Read on 2026-12-21 under the provider's developers' site, the Disk API section of Yandex 360
// (https://yandex.ru/dev/yandex-360/disk/rest/ru/reference/…; every page answers as markdown with .md beside
// it):
//   - concepts/quickstart — the host of every request is cloud-api.yandex.net/v1/, Accept is application/json,
//     and the header is `Authorization: OAuth <token>`.
//   - reference/meta — GET /v1/disk/resources?path=&fields=&limit=&offset=&sort=: the path is relative to the
//     Disk's root and URL-encoded, `disk:/foo` and `/foo` one folder; limit is 20 by default and offset skips;
//     sort is one of name, path, created, modified, size, a leading dash reversing it. The answer is a
//     Resource whose _embedded is a ResourceList {sort, items, limit, offset, path, total}; folders come first
//     in items whatever the sort. The errors named: 400, 401, 406, 413, 423, 429, 503.
//   - reference/response-objects — a Resource: path (disk:/foo/photo.png), type (dir | file), mime_type, size,
//     md5 («MD5-хэш файла»), created and modified (ISO 8601, with the offset), name; no resource id on a
//     personal Disk's resource. The Error object is {message, description, error}: error is the identifier for
//     a program; the source reads the status alone and never the body.
//   - reference/content — GET /v1/disk/resources/download?path= answers a Link {href, method, templated}; «the
//     download link's lifetime is limited» and the page gives no number; the file is got from that address by
//     GET with the same OAuth token: 200 with the body, or 302 to a *.storage.yandex.net address.
//   - Yandex ID, tokens/refresh-client («Update a token») and concepts/ya-oauth-intro («Token lifetime»):
//     POST https://oauth.yandex.com/token, the form grant_type=refresh_token, refresh_token, client_id and
//     client_secret (the body, or a Basic Authorization header), answered by access_token, a NEW refresh_token
//     and expires_in. The two tokens have one lifetime: a renewable token expires after a few months and is
//     renewed at every login with it; a restricted one after the time of its rights; long-lived tokens are
//     recommended to be updated every three months, and at an update the access token may stay the same.
//   - An events feed or a webhook: none. The reference's index names neither, and «Последние загруженные
//     файлы» is a list with no cursor. The source polls.
//
// What the pages say that stands here:
//   - The id is the path, disk:/… as the provider writes it: a resource of a personal Disk has no other name.
//     The hash is the md5, kept as `md5:<hex>`; the caller hashes the stream its own way.
//   - The cursor is the newest modified the pass answered or walked past, as it came. The listing is asked
//     sort=modified, ascending, and walked from offset 0: a file strictly newer than the cursor is a change,
//     the oldest first, at most n. Cut at n, the cursor is the n-th change's modified and the next pass finds
//     the rest; not cut, the newest file walked past — taken by the mime filter or not, for a file the filter
//     leaves out is never a row. Descending cannot be cut at n without losing changes, because folders precede
//     files in every sort. The cost is one request a page on every pass: the listing has no continuation.
//   - The resolution is a second: a file modified in the cursor's own second, after the cursor's file in the
//     listing's order, is seen by the next pass only if it is modified again later.
//   - A listing sees no deletion: a file gone is simply absent, as a polling source sees it.
//   - 401 is the credential's refusal; 404 is the file's; every other status is a refusal now. A 401 drops the
//     access token and the next request asks the grant again, once.
package yandex

import (
	"context"
	"crypto/md5" //nolint:gosec // the provider names a file by its md5: the import gives the hash's length alone, and nothing is protected by it
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/source"
)

// Name is the provider's name in the registry.
const Name = "yandex"

// The provider's documented addresses, read on 2026-12-21: the API host and the token endpoint. The page names
// the limit's default (20) and no maximum; the source asks no more than maxLimit.
const (
	apiBase       = "https://cloud-api.yandex.net/v1"
	oauthEndpoint = "https://oauth.yandex.com/token"
	timeout       = 30 * time.Second
	defaultLimit  = 100
	maxLimit      = 1000
	errBound      = 64 << 10
	jsonBound     = 8 << 20
	maxPathBytes  = 4096
	diskRoot      = "disk:/"
	oauthScheme   = "OAuth "
	octetStream   = "application/octet-stream"
	// listFields and metaFields are the keys the source asks of a Resource, as the fields parameter names
	// them: nothing else of a resource is read — no preview, no public key.
	listFields = "_embedded.items.name,_embedded.items.path,_embedded.items.type,_embedded.items.mime_type," +
		"_embedded.items.size,_embedded.items.md5,_embedded.items.modified,_embedded.limit,_embedded.offset,_embedded.total"
	metaFields   = "name,path,type,mime_type,size,md5,modified"
	linkFields   = "href,method,templated"
	modifiedSort = "modified"
)

// Credential is the secret's shape — the JSON an administrator pastes once, in one of two forms. A long-lived
// access_token alone: the OAuth token the application was given for the Disk, sent as it is until the provider
// refuses it — then the connection is refused until a hand pastes a new one. Or client_id, client_secret and
// refresh_token: the refresh grant exchanges the refresh token for an access token when one is asked for
// (source.RefreshGrant, the step the providers share). The two forms are not mixed.
// The grant's answer carries a new refresh token, which the shared grant does not keep: the form's is sent
// again, and a refresh token the provider invalidated is the credential's refusal, as a ran-out token is.
type Credential struct {
	AccessToken  string `json:"access_token"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
}

// Build is the source.Build the registry stands under Name: the secret read before any request and the root a
// folder's path as the provider takes one — the empty string the Disk's root, else disk:/foo or /foo, written
// clean; the other settings are refused as source.ErrInvalidOptions.
func Build(o source.Options, secret json.RawMessage) (source.Source, error) {
	var c Credential
	if json.Unmarshal(secret, &c) != nil {
		return nil, source.ErrInvalidSecret
	}
	client := o.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	var tok authorizer
	switch {
	case c.AccessToken != "" && c.ClientID == "" && c.ClientSecret == "" && c.RefreshToken == "":
		tok = fixedToken(c.AccessToken)
	case c.AccessToken == "" && c.ClientID != "" && c.ClientSecret != "" && c.RefreshToken != "":
		tok = source.NewRefreshGrant(client, oauthEndpoint,
			source.Grant{ClientID: c.ClientID, ClientSecret: c.ClientSecret, RefreshToken: c.RefreshToken})
	default:
		return nil, source.ErrInvalidSecret
	}
	root, ok := Root(o.Root)
	if !ok || o.MaxBytes < 0 || slices.Contains(o.MimeTypes, "") {
		return nil, source.ErrInvalidOptions
	}
	return &src{root: root, max: o.MaxBytes, opts: source.Options{MimeTypes: slices.Clone(o.MimeTypes)}, client: client,
		token: tok}, nil
}

// authorizer is what the requests are authorized by: the refresh grant's two methods, or a fixed token's.
type authorizer interface {
	Token(ctx context.Context) (string, error)
	Drop()
}

type fixedToken string

func (t fixedToken) Token(context.Context) (string, error) { return string(t), nil }
func (fixedToken) Drop()                                   {}

// Root answers the folder as the source keeps it — disk:/ for the Disk's root, else disk:/foo — and false for
// a path the provider does not take: not written clean, over the bound, or with a line's end in it. The
// empty string, /foo and disk:/foo are one folder, as the meta-information page says.
func Root(s string) (string, bool) {
	if len(s) > maxPathBytes || strings.ContainsAny(s, "\r\n") {
		return "", false
	}
	if s == "" || s == "/" {
		return diskRoot, true
	}
	p := strings.TrimPrefix(s, "disk:")
	if !strings.HasPrefix(p, "/") || path.Clean(p) != p {
		return "", false
	}
	return "disk:" + p, true
}

// file says whether p is a file's path as the provider writes it: disk:/, a name, nothing else.
func file(p string) bool {
	return len(p) > len(diskRoot) && len(p) <= maxPathBytes && strings.HasPrefix(p, diskRoot) && !strings.ContainsAny(p, "\r\n")
}

type src struct {
	root   string
	max    int64
	opts   source.Options
	client *http.Client
	// token answers the access token: the grant's, exchanged when it is asked for, or the fixed one.
	token authorizer
}

// inRoot says whether p is a file of the connection's folder — the folder's own files alone, as the listing is
// not recursive. A path that does not start with the folder is refused before anything is read of it.
func (s *src) inRoot(p string) bool {
	rel, ok := strings.CutPrefix(p, s.root)
	if s.root == diskRoot {
		return ok && rel != "" && !strings.Contains(rel, "/")
	}
	return ok && strings.HasPrefix(rel, "/") && strings.Count(rel, "/") == 1
}

// Changes is source.Source.Changes. An empty cursor is the first pass: every file of the folder is a change,
// the oldest first. Behind a cursor, a file strictly newer than it is. At most n are answered, and the cursor
// answered is the modified time to hand back, as it came.
func (s *src) Changes(ctx context.Context, cursor string, n int) ([]source.Change, string, error) {
	if n <= 0 {
		n = defaultLimit
	}
	n = min(n, maxLimit)
	var after time.Time
	if cursor != "" {
		t, err := time.Parse(time.RFC3339, cursor)
		if err != nil {
			return nil, "", fmt.Errorf("%w: the cursor is not a modified time", source.ErrRefused)
		}
		after = t
	}
	changes := []source.Change{}
	newest, newestAt := cursor, after
	for offset := 0; ; {
		list, err := s.list(ctx, offset, n)
		if err != nil {
			return nil, "", err
		}
		for i := range list.Items {
			r := &list.Items[i]
			if r.Type != "file" {
				continue
			}
			modifiedAt, ok := r.modifiedAt()
			if !ok || (cursor != "" && !modifiedAt.After(after)) || !s.inRoot(r.Path) {
				continue
			}
			if modifiedAt.After(newestAt) {
				newest, newestAt = r.Modified, modifiedAt
			}
			ch, ok := r.change()
			if !ok || !s.opts.Takes(ch.MediaType) || ch.Size > s.max {
				continue
			}
			changes = append(changes, ch)
			if len(changes) == n {
				return changes, r.Modified, nil
			}
		}
		offset += len(list.Items)
		if len(list.Items) == 0 || list.Total > 0 && offset >= list.Total {
			return changes, newest, nil
		}
	}
}

// list reads one page of the folder's listing: sorted by the modified time, ascending.
func (s *src) list(ctx context.Context, offset, limit int) (*resourceList, error) {
	q := url.Values{"path": {s.root}, "sort": {modifiedSort}, "fields": {listFields},
		"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
	var f folder
	if err := s.json(ctx, apiBase+"/disk/resources", q, &f); err != nil {
		// The listing's 404 is not a file's: the folder was renamed or mistyped at the make, and the
		// provider refuses it — the pass writes its backoff and reads its next connection, where an
		// unknown file ends the pass.
		if errors.Is(err, source.ErrUnknownFile) {
			return nil, fmt.Errorf("%w: the folder is not", source.ErrRefused)
		}
		return nil, err
	}
	if f.Embedded == nil {
		// An empty folder's answer carries no ResourceList.
		return &resourceList{}, nil
	}
	return f.Embedded, nil
}

// Fetch is source.Source.Fetch: the file's meta-information — the size and the filters asked there, before a
// byte flows — then its download link, followed once and never kept. A file gone, outside the folder, or one
// the connection takes not is source.ErrUnknownFile; one over the bound source.ErrTooLarge; a body whose
// length is not the declared size is source.ErrRefused, and nothing of it flows.
func (s *src) Fetch(ctx context.Context, ref source.Ref) (io.ReadCloser, source.Facts, error) {
	p := ref.ExternalID
	if !file(p) || !s.inRoot(p) {
		return nil, source.Facts{}, source.ErrUnknownFile
	}
	var r resource
	q := url.Values{"path": {p}, "fields": {metaFields}}
	if err := s.json(ctx, apiBase+"/disk/resources", q, &r); err != nil {
		return nil, source.Facts{}, err
	}
	ch, ok := r.change()
	if !ok || r.Path != p || !s.opts.Takes(ch.MediaType) {
		return nil, source.Facts{}, source.ErrUnknownFile
	}
	if ch.Size > s.max {
		return nil, source.Facts{}, source.ErrTooLarge
	}
	var l link
	q = url.Values{"path": {p}, "fields": {linkFields}}
	if err := s.json(ctx, apiBase+"/disk/resources/download", q, &l); err != nil {
		return nil, source.Facts{}, err
	}
	if l.Href == "" || l.Templated || l.Method != "" && !strings.EqualFold(l.Method, http.MethodGet) {
		return nil, source.Facts{}, fmt.Errorf("%w: the download link is not one to follow", source.ErrRefused)
	}
	res, err := s.open(ctx, l.Href)
	if err != nil {
		return nil, source.Facts{}, err
	}
	if res.ContentLength > s.max {
		_ = res.Body.Close()
		return nil, source.Facts{}, source.ErrTooLarge
	}
	if res.ContentLength >= 0 && res.ContentLength != ch.Size {
		_ = res.Body.Close()
		return nil, source.Facts{}, fmt.Errorf("%w: the file's length is not its declared size", source.ErrRefused)
	}
	return res.Body, source.Facts{Name: ch.Name, MediaType: ch.MediaType, Size: ch.Size, ModifiedAt: ch.ModifiedAt}, nil
}

// The provider's objects, the fields read alone.
type (
	resource struct {
		Name     string `json:"name"`
		Path     string `json:"path"`
		Type     string `json:"type"`
		MimeType string `json:"mime_type"`
		Size     int64  `json:"size"`
		MD5      string `json:"md5"`
		Modified string `json:"modified"`
	}
	resourceList struct {
		Items  []resource `json:"items"`
		Limit  int        `json:"limit"`
		Offset int        `json:"offset"`
		Total  int        `json:"total"`
	}
	folder struct {
		Embedded *resourceList `json:"_embedded"`
	}
	link struct {
		Href      string `json:"href"`
		Method    string `json:"method"`
		Templated bool   `json:"templated"`
	}
)

// modifiedAt is the resource's modified, ISO 8601 with its offset; false where it is not one.
func (r *resource) modifiedAt() (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, r.Modified)
	return t, err == nil && r.Modified != ""
}

// change maps a file's resource to a change — its id the path, its hash the md5 under its scheme, empty where
// the provider gives none or what it gives is not an md5; a folder or a file without a path is no row. A file
// the provider names no type of is application/octet-stream.
func (r *resource) change() (source.Change, bool) {
	if r.Type != "file" || !file(r.Path) {
		return source.Change{}, false
	}
	mediaType := r.MimeType
	if mediaType == "" {
		mediaType = octetStream
	}
	ch := source.Change{ExternalID: r.Path, Name: r.Name, Path: r.Path, MediaType: mediaType, Size: r.Size}
	if ch.Name == "" {
		ch.Name = r.Path[strings.LastIndex(r.Path, "/")+1:]
	}
	if b, err := hex.DecodeString(r.MD5); err == nil && len(b) == md5.Size {
		ch.Hash = "md5:" + strings.ToLower(r.MD5)
	}
	ch.ModifiedAt, _ = r.modifiedAt()
	return ch, true
}

// statusError is what the provider answered that is not an answer: the status alone — never the body.
type statusError struct{ Code int }

func (e *statusError) Error() string { return "the provider answered " + strconv.Itoa(e.Code) }

func (e *statusError) Unwrap() error {
	switch e.Code {
	case http.StatusUnauthorized:
		return source.ErrCredential
	case http.StatusNotFound:
		return source.ErrUnknownFile
	default:
		return source.ErrRefused
	}
}

// json reads one answer as JSON into out.
func (s *src) json(ctx context.Context, u string, q url.Values, out any) error {
	res, err := s.open(ctx, u+"?"+q.Encode())
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if json.NewDecoder(io.LimitReader(res.Body, jsonBound)).Decode(out) != nil {
		return fmt.Errorf("%w: the answer is not in the provider's shape", source.ErrRefused)
	}
	return nil
}

// open is one GET with the OAuth token. A 401 drops the token — it ran out between two requests, or was
// revoked — and asks again: the second refusal is the credential's.
func (s *src) open(ctx context.Context, u string) (*http.Response, error) {
	res, err := s.send(ctx, u)
	var se *statusError
	if errors.As(err, &se) && se.Code == http.StatusUnauthorized {
		s.token.Drop()
		res, err = s.send(ctx, u)
	}
	return res, err
}

func (s *src) send(ctx context.Context, u string) (*http.Response, error) {
	at, err := s.token.Token(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the grant's own error, worded under the endpoint's status, wrapping the source's sentinel
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, source.ErrRefused
	}
	req.Header.Set("Authorization", oauthScheme+at)
	req.Header.Set("Accept", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return nil, source.ErrRefused
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, errBound))
		_ = res.Body.Close()
		return nil, &statusError{Code: res.StatusCode}
	}
	return res, nil
}

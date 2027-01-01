// Package dropbox is Dropbox as a source (docs/files.md §3): the folder a connection names by its path, listed
// on the first pass and followed by the change log behind the cursor the provider answers, and a file's bytes by
// its path through the content host. The addresses are the provider's documented ones and nothing else — a file,
// a row and a request name no host: the client a test hands is the one way a request goes elsewhere, and the
// service builds it in code.
//
// Read on 2026-12-21: [List Folder](https://docs.dropboxapi.com/dropbox-api/api-reference/user-endpoints/files/list-folder),
// [Download](https://docs.dropboxapi.com/dropbox-api/api-reference/user-endpoints/files/download),
// [Authorization](https://docs.dropboxapi.com/dropbox-api/docs/get-started/authorization) — the /oauth2/token
// endpoint, its form and its answer —, [Request and response formats](https://docs.dropboxapi.com/dropbox-api/docs/technical-reference/request-response-formats)
// — the RPC host, the content host and the Dropbox-API-Arg header — and the provider's spec
// (github.com/dropbox/dropbox-api-spec, files.stone and common.stone): the routes' scopes, Metadata,
// FileMetadata, DeletedMetadata, ListFolderArg, ListFolderResult, DownloadArg, the errors.
//
// The provider's pages say what stands here:
//   - list_folder starts the listing of a folder and answers entries, a cursor and has_more;
//     list_folder/continue answers what changed after the cursor, in the same shape. The cursor is the
//     provider's own string and is kept as it came — the connection's cursor is the provider's, on a first
//     pass and on every page.
//   - An entry is tagged file, folder or deleted. A deleted entry carries its path and no id: the path is the
//     one name a file has through its life and its deletion, so the change's id is path_lower — the lower-cased
//     full path — and a fetch asks by it. path_display is cased, for display alone.
//   - limit is at most 2000 and approximate: a page can be slightly longer.
//   - The listing is not recursive: the folder's own files are the connection's — a file in a folder under it
//     is not seen, as at the other provider.
//   - The metadata says no media type: a file is application/octet-stream, and a connection that names its
//     types takes from Dropbox what its list makes of that one.
//   - A file is asked for by get_metadata first — the size and the filters before a byte flows — and then
//     downloaded: POST to the content host, the argument in the Dropbox-API-Arg header (headerArg: ASCII
//     alone, its escapes \uXXXX), the bytes the body, the metadata once more in the Dropbox-API-Result
//     header. content_hash is the provider's own scheme, kept as the hash it is; the caller hashes the stream
//     its own way.
//   - is_downloadable false is a file the provider keeps in its own format — never a row.
//   - A cursor the provider invalidated (reset) starts the listing again, once: the files seen again change
//     nothing. A 401 drops the access token and the next request exchanges it again, once.
//   - The provider's webhook is the Inbox: the secret may name the account the connection follows
//     (account_id), a notification names accounts alone, and its X-Dropbox-Signature is the hex HMAC-SHA256
//     of the body under the application's secret (https://www.dropbox.com/developers/reference/webhooks,
//     read on 2026-12-21). The source verifies; the service wakes — a wake is no change and writes no row.
package dropbox

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/source"
)

// Name is the provider's name in the registry.
const Name = "dropbox"

// The provider's documented addresses, read on 2026-12-21: the RPC host, the content host and the token
// endpoint.
const (
	rpcBase       = "https://api.dropboxapi.com/2"
	contentBase   = "https://content.dropboxapi.com/2"
	oauthEndpoint = "https://api.dropboxapi.com/oauth2/token"
	maxPage       = 2000
	errBound      = 64 << 10
	jsonBound     = 8 << 20
	maxPathBytes  = 4096
	// timeLayout is the provider's DropboxTimestamp.
	timeLayout  = "2006-01-02T15:04:05Z"
	octetStream = "application/octet-stream"
	notFoundTag = "path/not_found"
	resetTag    = "reset"
)

// Credential is the secret's shape — the JSON an administrator pastes once: the application's key and secret
// (the console's app key and app secret, the token endpoint's client_id and client_secret) and the refresh
// token the application was given for the scopes files.metadata.read and files.content.read. account_id is the
// account the token was given for — dbid:… as the provider writes it — when the administrator pastes it: the
// notification of the webhook names an account by it. No access token is kept: one is short-lived, and the
// grant exchanges the refresh token for it when it is asked for.
type credential struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	AccountID    string `json:"account_id,omitempty"`
}

// Build is the source.Build the registry stands under Name: the secret read before any request — one of the
// three fields missing is source.ErrInvalidSecret — and the root a folder's path as the provider writes it, the
// empty string the root of the account: the other settings are refused as source.ErrInvalidOptions.
func Build(o source.Options, secret json.RawMessage) (source.Source, error) {
	var c credential
	if json.Unmarshal(secret, &c) != nil || c.ClientID == "" || c.ClientSecret == "" || c.RefreshToken == "" {
		return nil, source.ErrInvalidSecret
	}
	if !root(o.Root) || o.MaxBytes < 0 || slices.Contains(o.MimeTypes, "") {
		return nil, source.ErrInvalidOptions
	}
	client := o.Client
	if client == nil {
		client = source.NewClient()
	}
	if c.AccountID != "" && !account(c.AccountID) {
		return nil, source.ErrInvalidSecret
	}
	token := source.NewRefreshGrant(client, oauthEndpoint,
		source.Grant{ClientID: c.ClientID, ClientSecret: c.ClientSecret, RefreshToken: c.RefreshToken})
	opts := source.Options{MimeTypes: slices.Clone(o.MimeTypes)}
	return &src{root: strings.ToLower(o.Root), max: o.MaxBytes, opts: opts, client: client, token: token,
		account: c.AccountID, appSecret: c.ClientSecret}, nil
}

// The webhook, read on 2026-12-21 (https://www.dropbox.com/developers/reference/webhooks): a POST whose body
// is {"list_folder":{"accounts":["dbid:…"]}} and names the accounts alone, signed in X-Dropbox-Signature — the
// hex HMAC-SHA256 of the body under the application's secret; a GET whose challenge is echoed. The body is
// bounded at MaxNotificationBytes: a notification names accounts, and nothing else is read of it.
const (
	MaxNotificationBytes = 4096
	maxAccounts          = 10
	maxAccountBytes      = 255
)

// account says whether s is an account's id as the provider writes it: dbid:… — letters, digits, a colon,
// an underscore or a dash alone, at most 255 bytes.
func account(s string) bool {
	if s == "" || len(s) > maxAccountBytes {
		return false
	}
	for i := range len(s) {
		if !idByte(s[i]) {
			return false
		}
	}
	return true
}

// idByte says whether b is a letter, a digit, a colon, an underscore or a dash — all an id carries.
func idByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == ':' || b == '_' || b == '-'
}

// Accounts reads a notification's body: the accounts it names, each once, in the order of the body — at most
// ten, and each an id the provider writes. A body over the bound, not JSON, or not the provider's shape is
// refused; the body is read no further than its accounts.
func Accounts(body []byte) ([]string, bool) {
	if len(body) > MaxNotificationBytes {
		return nil, false
	}
	var n struct {
		ListFolder struct {
			Accounts []string `json:"accounts"`
		} `json:"list_folder"`
	}
	if json.Unmarshal(body, &n) != nil || n.ListFolder.Accounts == nil || len(n.ListFolder.Accounts) > maxAccounts {
		return nil, false
	}
	seen, out := map[string]bool{}, []string{}
	for _, a := range n.ListFolder.Accounts {
		if !account(a) || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// Root says whether s is a folder as the provider takes one in a connection: the empty string is the root of
// the account, else a path that starts with a slash and is written clean — the path form of the spec's
// PathROrId, its id form left out.
func root(s string) bool {
	if len(s) > maxPathBytes || strings.ContainsAny(s, "\r\n") {
		return false
	}
	return s == "" || (strings.HasPrefix(s, "/") && path.Clean(s) == s)
}

// file says whether p is a file's path as the source keeps it: path_lower — a slash, a name, nothing else.
func file(p string) bool {
	return len(p) > 1 && len(p) <= maxPathBytes && strings.HasPrefix(p, "/") && !strings.ContainsAny(p, "\r\n")
}

type src struct {
	root   string
	max    int64
	opts   source.Options
	client *http.Client
	// token is the refresh grant at the provider's token endpoint: the access token in memory is its own.
	token *source.RefreshGrant
	// account is the account the connection follows, as the secret names it — empty where it names none;
	// appSecret is the application's secret, for the webhook's signature alone.
	account   string
	appSecret string
}

// Account is source.Inbox.Account: the account the secret names — the one a notification names to wake the
// connection — or none.
func (s *src) Account() string { return s.account }

// Accounts is source.Inbox.Accounts.
func (s *src) Accounts(body []byte) ([]string, bool) { return Accounts(body) }

// Verify is source.Inbox.Verify: the signature is the hex HMAC-SHA256 of the body as it came under the
// application's secret, compared in a time that depends on nothing of it; a signature not in hex is refused.
func (s *src) Verify(body []byte, signature string) bool {
	sig, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, []byte(s.appSecret))
	m.Write(body)
	return hmac.Equal(sig, m.Sum(nil))
}

// inRoot says whether p is a file of the connection's folder — the folder's own files alone. A path that does
// not start with the folder is refused before anything is read of it: /outside.txt is not /notes'.
func (s *src) inRoot(p string) bool {
	rel, ok := strings.CutPrefix(p, s.root)
	return ok && strings.HasPrefix(rel, "/") && strings.Count(rel, "/") == 1
}

// Changes is source.Source.Changes. An empty cursor is the first pass: the folder is listed. n is the page's
// size as the provider takes it — 100 when none is named, 2000 at most — on a first pass alone: a continuation
// answers what changed, as long as it is. Every page of a listing — the first pass's, or the one a cursor the
// provider invalidated starts again inside the same call — answers its cursor in the envelope of a listing
// (source.WrapListing): the provider's own inside it, and whether the listing ends with the page. The other
// pages answer the provider's cursor, to hand back to list_folder/continue.
func (s *src) Changes(ctx context.Context, cursor string, n int) ([]source.Change, string, error) {
	if n <= 0 {
		n = 100
	}
	if n > maxPage {
		n = maxPage
	}
	// UnwrapListing answers the inner cursor, then whether the listing ends with the page that gave it, then whether
	// the cursor carried the envelope at all.
	inner, _, last, listing := source.UnwrapListing(cursor)
	if inner == "" {
		return s.list(ctx, listArg{Path: s.root, Limit: n})
	}
	out, err := s.page(ctx, "/files/list_folder/continue", continueArg{Cursor: inner})
	var se *statusError
	if errors.As(err, &se) && se.reset {
		// The provider invalidated the cursor: the listing starts again from the folder.
		return s.list(ctx, listArg{Path: s.root, Limit: n})
	}
	if err != nil {
		return nil, "", err
	}
	if listing && !last {
		return out.changes(s), source.WrapListing(out.Cursor, false, !out.HasMore), nil
	}
	return out.changes(s), out.Cursor, nil
}

// list reads the first page of the folder's listing; its cursor is the listing's, in the envelope.
func (s *src) list(ctx context.Context, a listArg) ([]source.Change, string, error) {
	out, err := s.page(ctx, "/files/list_folder", a)
	if err != nil {
		return nil, "", err
	}
	return out.changes(s), source.WrapListing(out.Cursor, true, !out.HasMore), nil
}

func (s *src) page(ctx context.Context, p string, body any) (page, error) {
	var out page
	if err := s.rpc(ctx, p, body, &out); err != nil {
		return page{}, err
	}
	if out.Cursor == "" {
		return page{}, fmt.Errorf("%w: no cursor in the answer", source.ErrRefused)
	}
	return out, nil
}

// Fetch is source.Source.Fetch: the file's metadata — the size and the filters asked there, before a byte
// flows — then its bytes. A file gone, outside the folder, or one the connection takes not — a type its filter
// leaves out, as the listing leaves it — is source.ErrUnknownFile; one over the bound source.ErrTooLarge.
func (s *src) Fetch(ctx context.Context, ref source.Ref) (io.ReadCloser, source.Facts, error) {
	p := ref.ExternalID
	if !file(p) || !s.inRoot(p) {
		return nil, source.Facts{}, source.ErrUnknownFile
	}
	var m metadata
	err := s.rpc(ctx, "/files/get_metadata", pathArg{Path: p}, &m)
	if err != nil {
		return nil, source.Facts{}, err
	}
	if m.Size > s.max {
		return nil, source.Facts{}, source.ErrTooLarge
	}
	ch, ok := m.change()
	if !ok || m.PathLower != p || !s.opts.Takes(octetStream) {
		return nil, source.Facts{}, source.ErrUnknownFile
	}
	arg, ok := headerArg(pathArg{Path: p})
	if !ok {
		return nil, source.Facts{}, source.ErrRefused
	}
	res, err := s.open(ctx, contentBase+"/files/download", nil, arg)
	if err != nil {
		return nil, source.Facts{}, err
	}
	if res.ContentLength > s.max {
		_ = res.Body.Close()
		return nil, source.Facts{}, source.ErrTooLarge
	}
	return res.Body, source.Facts{Name: ch.Name, MediaType: octetStream, Size: m.Size, ModifiedAt: ch.ModifiedAt}, nil
}

// headerArg is the value of the Dropbox-API-Arg header: the argument as JSON made HTTP-header safe — the
// character 0x7F and every character that is not ASCII written as JSON-style \uXXXX escapes, two of them for a
// character outside the BMP. The provider's page on the encoding of JSON arguments asks it of the header
// (https://www.dropbox.com/developers/reference/json-encoding, read on 2026-12-21); the RPC bodies stay as
// encoding/json writes them.
func headerArg(v any) (string, bool) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", false
	}
	var out strings.Builder
	out.Grow(len(b))
	for _, r := range string(b) {
		switch {
		case r <= 0x7E:
			out.WriteRune(r)
		case r <= 0xFFFF:
			_, _ = fmt.Fprintf(&out, `\u%04x`, r)
		default:
			r -= 0x10000
			_, _ = fmt.Fprintf(&out, `\u%04x\u%04x`, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		}
	}
	return out.String(), true
}

// The provider's resources, the fields read alone.
type (
	listArg struct {
		Path                   string `json:"path"`
		Recursive              bool   `json:"recursive"`
		Limit                  int    `json:"limit,omitempty"`
		IncludeDeleted         bool   `json:"include_deleted"`
		IncludeNonDownloadable bool   `json:"include_non_downloadable_files"`
	}
	continueArg struct {
		Cursor string `json:"cursor"`
	}
	pathArg struct {
		Path string `json:"path"`
	}
	page struct {
		Entries []metadata `json:"entries"`
		Cursor  string     `json:"cursor"`
		HasMore bool       `json:"has_more"`
	}
)

// changes maps the page's entries the connection takes: a file and a deletion; a folder is no row.
func (p *page) changes(s *src) []source.Change {
	changes := []source.Change{}
	for i := range p.Entries {
		m := &p.Entries[i]
		if m.Tag == "deleted" {
			if m.PathLower != "" {
				changes = append(changes, source.Change{ExternalID: m.PathLower, Name: m.Name, Path: m.PathLower, Deleted: true})
			}
			continue
		}
		ch, ok := m.change()
		if !ok || !s.opts.Takes(octetStream) || m.Size > s.max || !s.inRoot(m.PathLower) {
			continue
		}
		changes = append(changes, ch)
	}
	return changes
}

type metadata struct {
	Tag            string `json:".tag"`
	Name           string `json:"name"`
	PathLower      string `json:"path_lower"`
	ID             string `json:"id"`
	ServerModified string `json:"server_modified"`
	Rev            string `json:"rev"`
	Size           int64  `json:"size"`
	ContentHash    string `json:"content_hash"`
	// IsDownloadable is nil where the provider leaves it out: true by its default.
	IsDownloadable *bool `json:"is_downloadable"`
}

// change maps a file's metadata to a change — its id the path, its hash the provider's content_hash; a folder,
// a file that is not downloadable or one without a path is no row.
func (m *metadata) change() (source.Change, bool) {
	if m.Tag != "file" || m.PathLower == "" || !m.downloadable() {
		return source.Change{}, false
	}
	return source.Change{ExternalID: m.PathLower, Name: m.Name, Path: m.PathLower, MediaType: octetStream,
		Size: m.Size, Hash: m.ContentHash, ModifiedAt: m.modifiedAt()}, true
}

func (m *metadata) downloadable() bool { return m.IsDownloadable == nil || *m.IsDownloadable }

// modifiedAt is server_modified: the last time the file was modified on Dropbox — client_modified is set by the
// desktop client and verified by nobody, the spec says.
func (m *metadata) modifiedAt() time.Time {
	t, err := time.Parse(timeLayout, m.ServerModified)
	if err != nil {
		return time.Time{}
	}
	return t
}

// statusError is what the provider answered that is not an answer: the status and the two tags the source
// reads of the body — never the body itself, which can carry a file's name. 401 is the credential's refusal; a
// path that is not there is the file's; every other status is a refusal now.
type statusError struct {
	Code     int
	notFound bool
	reset    bool
}

func (e *statusError) Error() string { return "the provider answered " + strconv.Itoa(e.Code) }

// Status is the code the provider answered, for source.ClassOf.
func (e *statusError) Status() int { return e.Code }

func (e *statusError) Unwrap() error {
	switch {
	case e.notFound:
		return source.ErrUnknownFile
	case e.Code == http.StatusUnauthorized:
		return source.ErrCredential
	default:
		return source.ErrRefused
	}
}

// refusal reads the two tags of an error's body — error_summary starts with the tag: path/not_found, reset.
func refusal(b []byte) (notFound, reset bool) {
	var e struct {
		Summary string `json:"error_summary"`
	}
	if json.Unmarshal(b, &e) != nil {
		return false, false
	}
	return strings.HasPrefix(e.Summary, notFoundTag), strings.HasPrefix(e.Summary, resetTag)
}

// rpc reads one RPC answer as JSON: POST to the RPC host, the argument the body.
func (s *src) rpc(ctx context.Context, p string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return source.ErrRefused
	}
	res, err := s.open(ctx, rpcBase+p, b, "")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if json.NewDecoder(io.LimitReader(res.Body, jsonBound)).Decode(out) != nil {
		return fmt.Errorf("%w: the answer is not in the provider's shape", source.ErrRefused)
	}
	return nil
}

// open is one POST with the access token. A 401 drops the token — it ran out between two requests, or was
// revoked — and asks again: the second refusal is the credential's.
func (s *src) open(ctx context.Context, u string, body []byte, arg string) (*http.Response, error) {
	res, err := s.send(ctx, u, body, arg)
	var se *statusError
	if errors.As(err, &se) && se.Code == http.StatusUnauthorized && !se.notFound {
		s.token.Drop()
		res, err = s.send(ctx, u, body, arg)
	}
	return res, err
}

func (s *src) send(ctx context.Context, u string, body []byte, arg string) (*http.Response, error) {
	at, err := s.token.Token(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the grant's own error, worded under the endpoint's status, wrapping the source's sentinel
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, source.ErrRefused
	}
	req.Header.Set("Authorization", "Bearer "+at)
	if arg != "" {
		req.Header.Set("Dropbox-API-Arg", arg)
	} else {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, &source.TransportError{Err: err}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, errBound))
		_ = res.Body.Close()
		notFound, reset := refusal(b)
		return nil, &statusError{Code: res.StatusCode, notFound: notFound, reset: reset}
	}
	return res, nil
}

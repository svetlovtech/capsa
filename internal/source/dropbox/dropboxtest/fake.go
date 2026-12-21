// Package dropboxtest is the fake of the Dropbox API for a test: the listing of a folder and its continuation,
// a file's metadata and bytes, and the token exchange — each in the provider's own shape, on an
// httptest.Server on the loopback. The client it answers carries the provider's documented hosts to the server
// alone: a request to any other host fails before the network, so a test never leaves the loopback.
// Signature is the webhook's — an HMAC-SHA256 of a body under an application's secret, as the provider signs it.
package dropboxtest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
)

// Metadata is a file, a folder or a deletion as the provider's Metadata says it: Tag is the .tag.
type Metadata struct {
	Tag            string `json:".tag"`
	Name           string `json:"name,omitempty"`
	PathLower      string `json:"path_lower,omitempty"`
	PathDisplay    string `json:"path_display,omitempty"`
	ID             string `json:"id,omitempty"`
	ServerModified string `json:"server_modified,omitempty"`
	Rev            string `json:"rev,omitempty"`
	Size           int64  `json:"size,omitempty"`
	ContentHash    string `json:"content_hash,omitempty"`
	// IsDownloadable is nil where the provider leaves it out: true by its default.
	IsDownloadable *bool `json:"is_downloadable,omitempty"`
}

// FileMeta is a file's metadata as the listing answers it: the path lower-cased, the id as given.
func FileMeta(id, pathLower string, size int64, contentHash string) Metadata {
	return Metadata{Tag: "file", Name: pathLower[strings.LastIndex(pathLower, "/")+1:], PathLower: pathLower,
		PathDisplay: pathLower, ID: id, ServerModified: "2026-12-20T10:00:00Z", Rev: "0123abcdef0", Size: size,
		ContentHash: contentHash}
}

// Deleted is a deletion: the path alone, no id.
func Deleted(pathLower string) Metadata {
	return Metadata{Tag: "deleted", Name: pathLower[strings.LastIndex(pathLower, "/")+1:], PathLower: pathLower,
		PathDisplay: pathLower}
}

// Folder is a folder of the listing: no row.
func Folder(pathLower string) Metadata {
	return Metadata{Tag: "folder", Name: pathLower[strings.LastIndex(pathLower, "/")+1:], PathLower: pathLower,
		PathDisplay: pathLower, ID: "id:folder-" + pathLower}
}

// Page is what the listing and its continuation answer. Status, when not 0, is what the route answers instead
// of the page; Reset makes a continuation answer the invalidated cursor's refusal.
type Page struct {
	Entries []Metadata
	Cursor  string
	HasMore bool
	Status  int
	Reset   bool
}

// File is a file whose metadata and bytes are asked for: by path_lower.
type File struct {
	Meta  Metadata
	Bytes []byte
}

// Fake is the server. Its maps are set before the first request and read after the last: the calls are a log of
// what the source asked, one line a request.
type Fake struct {
	URL   string
	srv   *httptest.Server
	mu    sync.Mutex
	list  map[string]Page
	pages map[string]Page
	files map[string]File

	tokenStatus int
	status      int
	token       string
	tokenN      int
	calls       []string
	args        []string
	badAuth     int
}

// New starts a fake with nothing listed and no file.
func New() *Fake {
	f := &Fake{list: map[string]Page{}, pages: map[string]Page{}, files: map[string]File{}, token: "at-1"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth2/token", f.tokenExchange)
	mux.HandleFunc("POST /2/files/list_folder", f.listing)
	mux.HandleFunc("POST /2/files/list_folder/continue", f.continuation)
	mux.HandleFunc("POST /2/files/get_metadata", f.metadata)
	mux.HandleFunc("POST /2/files/download", f.download)
	f.srv = httptest.NewServer(mux)
	f.URL = f.srv.URL
	return f
}

// Close stops the server.
func (f *Fake) Close() { f.srv.Close() }

// SetList sets the page the listing of the folder root answers.
func (f *Fake) SetList(root string, p Page) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list[root] = p
}

// SetPages sets the pages of the continuation, by the cursor asked.
func (f *Fake) SetPages(pages map[string]Page) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pages = pages
}

// SetFiles sets the files whose metadata and bytes are asked, by path_lower.
func (f *Fake) SetFiles(files map[string]File) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files = files
}

// Refuse makes the token endpoint, the API's routes, or both answer the status: 0 keeps a route's own answer.
func (f *Fake) Refuse(token, api int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokenStatus, f.status = token, api
}

// SetToken makes the provider answer another access token: the one a source keeps in memory is the old one.
func (f *Fake) SetToken(tok string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = tok
}

// Calls answers the log: one line a request, the method, the route and the argument asked.
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// APIArgs answers the Dropbox-API-Arg headers of the downloads as they came.
func (f *Fake) APIArgs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.args...)
}

// TokenCalls is how many times the access token was asked for.
func (f *Fake) TokenCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tokenN
}

// BadAuth is how many API requests came without the access token.
func (f *Fake) BadAuth() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.badAuth
}

func (f *Fake) log(line string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, line)
}

func write(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// refusal answers a file's error as the provider does: 409, the summary the tag — the source reads the tag.
func refusal(w http.ResponseWriter, summary string) {
	tag := summary
	if inner, ok := strings.CutPrefix(summary, "path/"); ok {
		tag = inner
	}
	write(w, http.StatusConflict, `{"error_summary":"`+summary+`/.","error":{".tag":"`+tag+`"}}`)
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (f *Fake) tokenExchange(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil || r.Method != http.MethodPost {
		write(w, http.StatusBadRequest, `{"error":"invalid_request"}`)
		return
	}
	f.log("POST /oauth2/token " + formKeys(body))
	f.mu.Lock()
	status, tok := f.tokenStatus, f.token
	f.tokenN++
	f.mu.Unlock()
	if status != 0 {
		write(w, status, `{"error":"invalid_grant"}`)
		return
	}
	write(w, http.StatusOK, `{"access_token":"`+tok+`","expires_in":14400,"token_type":"bearer"}`)
}

// api is what every route of the API asks first: the bearer of the access token, and a refusal the test set.
// It answers false with the answer written.
func (f *Fake) api(w http.ResponseWriter, r *http.Request) bool {
	f.mu.Lock()
	token, status := f.token, f.status
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+token {
		f.mu.Lock()
		f.badAuth++
		f.mu.Unlock()
		write(w, http.StatusUnauthorized, `{"error_summary":"invalid_access_token/.","error":{".tag":"invalid_access_token"}}`)
		return false
	}
	if status != 0 {
		write(w, status, `{"error_summary":"other/.","error":{".tag":"other"}}`)
		return false
	}
	return true
}

func (f *Fake) answer(w http.ResponseWriter, line string, p Page, found bool) {
	f.log(line)
	if !found {
		refusal(w, "path/not_found")
		return
	}
	if p.Reset {
		refusal(w, "reset")
		return
	}
	if p.Status != 0 {
		write(w, p.Status, `{"error_summary":"other/.","error":{".tag":"other"}}`)
		return
	}
	b, _ := json.Marshal(struct {
		Entries []Metadata `json:"entries"`
		Cursor  string     `json:"cursor"`
		HasMore bool       `json:"has_more"`
	}{p.Entries, p.Cursor, p.HasMore})
	write(w, http.StatusOK, string(b))
}

func body[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil || json.Unmarshal(b, &v) != nil {
		write(w, http.StatusBadRequest, `{"error_summary":"bad_request/.","error":{".tag":"other"}}`)
		return v, false
	}
	return v, true
}

type arg struct {
	Path   string `json:"path"`
	Cursor string `json:"cursor"`
}

func (f *Fake) listed(pages map[string]Page, key string) (Page, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, found := pages[key]
	return p, found
}

func (f *Fake) listing(w http.ResponseWriter, r *http.Request) {
	if !f.api(w, r) {
		return
	}
	a, ok := body[arg](w, r)
	if !ok {
		return
	}
	p, found := f.listed(f.list, a.Path)
	f.answer(w, "POST /2/files/list_folder path="+a.Path, p, found)
}

func (f *Fake) continuation(w http.ResponseWriter, r *http.Request) {
	if !f.api(w, r) {
		return
	}
	a, ok := body[arg](w, r)
	if !ok {
		return
	}
	p, found := f.listed(f.pages, a.Cursor)
	f.answer(w, "POST /2/files/list_folder/continue cursor="+a.Cursor, p, found)
}

func (f *Fake) metadata(w http.ResponseWriter, r *http.Request) {
	if !f.api(w, r) {
		return
	}
	a, ok := body[arg](w, r)
	if !ok {
		return
	}
	f.log("POST /2/files/get_metadata path=" + a.Path)
	f.mu.Lock()
	file, found := f.files[a.Path]
	f.mu.Unlock()
	if !found {
		refusal(w, "path/not_found")
		return
	}
	write(w, http.StatusOK, jsonOf(file.Meta))
}

func (f *Fake) download(w http.ResponseWriter, r *http.Request) {
	if !f.api(w, r) {
		return
	}
	header := r.Header.Get("Dropbox-API-Arg")
	f.mu.Lock()
	f.args = append(f.args, header)
	f.mu.Unlock()
	// The provider's rule of the header — its page on the encoding of JSON arguments: ASCII alone, 0x7F and
	// what is not ASCII as \uXXXX. Another is an argument refused.
	for i := 0; i < len(header); i++ {
		if header[i] > 0x7E {
			write(w, http.StatusBadRequest, `{"error_summary":"bad_request/.","error":{".tag":"other"}}`)
			return
		}
	}
	var a arg
	if json.Unmarshal([]byte(r.Header.Get("Dropbox-API-Arg")), &a) != nil {
		write(w, http.StatusBadRequest, `{"error_summary":"bad_request/.","error":{".tag":"other"}}`)
		return
	}
	f.log("POST /2/files/download path=" + a.Path)
	f.mu.Lock()
	file, found := f.files[a.Path]
	f.mu.Unlock()
	if !found {
		refusal(w, "path/not_found")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Dropbox-API-Result", jsonOf(file.Meta))
	_, _ = w.Write(file.Bytes)
}

// formKeys names a form's keys with their values, but a value the word «secret» or «token» is in the name of
// is left out: the log of a test's fake carries no credential either.
func formKeys(body []byte) string {
	v, err := url.ParseQuery(string(body))
	if err != nil {
		return "an unreadable form"
	}
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if strings.Contains(k, "secret") || strings.Contains(k, "token") {
			parts = append(parts, k)
			continue
		}
		parts = append(parts, k+"="+v.Get(k))
	}
	return strings.Join(parts, " ")
}

// Signature is the webhook's header for a body: the hex HMAC-SHA256 of the body under the application's secret.
func Signature(appSecret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(appSecret))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// ErrForeignHost is the client's refusal of a request to a host that is not the provider's.
var ErrForeignHost = errors.New("dropboxtest: a host that is not the provider's")

// Client answers the client a test hands a source: the provider's two hosts go to the fake's server, and any
// other host is refused before the network.
func Client(f *Fake) *http.Client {
	return &http.Client{Transport: &transport{f}}
}

type transport struct{ f *Fake }

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	switch r.URL.Host {
	case "api.dropboxapi.com", "content.dropboxapi.com":
	default:
		return nil, ErrForeignHost
	}
	u := *r.URL
	u.Scheme, u.Host = "http", strings.TrimPrefix(t.f.URL, "http://")
	out := r.Clone(r.Context())
	out.URL = &u
	out.Host = u.Host
	res, err := http.DefaultTransport.RoundTrip(out)
	if err != nil {
		return nil, fmt.Errorf("dropboxtest: to the fake: %w", err)
	}
	return res, nil
}

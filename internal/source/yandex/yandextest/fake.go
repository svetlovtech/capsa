// Package yandextest is the fake of the Yandex Disk API for a test: a folder's listing paged by limit and
// offset, a file's meta-information, its download link and its bytes, and the token exchange — each in the
// provider's own shape, on an httptest.Server on the loopback. The client it answers carries the provider's
// documented hosts — the API's, the token endpoint's and the storage host a download redirects to — to the
// server alone: a request to any other host fails before the network, so a test never leaves the loopback.
package yandextest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/source"
)

// HostHeader carries, to the server, the host a request was sent to once its storage address is mapped to
// the fake's: a handler reads it to know it was reached by the download's redirect.
const HostHeader = "X-Yandextest-Host"

// Resource is a file or a folder as the provider's Resource says it; Modified is the modified time as it comes.
type Resource struct {
	Name     string `json:"name,omitempty"`
	Path     string `json:"path"`
	Type     string `json:"type"`
	MimeType string `json:"mime_type,omitempty"`
	Size     int64  `json:"size,omitempty"`
	MD5      string `json:"md5,omitempty"`
	Modified string `json:"modified,omitempty"`
}

// File is a file of the listing, by its path as the provider writes it — disk:/… — its size and its md5.
func File(path string, size int64, md5 string) Resource {
	return Resource{Path: path, Type: "file", Name: path[strings.LastIndex(path, "/")+1:], Size: size, MD5: md5,
		Modified: "2026-12-20T10:00:00+03:00"}
}

// Folder is a folder of the listing: no row.
func Folder(path string) Resource {
	return Resource{Path: path, Type: "dir", Name: path[strings.LastIndex(path, "/")+1:]}
}

// Modified sets a resource's modified time.
func Modified(r Resource, modified string) Resource { //nolint:gocritic // a fluent setter of a fixture: the value in, the value out, shared by nobody
	r.Modified = modified
	return r
}

// Mime sets a file's media type.
func Mime(r Resource, mimeType string) Resource { //nolint:gocritic // a fluent setter of a fixture: the value in, the value out, shared by nobody
	r.MimeType = mimeType
	return r
}

// Fake is the server. Its maps are set before the first request and read after the last: the calls are a log
// of what the source asked, one line a request.
type Fake struct {
	URL   string
	srv   *httptest.Server
	mu    sync.Mutex
	root  string
	items []Resource
	files map[string][]byte
	// token is the access token the API takes, and the one the exchange answers; empty takes any.
	token       string
	tokenStatus int
	apiStatus   int
	calls       []string
	tokenCalls  int
	badAuth     int
	// redirect is the host /dl/ answers a 302 to instead of the bytes: the storage host the reference names,
	// or another a test names — the plain scheme too, by the scheme the 302 is sent with.
	redirect     string
	redirectHTTP bool
	// mispage makes the listing answer an offset other than the one asked.
	mispage bool
	// pause is the time between two chunks of a file's body.
	pause time.Duration
	// storageCalls and storageAuth count the requests the storage host answered, and those of it that
	// carried an Authorization header — which the storage address needs not.
	storageCalls int
	storageAuth  int
}

// New starts a fake with nothing listed and no file: every access token is taken.
func New() *Fake {
	f := &Fake{files: map[string][]byte{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", f.tokenExchange)
	mux.HandleFunc("GET /v1/disk/resources", f.resources)
	mux.HandleFunc("GET /v1/disk/resources/download", f.download)
	mux.HandleFunc("GET /dl/", f.bytes)
	f.srv = httptest.NewServer(mux)
	f.URL = f.srv.URL
	return f
}

// Close stops the server.
func (f *Fake) Close() { f.srv.Close() }

// SetRoot sets the folder the listing answers and its resources — files and folders, in any order: the fake
// orders them as the provider does, folders first and the files by the modified time, ascending.
func (f *Fake) SetRoot(root string, items ...Resource) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.root, f.items = root, items
}

// SetFiles sets the files' bytes by their path; a file without bytes has no download link.
func (f *Fake) SetFiles(files map[string][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files = files
}

// SetToken makes the API take one access token alone and the exchange answer it.
func (f *Fake) SetToken(tok string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = tok
}

// RefuseToken makes the token endpoint answer the status.
func (f *Fake) RefuseToken(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokenStatus = status
}

// RefuseAPI makes the resources routes answer the status, with the provider's Error object.
func (f *Fake) RefuseAPI(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.apiStatus = status
}

// RedirectDownloads makes /dl/ answer 302 to the storage host, as the reference names; the bytes are then
// answered there alone. A host named is the one the 302 goes to instead.
func (f *Fake) RedirectDownloads(host ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.redirect = storageHostName
	if len(host) > 0 {
		f.redirect = host[0]
	}
}

// InsecureDownloads makes the download link and its 302 http, not https.
func (f *Fake) InsecureDownloads() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.redirectHTTP = true
}

// Mispage toggles the listing answering offset off by one from the one asked.
func (f *Fake) Mispage() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mispage = !f.mispage
}

// Trickle makes a file's body arrive in chunks with the pause between them.
func (f *Fake) Trickle(pause time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pause = pause
}

// StorageCalls is how many requests the storage host answered, and how many of them carried a token.
func (f *Fake) StorageCalls() (calls, withToken int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.storageCalls, f.storageAuth
}

// Calls is the log of the requests: the method, the path and the query, one line a request.
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// TokenCalls is how many exchanges were asked.
func (f *Fake) TokenCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tokenCalls
}

// BadAuth is how many requests carried a wrong authorization.
func (f *Fake) BadAuth() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.badAuth
}

func write(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// refused answers the provider's Error object under the status.
func refused(w http.ResponseWriter, status int, id string) {
	write(w, status, `{"message":"Отказ.","description":"Refused","error":"`+id+`"}`)
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (f *Fake) log(line string) {
	f.calls = append(f.calls, line)
}

// authorized says whether the request carries the OAuth token; a wrong one is answered 401 and counted.
func (f *Fake) authorized(w http.ResponseWriter, r *http.Request) bool {
	if f.token == "" || r.Header.Get("Authorization") == "OAuth "+f.token {
		return true
	}
	f.badAuth++
	f.log(r.Method + " " + r.URL.Path + " [401]")
	refused(w, http.StatusUnauthorized, "UnauthorizedError")
	return false
}

func (f *Fake) tokenExchange(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokenCalls++
	f.log("POST /token")
	if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "refresh_token" {
		write(w, http.StatusBadRequest, `{"error":"invalid_request"}`)
		return
	}
	if f.tokenStatus != 0 {
		write(w, f.tokenStatus, `{"error":"invalid_grant"}`)
		return
	}
	write(w, http.StatusOK, jsonOf(map[string]any{"access_token": f.token, "refresh_token": "rt-2",
		"token_type": "bearer", "expires_in": 3600}))
}

// byModified orders folders first and the files by the modified time, ascending.
func byModified(items []Resource) []Resource {
	out := append([]Resource(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type == "dir"
		}
		return out[i].Modified < out[j].Modified
	})
	return out
}

// resources answers the meta-information of a folder — its listing paged by limit and offset — or of a file.
func (f *Fake) resources(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.authorized(w, r) {
		return
	}
	f.log(r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery)
	if f.apiStatus != 0 {
		refused(w, f.apiStatus, "DiskOperationError")
		return
	}
	p := r.URL.Query().Get("path")
	if p != f.root && p != strings.TrimPrefix(f.root, "disk:") {
		for _, it := range f.items {
			if it.Type == "file" && it.Path == p {
				write(w, http.StatusOK, jsonOf(it))
				return
			}
		}
		refused(w, http.StatusNotFound, "DiskNotFoundError")
		return
	}
	items := byModified(f.items)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	if offset > len(items) {
		offset = len(items)
	}
	end := min(offset+limit, len(items))
	if f.mispage {
		offset++
	}
	list := map[string]any{"sort": r.URL.Query().Get("sort"), "path": f.root, "limit": limit, "offset": offset,
		"total": len(items)}
	if len(items) > 0 {
		list["items"] = items[offset:end]
	}
	write(w, http.StatusOK, jsonOf(map[string]any{"_embedded": list, "path": f.root, "type": "dir", "name": "root"}))
}

// storageHostOf says whether a request was sent to the storage host, read off the header the transport set.
func storageHostOf(r *http.Request) bool {
	h := r.Header.Get(HostHeader)
	return h == "storage.yandex.net" || strings.HasSuffix(h, ".storage.yandex.net")
}

// download answers the file's download link: the fake's own address for its bytes, under the API's host.
func (f *Fake) download(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.authorized(w, r) {
		return
	}
	f.log(r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery)
	if f.apiStatus != 0 {
		refused(w, f.apiStatus, "DiskOperationError")
		return
	}
	p := r.URL.Query().Get("path")
	if _, ok := f.files[p]; !ok {
		refused(w, http.StatusNotFound, "DiskNotFoundError")
		return
	}
	scheme := "https://"
	if f.redirectHTTP {
		scheme = "http://"
	}
	write(w, http.StatusOK, jsonOf(map[string]any{"href": scheme + "cloud-api.yandex.net/dl/" + url.PathEscape(p),
		"method": "GET", "templated": false}))
}

// bytes answers a file's bytes by its path, under /dl/ — at once, or by a 302 to the storage host first.
func (f *Fake) bytes(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	host := "api"
	if storageHostOf(r) {
		host = "storage"
		f.storageCalls++
		if r.Header.Get("Authorization") != "" {
			f.storageAuth++
		}
	}
	f.log(r.Method + " " + r.URL.Path + " @" + host)
	if f.redirect != "" && host == "api" {
		scheme := "https://"
		if f.redirectHTTP {
			scheme = "http://"
		}
		w.Header().Set("Location", scheme+f.redirect+r.URL.Path)
		w.WriteHeader(http.StatusFound)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/dl/")
	if unescaped, err := url.PathUnescape(p); err == nil {
		p = unescaped
	}
	b, ok := f.files[p]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	if f.pause <= 0 {
		_, _ = w.Write(b)
		return
	}
	// A body in chunks with a pause between them: the headers are long answered while it still flows.
	for len(b) > 0 {
		k := min(5, len(b))
		_, _ = w.Write(b[:k])
		b = b[k:]
		w.(http.Flusher).Flush()
		time.Sleep(f.pause)
	}
}

// ErrForeignHost is the client's refusal of a request to a host that is not the provider's.
var ErrForeignHost = errors.New("yandextest: a host that is not the provider's")

// storageHostName is the host the reference names for a download's redirect.
const storageHostName = "storage.yandex.net"

// Client answers the client a test hands a source: of the shape of the one a source builds for itself
// (source.NewClient), its transport carrying the provider's hosts — the API's, the token endpoint's and the
// storage host's — to the fake's server, and refusing any other host before the network. A redirect is not
// followed by this client: the source follows the download's by its own copy, and the fake answers the 302.
func Client(f *Fake) *http.Client {
	c := source.NewClient()
	c.Transport = &transport{f: f, inner: c.Transport}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

type transport struct {
	f     *Fake
	inner http.RoundTripper
}

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	switch {
	case r.URL.Host == "cloud-api.yandex.net", r.URL.Host == "oauth.yandex.com":
	case r.URL.Host == storageHostName || strings.HasSuffix(r.URL.Host, "."+storageHostName):
	default:
		return nil, ErrForeignHost
	}
	u := *r.URL
	u.Scheme, u.Host = "http", strings.TrimPrefix(t.f.URL, "http://")
	out := r.Clone(r.Context())
	out.URL = &u
	out.Host = u.Host
	out.Header.Set(HostHeader, r.URL.Host)
	res, err := t.inner.RoundTrip(out)
	if err != nil {
		return nil, fmt.Errorf("yandextest: to the fake: %w", err)
	}
	return res, nil
}

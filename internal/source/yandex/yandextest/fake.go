// Package yandextest is the fake of the Yandex Disk API for a test: a folder's listing paged by limit and
// offset, a file's meta-information, its download link and its bytes, and the token exchange — each in the
// provider's own shape, on an httptest.Server on the loopback. The client it answers carries the provider's
// documented hosts to the server alone: a request to any other host fails before the network, so a test never
// leaves the loopback.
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
)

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
	list := map[string]any{"sort": r.URL.Query().Get("sort"), "path": f.root, "limit": limit, "offset": offset,
		"total": len(items)}
	if len(items) > 0 {
		list["items"] = items[offset:end]
	}
	write(w, http.StatusOK, jsonOf(map[string]any{"_embedded": list, "path": f.root, "type": "dir", "name": "root"}))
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
	write(w, http.StatusOK, jsonOf(map[string]any{"href": "https://cloud-api.yandex.net/dl/" + url.PathEscape(p),
		"method": "GET", "templated": false}))
}

// bytes answers a file's bytes by its path, under /dl/.
func (f *Fake) bytes(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log(r.Method + " " + r.URL.Path)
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
	_, _ = w.Write(b)
}

// ErrForeignHost is the client's refusal of a request to a host that is not the provider's.
var ErrForeignHost = errors.New("yandextest: a host that is not the provider's")

// Client answers the client a test hands a source: the provider's two hosts go to the fake's server, and any
// other host is refused before the network. A redirect is not followed: the fake answers the bytes itself.
func Client(f *Fake) *http.Client {
	return &http.Client{Transport: &transport{f}, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

type transport struct{ f *Fake }

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	switch r.URL.Host {
	case "cloud-api.yandex.net", "oauth.yandex.com":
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
		return nil, fmt.Errorf("yandextest: to the fake: %w", err)
	}
	return res, nil
}

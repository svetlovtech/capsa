// Package gdrivetest is the fake of the Google Drive API for a test: the changes' pages, the listing of a folder,
// a file's metadata and media, and the token exchange — each in the provider's own shape, on an httptest.Server
// on the loopback. The client it answers carries the provider's documented hosts to the server alone: a request
// to any other host fails before the network, so a test never leaves the loopback.
package gdrivetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// File is a file as the provider's File resource says it; Size is the resource's string.
type File struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	MimeType string   `json:"mimeType"`
	Size     string   `json:"size,omitempty"`
	MD5      string   `json:"md5Checksum,omitempty"`
	Modified string   `json:"modifiedTime,omitempty"`
	Parents  []string `json:"parents,omitempty"`
	Trashed  bool     `json:"trashed,omitempty"`
	Link     string   `json:"webViewLink,omitempty"`
}

// Entry is one line of a page of changes.
type Entry struct {
	FileID     string `json:"fileId"`
	Removed    bool   `json:"removed,omitempty"`
	File       *File  `json:"file,omitempty"`
	Time       string `json:"time,omitempty"`
	ChangeType string `json:"changeType,omitempty"`
}

// Page is a page of the change log, by the page token it answers. Status, when not 0, is what the page answers
// instead of its changes.
type Page struct {
	Changes []Entry
	// Next is nextPageToken: another page stands after this one.
	Next string
	// NewStart is newStartPageToken: the token to keep for the next pass.
	NewStart string
	Status   int
}

// ListPage is a page of the listing of a folder, by the page token it answers — "" the first.
type ListPage struct {
	Files []File
	Next  string
}

// Fake is the server. Its maps are set before the first request and read after the last: the calls are a log
// of what the source asked, one line a request.
type Fake struct {
	URL   string
	srv   *httptest.Server
	mu    sync.Mutex
	start string

	pages map[string]Page
	list  map[string]ListPage
	files map[string]File
	media map[string][]byte

	// tokenStatus, when not 0, is what the token endpoint answers.
	tokenStatus int
	// status, when not 0, is what every route of the API answers.
	status  int
	token   string
	tokenN  int
	calls   []string
	badAuth int

	// manner is how the API's routes answer once the bearer was checked; Answers unless a test set another.
	manner Manner
}

// New starts a fake with an empty change log: the start page token is start.
func New(start string) *Fake {
	f := &Fake{start: start, pages: map[string]Page{}, list: map[string]ListPage{}, files: map[string]File{},
		media: map[string][]byte{}, token: "at-1"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", f.tokenExchange)
	mux.HandleFunc("GET /drive/v3/changes/startPageToken", f.startToken)
	mux.HandleFunc("GET /drive/v3/changes", f.changes)
	mux.HandleFunc("GET /drive/v3/files", f.listing)
	mux.HandleFunc("GET /drive/v3/files/{id}", f.file)
	f.srv = httptest.NewServer(mux)
	f.URL = f.srv.URL
	return f
}

// Close stops the server.
func (f *Fake) Close() { f.srv.Close() }

// SetPages sets the pages of the change log, by the page token.
func (f *Fake) SetPages(pages map[string]Page) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pages = pages
}

// SetList sets the pages of the folder's listing, by the page token.
func (f *Fake) SetList(pages map[string]ListPage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = pages
}

// SetFiles sets the files whose metadata and media are asked.
func (f *Fake) SetFiles(files map[string]File, media map[string][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files, f.media = files, media
}

// Refuse makes the token endpoint, the API's routes, or both answer the status: 0 keeps a route's own answer.
func (f *Fake) Refuse(token, api int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokenStatus, f.status = token, api
}

// Manner is how every route of the API answers once the bearer was checked: its own answer or the refusal Refuse
// set, no answer at all — the connection closed on the request, or the request held until the client gives up.
// The token endpoint answers as it does.
type Manner int

const (
	Answers Manner = iota
	Drops
	Stalls
)

// stallWait is how long the fake's client waits for the headers of a route that stalls: a source's client waits
// thirty seconds for its provider's, and a test waits a fraction of that.
const stallWait = 300 * time.Millisecond

// Manner sets how the API's routes answer; Answers is the fake's own.
func (f *Fake) Manner(m Manner) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.manner = m
}

func (f *Fake) mannerOf() Manner {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.manner
}

// SetToken makes the provider answer another access token: the one a source keeps in memory is the old one.
func (f *Fake) SetToken(tok string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = tok
}

// Calls answers the log: one line a request, the method, the path and the query.
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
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

func (f *Fake) tokenExchange(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil || r.Method != http.MethodPost {
		write(w, http.StatusBadRequest, `{"error":"invalid_request"}`)
		return
	}
	f.log("POST /token " + formKeys(body))
	f.mu.Lock()
	status, tok := f.tokenStatus, f.token
	f.tokenN++
	f.mu.Unlock()
	if status != 0 {
		write(w, status, `{"error":"invalid_grant"}`)
		return
	}
	write(w, http.StatusOK, `{"access_token":"`+tok+`","expires_in":3600,"token_type":"Bearer","scope":"drive.readonly"}`)
}

// api is what every route of the API asks first: the bearer of the access token, a refusal the test set and the
// manner the test set. It answers false with the answer written — or with none, where the manner is to give none.
func (f *Fake) api(w http.ResponseWriter, r *http.Request) bool {
	f.log(r.Method + " " + r.URL.RequestURI())
	if r.Header.Get("Authorization") != "Bearer "+f.tokenOf() {
		f.mu.Lock()
		f.badAuth++
		f.mu.Unlock()
		write(w, http.StatusUnauthorized, `{"error":{"code":401,"errors":[{"reason":"authError"}]}}`)
		return false
	}
	if m := f.mannerOf(); m != Answers {
		if m == Drops {
			if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = c.Close()
			}
		} else {
			// The request ends by the client's going away, which the server sees only while it reads: the body
			// is drained first. The fake's client bounds a stalling route (transport).
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}
		return false
	}
	if st := f.statusOf(); st != 0 {
		write(w, st, `{"error":{"code":`+strconv.Itoa(st)+`}}`)
		return false
	}
	return true
}

func (f *Fake) tokenOf() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.token
}

func (f *Fake) statusOf() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *Fake) startToken(w http.ResponseWriter, r *http.Request) {
	if !f.api(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	write(w, http.StatusOK, `{"startPageToken":"`+f.start+`"}`)
}

func (f *Fake) changes(w http.ResponseWriter, r *http.Request) {
	if !f.api(w, r) {
		return
	}
	pt := r.URL.Query().Get("pageToken")
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pages[pt]
	if !ok {
		write(w, http.StatusBadRequest, `{"error":{"code":400,"errors":[{"reason":"invalidPageToken"}]}}`)
		return
	}
	if p.Status != 0 {
		write(w, p.Status, `{"error":{"code":`+strconv.Itoa(p.Status)+`}}`)
		return
	}
	write(w, http.StatusOK, pageJSON(p))
}

func (f *Fake) listing(w http.ResponseWriter, r *http.Request) {
	if !f.api(w, r) {
		return
	}
	pt := r.URL.Query().Get("pageToken")
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.list[pt]
	if !ok {
		write(w, http.StatusBadRequest, `{"error":{"code":400,"errors":[{"reason":"invalidPageToken"}]}}`)
		return
	}
	write(w, http.StatusOK, listJSON(p))
}

func (f *Fake) file(w http.ResponseWriter, r *http.Request) {
	if !f.api(w, r) {
		return
	}
	id := r.PathValue("id")
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Query().Get("alt") == "media" {
		b, ok := f.media[id]
		if !ok {
			write(w, http.StatusNotFound, `{"error":{"code":404,"errors":[{"reason":"notFound"}]}}`)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(b)
		return
	}
	file, ok := f.files[id]
	if !ok {
		write(w, http.StatusNotFound, `{"error":{"code":404,"errors":[{"reason":"notFound"}]}}`)
		return
	}
	write(w, http.StatusOK, jsonOf(&file))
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

type pageJSONOut struct {
	Changes  []Entry `json:"changes"`
	NextPage string  `json:"nextPageToken,omitempty"`
	NewStart string  `json:"newStartPageToken,omitempty"`
	Kind     string  `json:"kind"`
}

func pageJSON(p Page) string {
	b, _ := json.Marshal(pageJSONOut{Changes: p.Changes, NextPage: p.Next, NewStart: p.NewStart, Kind: "drive#changeList"})
	return string(b)
}

type listJSONOut struct {
	Files []File `json:"files"`
	Next  string `json:"nextPageToken,omitempty"`
	Kind  string `json:"kind"`
}

func listJSON(p ListPage) string {
	b, _ := json.Marshal(listJSONOut{Files: p.Files, Next: p.Next, Kind: "drive#fileList"})
	return string(b)
}

func jsonOf(f *File) string {
	b, _ := json.Marshal(f)
	return string(b)
}

// ErrForeignHost is the client's refusal of a request to a host that is not the provider's.
var ErrForeignHost = errors.New("gdrivetest: a host that is not the provider's")

// Client answers the client a test hands a source: the provider's two hosts go to the fake's server, and any
// other host is refused before the network. A route that stalls ends as one does for a source's client — by the
// client's giving up, here after stallWait — never by the handler's answering.
func Client(f *Fake) *http.Client {
	return &http.Client{Transport: &transport{f}}
}

type transport struct{ f *Fake }

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	switch r.URL.Host {
	case "www.googleapis.com", "oauth2.googleapis.com":
	default:
		return nil, ErrForeignHost
	}
	u := *r.URL
	u.Scheme, u.Host = "http", strings.TrimPrefix(t.f.URL, "http://")
	out := r.Clone(r.Context())
	out.URL = &u
	out.Host = u.Host
	if t.f.mannerOf() == Stalls {
		ctx, cancel := context.WithTimeout(r.Context(), stallWait)
		defer cancel()
		out = out.Clone(ctx)
	}
	res, err := http.DefaultTransport.RoundTrip(out)
	if err != nil {
		return nil, fmt.Errorf("gdrivetest: to the fake: %w", err)
	}
	return res, nil
}

package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/service"
)

// watchDoor is a server's import door as a test stands it: it reads every archive whole, keeps what each
// carried — the names in order, and for a path its bytes — and the query it came with, and answers as the
// test says. What it keeps is read after close.
type watchDoor struct {
	mu       sync.Mutex
	status   int // 0: 200 and a complete document
	detail   string
	answer   func(created int) string
	hits     int
	archives [][]string
	held     []map[string]string
	queries  []string
	// asks is every request the door had, by any route: a pass held before it asks nothing.
	asks int
	// sources is what the door was asked as a Document's source — files/<sha256> in an archive — under its
	// name: stored by its hash, and no concept.
	sources map[string]string
	// The store's side: what the base holds (a concept's file under its name), the change feed's rows
	// and its head, the queries the feed and the export were asked with, and a status they answer
	// when one is set — 0 is 200.
	store   map[string]string
	rows    []change
	head    int64
	feeds   []string
	exports []string
	own     int
	// vers is the version each file stands at in the store, as a feed's row names it; puts is what the
	// concept's door was asked — a file's content and the version it expected — and putRefuse, when
	// set, is the status it answers.
	vers      map[string]int
	puts      []doorPut
	putRefuse int
	// moved, when set, is the number of the base's move into a database of its own: the export's door
	// refuses a cursor below it, as the route does.
	moved int64
	// files is what the file's door was asked, in order: a path, the type it came with and its bytes.
	// fileRefuse, by a path, is the status that door answers; a path it does not name is stored — the
	// base holds a file for the concept, as the door's text became it — and has a row in the feed.
	files      []doorFile
	fileRefuse map[string]int
	// trash is the base's trash, the newest deletion first, as a test fills it: the listing answers it, a
	// page of trashPage paths when one is set, else of the limit asked; trashAsks is what it was asked.
	trash     []string
	trashPage int
	trashAsks []string
	// trashDown, by the number of an ask of the listing — the first is 1 — is what asks the door refuses
	// with 503: the door is away, or stops before the listing's last page.
	trashDown map[int]bool
	// exportDown, by the number of an ask of the export — the first is 1 — is what asks the door refuses
	// with 503, as a server away does; the feed answers as it always does.
	exportDown map[int]bool
}

// doorFile is one request of the file's door as the stand read it.
type doorFile struct {
	name, ctype, data string
}

// file is the file's door: the whole body is the source's bytes.
func (d *watchDoor) file(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/bundles/kb/files/"), "/")
	for i, part := range parts {
		parts[i], _ = url.PathUnescape(part)
	}
	name := strings.Join(parts, "/")
	d.mu.Lock()
	d.files = append(d.files, doorFile{name: name, ctype: r.Header.Get("Content-Type"), data: string(data)})
	status := http.StatusCreated
	if refused, ok := d.fileRefuse[name]; ok {
		status = refused
	}
	if status == http.StatusCreated {
		if d.store == nil {
			d.store = map[string]string{}
		}
		if d.vers == nil {
			d.vers = map[string]int{}
		}
		concept := strings.TrimSuffix(name, path.Ext(name)) + ".md"
		d.store[concept] = "---\ntype: Document\n---\n# Read from " + name + "\n\n" + name + "\n"
		d.vers[concept]++
		d.head++
		d.rows = append(d.rows, change{Cursor: d.head, At: time.Now(), Kind: "blob.put", Actor: "api:watch", Bundle: "kb", Path: strings.TrimSuffix(concept, ".md"), Version: d.vers[concept]})
	}
	d.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if status == http.StatusCreated {
		_, _ = fmt.Fprintf(w, `{"path":%q,"version":1,"sha256":"%s","bytes":%d,"text":{"characters":1,"reader":"txt","ms":1},"chunks":1}`,
			strings.TrimSuffix(name, path.Ext(name)), sumOfBytes(data), len(data))
		return
	}
	_, _ = fmt.Fprintf(w, `{"detail":"the file's door refuses %s with %d"}`, name, status)
}

// asksOf is how many requests reached the door, by any route.
func (d *watchDoor) asksOf() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.asks
}

// filesOf is what the file's door was asked.
func (d *watchDoor) filesOf() []doorFile {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.files)
}

// refuseFile makes the file's door answer a path with a status.
func (d *watchDoor) refuseFile(name string, status int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fileRefuse == nil {
		d.fileRefuse = map[string]int{}
	}
	d.fileRefuse[name] = status
}

// move stands for the base's move into a database of its own, at the head of the feed.
func (d *watchDoor) move() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.head++
	d.moved = d.head
	d.rows = append(d.rows, change{Cursor: d.head, At: time.Now(), Kind: "bundle.migrate", Actor: "cli:migrate-bases", Bundle: "kb"})
}

// doorPut is one request of the concept's door as the stand read it.
type doorPut struct {
	name, content string
	version       *int
}

// concept is the concept's door: a file is stored as the body has it when the version it expects is the
// store's; another version is 409, and the concept is left alone.
func (d *watchDoor) concept(w http.ResponseWriter, r *http.Request) {
	var body conceptPut
	_ = json.NewDecoder(r.Body).Decode(&body)
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/bundles/kb/concepts/"), "/")
	for i, part := range parts {
		parts[i], _ = url.PathUnescape(part)
	}
	name := strings.Join(parts, "/") + ".md"
	d.mu.Lock()
	d.puts = append(d.puts, doorPut{name: name, content: body.Content, version: body.ExpectedVersion})
	status, current := http.StatusCreated, d.vers[name]
	if current > 0 {
		status = http.StatusOK
	}
	if body.ExpectedVersion != nil && *body.ExpectedVersion != current {
		status = http.StatusConflict
	}
	if d.putRefuse != 0 {
		status = d.putRefuse
	}
	if status == http.StatusOK || status == http.StatusCreated {
		if d.store == nil {
			d.store = map[string]string{}
		}
		d.store[name] = body.Content
		if d.vers == nil {
			d.vers = map[string]int{}
		}
		d.vers[name]++
		d.head++
		d.rows = append(d.rows, change{Cursor: d.head, At: time.Now(), Kind: "concept.put", Actor: "api:watch", Bundle: "kb", Path: strings.TrimSuffix(name, ".md"), Version: d.vers[name]})
	}
	d.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if status == http.StatusConflict {
		_, _ = fmt.Fprintf(w, `{"detail":"concept %s is at another version; the editor opened version %d"}`, name, deref(body.ExpectedVersion))
	}
}

// deref is a pointer's number, or -1.
func deref(v *int) int {
	if v == nil {
		return -1
	}
	return *v
}

// putsOf is what the concept's door was asked.
func (d *watchDoor) putsOf() []doorPut {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.puts)
}

// hold is the store changing between two passes: each file is stored as an agent or a person would write
// it, each path removed is deleted, and the feed has a row for each.
func (d *watchDoor) hold(t *testing.T, files map[string]string, removed []string) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.store == nil {
		d.store = map[string]string{}
	}
	for _, p := range removed {
		delete(d.store, p+".md")
		d.head++
		d.rows = append(d.rows, change{Cursor: d.head, At: time.Now(), Kind: "concept.delete", Actor: "agent", Bundle: "kb", Path: p})
	}
	if d.vers == nil {
		d.vers = map[string]int{}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		d.store[name] = files[name]
		d.vers[name]++
		d.head++
		d.rows = append(d.rows, change{Cursor: d.head, At: time.Now(), Kind: "concept.put", Actor: "agent", Bundle: "kb", Path: strings.TrimSuffix(name, ".md"), Version: d.vers[name]})
	}
}

// storeSide answers the feed and the export as a server does from what the stand's store holds: the rows
// after the cursor of the bundle named, and an archive of the base since the cursor. own, when set, is
// the status both answer.
func (d *watchDoor) storeSide(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/trash") {
		// The listing of the trash, as the route answers it: a page of paths and the cursor of the page after
		// it — here the index of the first row that page would hold.
		d.mu.Lock()
		trash, page := slices.Clone(d.trash), d.trashPage
		d.trashAsks = append(d.trashAsks, r.URL.Query().Encode())
		down := d.trashDown[len(d.trashAsks)]
		d.mu.Unlock()
		if down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if page <= 0 {
			if page, _ = strconv.Atoi(r.URL.Query().Get("limit")); page <= 0 {
				page = 100 // the route's own page when none is named
			}
		}
		after, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
		if after < 0 || after > len(trash) {
			after = len(trash)
		}
		end, next := min(after+page, len(trash)), ""
		if end < len(trash) {
			next = strconv.Itoa(end)
		}
		rows := make([]map[string]string, 0, end-after)
		for _, p := range trash[after:end] {
			rows = append(rows, map[string]string{"path": p})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"concepts": rows, "next_cursor": next})
		return
	}
	if name, ok := strings.CutPrefix(r.URL.Path, "/api/v1/bundles/kb/concepts/"); ok {
		d.mu.Lock()
		data, version, there := "", 0, false
		if d.store != nil {
			data, there = d.store[name+".md"]
			version = d.vers[name+".md"]
		}
		d.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if !there {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"detail":"concept %s not found"}`, name)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"path": name, "version": version, "content": data})
		return
	}
	d.mu.Lock()
	export := strings.HasSuffix(r.URL.Path, "/export")
	if export {
		d.exports = append(d.exports, r.URL.Query().Get("since"))
	} else {
		d.feeds = append(d.feeds, r.URL.Query().Encode())
	}
	down := export && d.exportDown[len(d.exports)]
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	feed := since
	if feed < d.moved {
		feed = d.moved - 1 // a moved base's feed: the move's row and what came after it
	}
	var rows []change
	for _, c := range d.rows {
		if c.Cursor > feed {
			rows = append(rows, c)
		}
	}
	// A delta since the cursor, as the route answers it: a concept is in it when a row after the cursor
	// names it and no delete of it does, and a delete names what it removed.
	store, removed := map[string]string{}, []string{}
	for _, c := range rows {
		name := c.Path + ".md"
		if c.Kind == "concept.delete" {
			removed = append(removed, c.Path)
			delete(store, name)
			continue
		}
		if data, ok := d.store[name]; ok {
			store[name] = data
		}
	}
	if since == 0 {
		store = d.store // a whole export
	}
	head, own, moved := d.head, d.own, d.moved
	d.mu.Unlock()
	if own != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(own)
		_, _ = fmt.Fprintf(w, `{"detail":%q}`, "the store's side is not answered")
		return
	}
	if down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/export") && r.URL.Query().Has("since") && since < moved {
		// The route's refusal of a cursor below the base's move.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = fmt.Fprintf(w, `{"detail":"capsa: the base moved into a database of its own after the cursor: the base kb moved at %d and the cursor is %d"}`, moved, since)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/changes") {
		w.Header().Set("Content-Type", "application/json")
		page, _ := json.Marshal(rows)
		_, _ = fmt.Fprintf(w, `{"changes":%s,"next":%d,"has_more":false}`, page, head)
		return
	}
	w.Header().Set("Content-Type", apiMIME)
	_ = writeExport(w, store, service.ExportHead{Since: since, Cursor: head, Whole: since == 0, Removed: removed})
}

// writeExport is an export's archive as the route answers it: its entry first, then index.md and each
// concept's file in path order — a Document's followed by its source under files/<sha256> when the store
// holds it, once a hash.
func writeExport(w io.Writer, store map[string]string, head service.ExportHead) error {
	zw := gzip.NewWriter(w)
	tw := tar.NewWriter(zw)
	meta, _ := json.Marshal(head)
	put := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: archiveMode, Size: int64(len(data))}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	err := put(apiExportMeta, meta)
	if err == nil {
		err = put(apiIndex, []byte("# kb\n"))
	}
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(store)) {
		if err != nil {
			break
		}
		if _, source := service.SourceOf(name); source {
			continue // carried after its Document's file
		}
		err = put(name, []byte(store[name]))
		if sum, ok := documentSource(name, []byte(store[name])); err == nil && ok && !seen[sum] {
			if source, held := store[service.SourceName(sum)]; held {
				seen[sum] = true
				err = put(service.SourceName(sum), []byte(source))
			}
		}
	}
	if err == nil {
		err = tw.Close()
	}
	if err == nil {
		err = zw.Close()
	}
	return err
}

// serve is the door.
func (d *watchDoor) serve(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.asks++
	d.mu.Unlock()
	if r.Method == http.MethodGet {
		d.storeSide(w, r)
		return
	}
	if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/files/") {
		d.file(w, r)
		return
	}
	if r.Method == http.MethodPut {
		d.concept(w, r)
		return
	}
	names, files, err := archiveFiles(r.Body)
	d.mu.Lock()
	d.hits++
	d.archives = append(d.archives, names)
	d.held = append(d.held, files)
	d.queries = append(d.queries, r.URL.Query().Encode())
	status, detail, answer := d.status, d.detail, d.answer
	// An import the door takes is stored as it stores it: the base holds what the archive carried, one
	// row a file.
	if err == nil && d.status == 0 && answer == nil {
		if d.store == nil {
			d.store = map[string]string{}
		}
		if d.vers == nil {
			d.vers = map[string]int{}
		}
		for _, name := range names {
			if _, source := service.SourceOf(name); source {
				if d.sources == nil {
					d.sources = map[string]string{}
				}
				d.sources[name] = files[name]
				continue
			}
			if d.store[name] == files[name] {
				continue // unchanged: the door writes a row for what it stores alone
			}
			d.store[name] = files[name]
			d.vers[name]++
			d.head++
			d.rows = append(d.rows, change{Cursor: d.head, At: time.Now(), Kind: "concept.put", Actor: "api:watch", Bundle: "kb", Path: strings.TrimSuffix(name, ".md"), Version: d.vers[name]})
		}
	}
	d.mu.Unlock()
	if err != nil {
		http.Error(w, "the archive was not read", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if status != 0 {
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"detail":%q}`, detail)
		return
	}
	if answer != nil {
		_, _ = fmt.Fprintln(w, answer(len(names)))
		return
	}
	_, _ = fmt.Fprintf(w, `{"concepts":%d,"created":%d,"complete":true}`, len(names), len(names))
}

// refuse makes the door answer a status with its detail.
func (d *watchDoor) refuse(status int, detail string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status, d.detail = status, detail
}

// document makes the door answer the document a test writes.
func (d *watchDoor) document(answer func(created int) string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.answer = answer
}

// kept is what the door was asked: how many times, the names of each archive and the query of each.
func (d *watchDoor) kept() (hits int, archives [][]string, queries []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.hits, d.archives, d.queries
}

// prunedFor says whether the door was asked to take a path from the store: an archive that did not carry
// it came with prune=true — the ask the door acts on, as `capsa import --prune` does. An archive the door
// could not read carried nothing, so it asks for every path.
func (d *watchDoor) prunedFor(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i, names := range d.archives {
		if i < len(d.queries) && d.queries[i] == keyPrune+"=true" && !slices.Contains(names, name) {
			return true
		}
	}
	return false
}

var watchToken = "mem_not_a_token"

// watchFiles is a vault as a person has it: two notes and what capsa never takes — among the pictures,
// one of a format no reader takes; a picture a reader takes is a Document's source, the watch's.
var watchFiles = map[string]string{
	"a.md":                  "---\ntype: Document\n---\n# A\n\nThe first note.\n",
	"notes/b.md":            "---\ntype: Document\n---\n# B\n\nThe second note.\n",
	".obsidian/app.json":    `{"a":1}`,
	".hidden.md":            "a dot-file\n",
	"notes/.trash/c.md":     "in the trash\n",
	"notes/d.conflict.md":   "the store's version of a note\n",
	"notes/pic.bmp":         "not markdown\n",
	"notes/.capsa/keep.txt": "capsa's own directory\n",
}

// watchStand is a watch against a door of its own: capsa's home an empty directory, the server and a
// token the only settings, and a folder of the files the test names.
type watchStand struct {
	home string
	door *watchDoor
	dir  string
	srv  *httptest.Server
}

func watchSetup(t *testing.T) *watchStand {
	t.Helper()
	root := t.TempDir()
	previous := capsa.SetHomeLookup(func() (string, error) { return root, nil })
	t.Cleanup(func() { capsa.SetHomeLookup(previous) })
	home, err := capsa.DefaultHome()
	require.NoError(t, err)
	door := &watchDoor{}
	srv := httptest.NewServer(http.HandlerFunc(door.serve))
	t.Cleanup(srv.Close)
	clearSettings(t)
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	t.Setenv(serverEnv, srv.URL)
	t.Setenv(tokenEnv, watchToken)
	st := &watchStand{home: home, door: door, dir: t.TempDir(), srv: srv}
	st.put(t, watchFiles)
	return st
}

// put writes files under the folder; an empty content removes the file.
func (st *watchStand) put(t *testing.T, files map[string]string) {
	t.Helper()
	for name, data := range files {
		file := filepath.Join(st.dir, filepath.FromSlash(name))
		if data == "" {
			require.NoError(t, os.Remove(file))
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
		require.NoError(t, os.WriteFile(file, []byte(data), 0o600))
	}
}

// unreadable makes a file of the folder one the walk cannot read. Root reads a file of no permission, and
// a filesystem may keep none: where the file still reads, the test is skipped — it could pin nothing.
func (st *watchStand) unreadable(t *testing.T, name string) {
	t.Helper()
	file := filepath.Join(st.dir, filepath.FromSlash(name))
	require.NoError(t, os.Chmod(file, 0))
	t.Cleanup(func() { _ = os.Chmod(file, 0o600) })
	if data, err := os.ReadFile(file); err == nil {
		t.Skipf("the file made unreadable still reads here (%d bytes): the filesystem keeps no read permission", len(data))
	}
}

// readable gives a file made unreadable its mode back.
func (st *watchStand) readable(t *testing.T, name string) {
	t.Helper()
	require.NoError(t, os.Chmod(filepath.Join(st.dir, filepath.FromSlash(name)), 0o600))
}

// statePath is the state file of the slug.
func (st *watchStand) statePath() string {
	return filepath.Join(st.home, watchDirName, "kb.json")
}

// close ends the door's requests, so what it kept is read whole.
func (st *watchStand) close() { st.srv.Close() }

// sumOf is the SHA-256 of a file under the folder.
func (st *watchStand) sumOf(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(st.dir, filepath.FromSlash(name)))
	require.NoError(t, err)
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// stateOf is the state file's content, and whether it stands.
func stateOf(t *testing.T, file string) (watchState, bool) {
	t.Helper()
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return watchState{}, false
	}
	require.NoError(t, err)
	var st watchState
	require.NoError(t, json.Unmarshal(data, &st))
	return st, true
}

// lastHeld is what the door took at its last request: for a path, its bytes. Nothing yet: nil.
func (d *watchDoor) lastHeld() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.held) == 0 {
		return nil
	}
	return d.held[len(d.held)-1]
}

// stored is the base as the door holds it: for a path, the bytes it stored.
func (d *watchDoor) stored() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.store)
}

// archiveFiles reads an import's archive to its end and names its entries in order, with their bytes.
func archiveFiles(body io.Reader) (names []string, files map[string]string, err error) {
	zr, err := gzip.NewReader(body)
	if err != nil {
		return nil, nil, err
	}
	tr := tar.NewReader(zr)
	files = map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names, files, nil
		}
		if err != nil {
			return nil, nil, err
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, nil, err
		}
		names = append(names, h.Name)
		files[h.Name] = string(data)
	}
}

// keysOf is a map's keys in order.
func watchKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// The first pass sends the folder's Markdown alone, as one archive through the import's door, and keeps
// the hash of each file in capsa's home. A save sends the folder again — the door stores what differs —
// and a pass with nothing changed sends nothing. A file removed is counted and deprecates nothing: without
// --prune no request is made.
func TestWatchOnceSendsTheFolderWhenItDiffers(t *testing.T) {
	st := watchSetup(t)
	statePath := st.statePath()

	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, "", out.stdout, "the watch's lines are diagnostics: stdout stays a script's")
	assert.Contains(t, out.stderr, "watch kb: 2 sent, 0 unchanged, 0 failed, ")
	state, ok := stateOf(t, statePath)
	require.True(t, ok, "the state is written after a pass that succeeded")
	assert.Equal(t, map[string]string{"a.md": st.sumOf(t, "a.md"), "notes/b.md": st.sumOf(t, "notes/b.md")}, state.Files)
	assert.Equal(t, int64(0), state.Cursor)

	// A note saved: one file differs, and the archive is the folder whole.
	st.put(t, map[string]string{"a.md": "---\ntype: Document\n---\n# A\n\nThe first note, saved again.\n"})
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 1 sent, 1 unchanged, 0 failed, ")

	// Nothing changed: no request, and the line says so.
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 2 unchanged, 0 failed, ")

	// A dry run after a save: the change is reported and nothing is sent.
	st.put(t, map[string]string{"notes/b.md": "---\ntype: Document\n---\n# B\n\nThe second note, edited.\n"})
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--dry-run")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 1 sent, 1 unchanged, 0 failed, ")

	// A file removed: gone, counted, and nothing deprecated — no request without --prune. The edit the
	// dry run reported went with it: nothing of it was sent for.
	st.put(t, map[string]string{"notes/b.md": ""})
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 1 unchanged, 0 failed, 1 gone, ")
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 1 unchanged, 0 failed, ")

	st.close()
	hits, archives, queries := st.door.kept()
	assert.Equal(t, 2, hits, "nothing is sent when nothing differs and when a file is only gone")
	assert.Equal(t, [][]string{{"a.md", "notes/b.md"}, {"a.md", "notes/b.md"}}, archives,
		"each archive is the folder's Markdown whole: never a dot-path, the trash, a conflict's file or a picture")
	assert.Equal(t, []string{"", ""}, queries, "without --prune the door is asked to prune nothing")
	state, ok = stateOf(t, statePath)
	require.True(t, ok)
	assert.Equal(t, []string{"a.md"}, watchKeys(state.Files), "a file gone from the folder is dropped from the state")
}

// With --prune a file gone from the folder is a request with the flag: the door takes from the store what
// the folder no longer holds, as `capsa import --prune` does.
func TestWatchPruneAsksTheDoorForWhatTheFolderLost(t *testing.T) {
	st := watchSetup(t)
	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	st.put(t, map[string]string{"notes/b.md": ""})
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once", "--prune")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 1 unchanged, 0 failed, 1 gone, ")
	st.close()
	_, archives, queries := st.door.kept()
	assert.Equal(t, []string{"", "prune=true"}, queries)
	assert.Equal(t, [][]string{{"a.md", "notes/b.md"}, {"a.md"}}, archives)
	assert.True(t, st.door.prunedFor("notes/b.md"), "the door was asked to take what the folder lost")
	assert.False(t, st.door.prunedFor("a.md"), "and nothing for a file the archive carried")
}

// A file the walk could not read is left out of the archive of a pass. Without --prune the plain way is as
// it stands: nothing is asked of the door for the file, and the next walk reads it. Under --prune the
// archive would stand without the file and the door would take its concept to the trash for an absence that
// is not one — so the pass sends nothing while the file cannot be read: the line names the file, the state
// stands and --once exits 1. The Obsidian way converts the whole vault at the pack, and its scan refuses a
// note it cannot read: the pass ends there, with --prune and without. Readable again, the file goes with
// the next archive, and the door may prune by that one.
func TestWatchPrunesNothingForAFileItCouldNotRead(t *testing.T) {
	saved := "---\ntype: Document\n---\n# B\n\nThe second note, saved again.\n"
	for _, from := range []string{"", service.FromObsidian} {
		for _, prune := range []bool{false, true} {
			way := map[bool]string{true: "the Obsidian way", false: "the plain way"}[from != ""]
			t.Run(fmt.Sprintf("%s under %s", map[bool]string{true: "--prune", false: "no prune"}[prune], way), func(t *testing.T) {
				st := watchSetup(t)
				args := []string{"watch", "--dir", st.dir, "--slug", "kb", "--once"}
				if from != "" {
					args = append(args, "--from", from)
				}
				code, out := runArgs(t, args...)
				require.Equal(t, exitOK, code, out.stderr)
				before, stood := stateOf(t, st.statePath())
				require.True(t, stood, "the first pass wrote its state")

				st.unreadable(t, "a.md")
				st.put(t, map[string]string{"notes/b.md": saved}) // a save: the pass has something to send
				asked := slices.Clone(args)
				wantCode, wantHits := exitFail, 1
				if prune {
					asked = append(asked, "--prune")
				}
				if from == "" && !prune {
					wantCode, wantHits = exitOK, 2 // the plain way leaves the file to the next walk, and the rest goes
				}
				code, out = runArgs(t, asked...)
				assert.Equal(t, wantCode, code, out.stderr)
				hits, _, _ := st.door.kept()
				assert.Equal(t, wantHits, hits, "the door is asked once only when the pass sends")
				assert.False(t, st.door.prunedFor("a.md"), "the door was asked to take nothing for a file the walk could not read")
				if wantCode == exitFail {
					assert.Contains(t, out.stderr, "a.md", "the file is named")
					after, _ := stateOf(t, st.statePath())
					assert.Equal(t, before, after, "the state stands: the pass is taken again")
				}
				if from == "" && prune {
					assert.Contains(t, out.stderr, "watch kb: a.md: was not read", "the file is named, with what was held")
					assert.NotContains(t, out.stderr, " sent, ", "and said alone: no counts of a send that did not happen")
				}

				// Readable again: the next pass carries it, and the door may prune by that archive.
				st.readable(t, "a.md")
				code, out = runArgs(t, append(slices.Clone(args), "--prune")...)
				require.Equal(t, exitOK, code, out.stderr)
				_, archives, queries := st.door.kept()
				require.Len(t, archives, wantHits+1)
				assert.Equal(t, "prune=true", queries[len(queries)-1])
				assert.Contains(t, archives[len(archives)-1], "a.md", "readable again, the file is in the archive the door may prune by")
				assert.False(t, st.door.prunedFor("a.md"))
			})
		}
	}
}

// The watch is a client alone and its flags are answered first: no server named is a usage error naming
// the setting, and so are a slug that is not one's and an interval that is not a duration's. A token the
// server refuses ends the watch with the line to run and leaves the state as it stood; a server not
// reached, or a refusal of the files, is the pass's error — the state is not written, for what was not
// stored must be sent again.
func TestWatchRefusals(t *testing.T) {
	t.Run("no server named", func(t *testing.T) {
		clearSettings(t)
		t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
		// As `capsa import` answers it: the configuration's refusal, naming the setting.
		code, out := runArgs(t, "watch", "--dir", t.TempDir(), "--slug", "kb", "--once")
		asImport, importOut := runArgs(t, "import", "--dir", t.TempDir(), "--slug", "kb")
		assert.Equal(t, asImport, code, out.stderr)
		assert.Equal(t, exitFail, code, importOut.stderr)
		assert.Contains(t, out.stderr, serverEnv)
	})
	t.Run("a database alone is no door", func(t *testing.T) {
		clearSettings(t)
		t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
		t.Setenv(databaseEnv, "postgres://"+closedPort(t)+"/capsa")
		code, out := runArgs(t, "watch", "--dir", t.TempDir(), "--slug", "kb", "--once")
		assert.Equal(t, exitUsage, code, out.stderr)
		assert.Contains(t, out.stderr, serverEnv)
	})
	t.Run("the flags", func(t *testing.T) {
		st := watchSetup(t)
		st.close()
		for _, args := range [][]string{
			{"--interval", "0"},
			{"--interval", "soon"},
			{"--slug", "not/a/slug"},
			{"--from", "notmuch"},
		} {
			code, _ := runArgs(t, append([]string{"watch", "--dir", st.dir, "--slug", "kb", "--once"}, args...)...)
			assert.Equal(t, exitUsage, code, args)
		}
		code, _ := runArgs(t, "watch", "--once")
		assert.Equal(t, exitUsage, code)
	})
	t.Run("no token", func(t *testing.T) {
		st := watchSetup(t)
		st.close()
		t.Setenv(tokenEnv, "")
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		assert.Equal(t, exitUsage, code)
		assert.Contains(t, out.stderr, tokenEnv)
		assert.NoFileExists(t, st.statePath())
	})
	t.Run("a folder that is not there", func(t *testing.T) {
		st := watchSetup(t)
		st.close()
		code, out := runArgs(t, "watch", "--dir", filepath.Join(st.dir, "elsewhere"), "--slug", "kb", "--once")
		assert.Equal(t, exitFail, code)
		assert.Contains(t, out.stderr, "watch kb:")
	})
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprintf("the token refused with %d", status), func(t *testing.T) {
			st := watchSetup(t)
			code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
			require.Equal(t, exitOK, code, out.stderr)
			before, err := os.ReadFile(st.statePath())
			require.NoError(t, err)
			// A save after the token went bad: nothing is stored, and the state says so at the next start.
			st.put(t, map[string]string{"a.md": "---\ntype: Document\n---\n# A\n\nSaved after the token ran out.\n"})
			st.door.refuse(status, "")
			code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
			st.close()
			assert.Equal(t, exitFail, code, out.stderr)
			assert.Contains(t, out.stderr, "capsa token create --name watch --scopes write")
			assert.Contains(t, out.stderr, fmt.Sprintf("the server answers %d for the token in %s", status, tokenEnv))
			after, err := os.ReadFile(st.statePath())
			require.NoError(t, err)
			assert.Equal(t, before, after, "the state stands as it was: what was not stored is sent again")
			hits, _, _ := st.door.kept()
			assert.Equal(t, 2, hits)
		})
	}
	t.Run("a bundle the store does not hold", func(t *testing.T) {
		st := watchSetup(t)
		// The door's own answer to a slug it does not hold — and to one outside a token's list.
		st.door.refuse(http.StatusNotFound, "capsa: bundle not found: kb")
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		assert.Equal(t, exitFail, code, out.stderr)
		assert.Contains(t, out.stderr, "the store holds no bundle kb for this token")
		assert.Contains(t, out.stderr, "capsa import --dir DIR --slug kb")
		assert.Contains(t, out.stderr, "/api/admin/bundles")
		assert.Contains(t, out.stderr, "(capsa: bundle not found: kb)")
		assert.NoFileExists(t, st.statePath(), "the state is written after a pass that succeeded alone")
		// The bundle made: the next pass goes in as on any first pass.
		st.door.refuse(0, "")
		code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		st.close()
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "watch kb: 2 sent, 0 unchanged, 0 failed, ")
		hits, archives, _ := st.door.kept()
		assert.Equal(t, 2, hits)
		assert.Equal(t, []string{"a.md", "notes/b.md"}, archives[1])
	})
	t.Run("the files refused", func(t *testing.T) {
		st := watchSetup(t)
		st.door.refuse(http.StatusUnprocessableEntity, "a line looks like a secret")
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		st.close()
		assert.Equal(t, exitFail, code)
		assert.Contains(t, out.stderr, "a line looks like a secret")
		assert.NoFileExists(t, st.statePath(), "the state is written after a pass that succeeded alone")
	})
	t.Run("the server not reached", func(t *testing.T) {
		st := watchSetup(t)
		st.close()
		code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
		assert.Equal(t, exitFail, code)
		assert.Contains(t, out.stderr, "is not reached")
		assert.NoFileExists(t, st.statePath())
	})
}

// What the door did not store as the folder has them is said by the door's own counts — a change made in
// capsa stands. The route's document carries counts and never a path, and neither does the line. A file
// the door kept is never taken from an archive again — the concept changed in capsa since the last import
// wrote it, as one does after a conflict's send through the concept's door —, so the file the pass carried
// goes through that door, and the pass does not stand still.
func TestWatchSaysWhatTheDoorLeft(t *testing.T) {
	second := "---\ntype: Document\n---\n# A\n\nChanged in the folder a second time.\n"
	st := syncSetup(t)
	st.door.hold(t, map[string]string{"a.md": byAgent}, nil)
	st.put(t, map[string]string{"a.md": byPerson})
	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	require.Len(t, st.door.putsOf(), 1, "the first edit is a conflict, sent through the concept's door")

	// The second edit: the import's door keeps it — the concept changed in capsa since the last import.
	st.door.document(func(int) string { return `{"concepts":2,"created":0,"kept":1,"complete":true}` })
	st.put(t, map[string]string{"a.md": second})
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: the store did not take them as the folder has them: 1 kept (changed in capsa "+
		"since the last import), 0 in conflict, 0 held by a live lease; 1 changed in the folder went through the concept's door")
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 2 unchanged, 0 failed, ")
	puts := st.door.putsOf()
	require.Len(t, puts, 2, "the second edit goes through the concept's door, not the archive")
	assert.Equal(t, second, puts[1].content)
	assert.Equal(t, 3, deref(puts[1].version), "with the version the store stands at")
	beside, _ := st.textOf(t, "a.conflict.md")
	assert.True(t, strings.HasSuffix(beside, "-->\n"+byAgent), "the store changed nothing since: no conflict is written")
	state, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, st.sumOf(t, "a.md"), state.Files["a.md"], "the state holds the second edit as known to the store")

	// The pass after sends nothing: the store's own copy of what went through the door is nobody's change.
	st.door.document(nil)
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 2 unchanged, 0 failed, ")
	st.close()
	hits, _, _ := st.door.kept()
	assert.Equal(t, 1, hits, "one archive: the pass that the door kept")
	assert.Len(t, st.door.putsOf(), 2, "and nothing more through the concept's door")
	assert.NotContains(t, out.stderr, "Changed in the folder", "no content reaches a line")

	// The store changed the file too, after the feed was read: the store's version is written beside, and
	// the file goes through the concept's door the same way.
	st = syncSetup(t)
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	st.door.document(func(int) string { return `{"concepts":2,"created":0,"kept":1,"complete":true}` })
	st.put(t, map[string]string{"a.md": second})
	st.door.mu.Lock()
	st.door.store["a.md"] = byAgent // after the feed was read: the feed has no row of it yet
	st.door.mu.Unlock()
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "from the store 0 written, 1 conflicts, 0 left")
	beside, there := st.textOf(t, "a.conflict.md")
	require.True(t, there)
	assert.Contains(t, beside, "a.md, as the store changed it before this pass.")
	assert.True(t, strings.HasSuffix(beside, "-->\n"+byAgent))
	puts = st.door.putsOf()
	require.Len(t, puts, 1)
	assert.Equal(t, second, puts[0].content)
	got, _ := st.textOf(t, "a.md")
	assert.Equal(t, second, got, "the person sees their file as they left it")

	// A prune the door refused above its tenth is no failed pass: the files are stored, and the refusal is said.
	st = watchSetup(t)
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	st.door.document(func(int) string {
		return `{"concepts":1,"created":1,"complete":true,"prune":{"of":20,"deleted":0,"would_delete":15,"needs_yes":true}}`
	})
	st.put(t, map[string]string{"notes/b.md": ""})
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once", "--prune")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "the prune took nothing: 15 would go, more than a tenth of what an import gave")
	state, ok = stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, []string{"a.md"}, watchKeys(state.Files))
}

// A concept the store holds in the trash is not brought back by a pass: its file, unchanged since the
// import, is left there by the import's door — the pass counts it kept_trashed, is no failure, and says so;
// the state holds the file as the store stands it, so the pass after sends nothing. Only a changed file
// goes again, and brings the concept back.
func TestWatchLeavesADeletedConceptInTheTrash(t *testing.T) {
	st := watchSetup(t)
	st.door.document(func(int) string {
		return `{"concepts":2,"created":0,"unchanged":1,"kept_trashed":1,"complete":true}`
	})
	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 1 left in the trash (deleted in capsa, and its file says what the concept stores)\n")
	assert.Contains(t, out.stderr, "watch kb: 2 sent, 0 unchanged, 0 failed, ", "a file left in the trash is no failed one")

	// The pass after: the file is known to the store as it stands, and nothing is sent.
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 2 unchanged, 0 failed, ")
	assert.NotContains(t, out.stderr, "trash", "the door was not asked, and says nothing")
	st.close()
	hits, _, _ := st.door.kept()
	assert.Equal(t, 1, hits, "one archive: the pass after sends nothing")
}

// A file the door left in the trash beside one the door kept: the first is no failure and asks nothing of the
// concept's door — its 404 is the rule, a concept in the trash answering as an unknown one — so the second gets
// its recovery, the pass saves its state with both files, and the pass after is quiet. Without the paths in the
// door's document the pass stopped at the first file's 404 and wrote no state.
func TestWatchCarriesAPastATrashedFile(t *testing.T) {
	st := syncSetup(t)
	// The state lacks both files, as after a loss of the watch's state; the store changed notes/b.md as an agent
	// would, with no row of it in the feed yet, and holds a.md in the trash: the concept's door answers 404 for
	// a.md, as for an unknown one.
	data, err := os.ReadFile(st.statePath())
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc))
	delete(doc["files"].(map[string]any), "a.md")
	delete(doc["files"].(map[string]any), "notes/b.md")
	data, err = json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(st.statePath(), data, 0o600))
	st.door.mu.Lock()
	st.door.store["notes/b.md"] = byAgent
	st.door.vers["notes/b.md"] = 1
	delete(st.door.store, "a.md")
	st.door.mu.Unlock()
	st.door.document(func(int) string {
		return `{"concepts":2,"created":0,"kept":1,"kept_trashed":1,"complete":true,"kept_trashed_paths":{"paths":["a"]}}`
	})
	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "1 kept (changed in capsa since the last import), 0 in conflict, 0 held by a live lease; "+
		"1 left in the trash (deleted in capsa, and its file says what the concept stores)")
	assert.Contains(t, out.stderr, "from the store 0 written, 1 conflicts, 0 left", "the kept file got its recovery")
	assert.Contains(t, out.stderr, "0 failed, ")
	assert.NotContains(t, out.stderr, "no longer holds", "the trashed file's 404 is no failure")
	puts := st.door.putsOf()
	require.Len(t, puts, 1, "the kept file alone goes through the concept's door")
	assert.Equal(t, "notes/b.md", puts[0].name)
	state, ok := stateOf(t, st.statePath())
	require.True(t, ok, "the pass saved its state")
	assert.Equal(t, []string{"a.md", "notes/b.md"}, watchKeys(state.Files), "the trashed file's place is written with the other")

	// The pass after: both files are known to the store as it stands, and nothing is sent.
	st.door.document(nil)
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 2 unchanged, 0 failed, ")
	st.close()
	assert.Len(t, st.door.putsOf(), 1, "and nothing more through the concept's door")
}

// The door's answer names its first twenty kept-trashed paths and says how many more there are. The one it
// leaves unnamed is met by the concept's door's 404 before a kept file that sorts after it: it is looked for
// in the listing of the trash, page by page, and left there as a named one is — the kept file gets its
// recovery, the pass saves its state, and the pass after is quiet. Without the lookup the unnamed file's
// 404 ended the pass, at every pass again. The document counts a kept file whose concept is in the trash
// too — imported, edited in capsa, deleted, its file as the import left it — and names no path for it: its
// 404 is asked of the same listing, whatever the document counted.
func TestWatchCarriesAPastTwentyTrashedFiles(t *testing.T) {
	st := syncSetup(t)
	// Twenty-one files in the trash — a.md and b01.md … b20.md, so the unnamed one, the last in path order,
	// is met before notes/b.md — beside c.md, kept and in the trash all the same, and notes/b.md, kept: the
	// state lacks them all, as after a loss of the watch's state, and the listing of the trash answers ten
	// paths at a time.
	files := map[string]string{}
	for i := range 20 {
		files[fmt.Sprintf("b%02d.md", i+1)] = fmt.Sprintf("---\ntype: Document\n---\n# B%02d\n\nThe note %d.\n", i+1, i+1)
	}
	st.put(t, files)
	st.put(t, map[string]string{"c.md": "---\ntype: Document\n---\n# C\n\nImported, edited in capsa, deleted.\n"})
	trashed := make([]string, 1, len(files)+2)
	trashed[0] = "a"
	for _, name := range slices.Sorted(maps.Keys(files)) {
		trashed = append(trashed, strings.TrimSuffix(name, ".md"))
	}
	trashed = append(trashed, "c")
	data, err := os.ReadFile(st.statePath())
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc))
	delete(doc["files"].(map[string]any), "notes/b.md")
	for _, p := range trashed {
		delete(doc["files"].(map[string]any), p+".md")
	}
	data, err = json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(st.statePath(), data, 0o600))
	st.door.mu.Lock()
	st.door.store["notes/b.md"] = byAgent
	st.door.vers["notes/b.md"] = 1
	for _, p := range trashed {
		delete(st.door.store, p+".md")
	}
	st.door.trash, st.door.trashPage = trashed, 10
	st.door.mu.Unlock()
	named, err := json.Marshal(trashed[:20])
	require.NoError(t, err)
	st.door.document(func(int) string {
		return fmt.Sprintf(`{"concepts":23,"created":0,"kept":2,"kept_trashed":21,"complete":true,"kept_trashed_paths":{"paths":%s,"more":1}}`, named)
	})
	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "2 kept (changed in capsa since the last import), 0 in conflict, 0 held by a live lease; "+
		"21 left in the trash (deleted in capsa, and its file says what the concept stores)")
	assert.Contains(t, out.stderr, "from the store 0 written, 1 conflicts, 0 left", "the kept file got its recovery")
	assert.NotContains(t, out.stderr, "no longer holds", "a trashed file's 404 is no failure, named or not")
	puts := st.door.putsOf()
	require.Len(t, puts, 1, "the kept file alone goes through the concept's door")
	assert.Equal(t, "notes/b.md", puts[0].name)
	state, ok := stateOf(t, st.statePath())
	require.True(t, ok, "the pass saved its state")
	assert.Equal(t, append([]string{"a.md"}, append(slices.Sorted(maps.Keys(files)), "c.md", "notes/b.md")...), watchKeys(state.Files),
		"every file's place is written")

	// The pass after: every file is known to the store as it stands, nothing is sent, and the trash is not
	// listed again.
	st.door.document(nil)
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 23 unchanged, 0 failed, ")
	st.close()
	assert.Len(t, st.door.putsOf(), 1, "and nothing more through the concept's door")
	assert.Equal(t, []string{"", "cursor=10", "cursor=20"}, st.door.trashAsks, "the listing was walked once, to its end")
}

// The listing of the trash is a pass's own, and is kept only whole. A door that refuses a page of it, as a
// door away does, ends the pass as any refusal of its route does — nothing of the listing stands — and the
// pass after, on the same watch, reads the listing again from its first page: a path the cut listing did
// not reach is not missed for good.
func TestWatchReadsTheTrashAgainAfterAFailedListing(t *testing.T) {
	st := syncSetup(t)
	// a.md in the trash, named by the door's document, and ten more it leaves unnamed beside it, so the
	// listing is three pages of five; notes/b.md is kept and gets its recovery. The state lacks them all, as
	// after a loss of the watch's state.
	files := map[string]string{}
	for i := range 10 {
		files[fmt.Sprintf("b%02d.md", i+1)] = fmt.Sprintf("---\ntype: Document\n---\n# B%02d\n\nThe note %d.\n", i+1, i+1)
	}
	st.put(t, files)
	trashed := make([]string, 1, len(files)+1)
	trashed[0] = "a"
	for _, name := range slices.Sorted(maps.Keys(files)) {
		trashed = append(trashed, strings.TrimSuffix(name, ".md"))
	}
	data, err := os.ReadFile(st.statePath())
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc))
	delete(doc["files"].(map[string]any), "notes/b.md")
	for _, p := range trashed {
		delete(doc["files"].(map[string]any), p+".md")
	}
	data, err = json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(st.statePath(), data, 0o600))
	before, _ := stateOf(t, st.statePath())
	st.door.mu.Lock()
	st.door.store["notes/b.md"] = byAgent
	st.door.vers["notes/b.md"] = 1
	for _, p := range trashed {
		delete(st.door.store, p+".md")
	}
	st.door.trash, st.door.trashPage = trashed, 5
	st.door.trashDown = map[int]bool{2: true} // the first pass: the second page is refused
	st.door.mu.Unlock()
	st.door.document(func(int) string {
		return `{"concepts":12,"created":0,"kept":1,"kept_trashed":11,"complete":true,"kept_trashed_paths":{"paths":["a"],"more":10}}`
	})
	w := st.watchOf(t, false, "")

	// The first pass: the first page is read, the second refused — the pass ends, its state stands and
	// nothing went through the concept's door.
	_, err = w.pass(context.Background(), false)
	require.Error(t, err, "the listing's refusal ends the pass")
	assert.Contains(t, err.Error(), "503")
	after, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, before, after, "the state stands: the pass is taken again")
	for _, p := range st.door.putsOf() {
		assert.NotContains(t, p.name, "b0", "nothing went through the concept's door for a file in the trash")
	}

	// The pass after, on the same watch: the listing is read again from its first page, and answers.
	st.door.mu.Lock()
	st.door.trashDown = nil
	st.door.mu.Unlock()
	_, err = w.pass(context.Background(), false)
	require.NoError(t, err)
	puts := st.door.putsOf()
	require.NotEmpty(t, puts)
	for _, p := range puts {
		assert.Equal(t, "notes/b.md", p.name, "the kept file alone goes through the concept's door")
	}
	state, ok := stateOf(t, st.statePath())
	require.True(t, ok, "the pass saved its state")
	assert.Equal(t, append([]string{"a.md"}, append(slices.Sorted(maps.Keys(files)), "notes/b.md")...), watchKeys(state.Files))
	assert.Equal(t, []string{"", "cursor=5", "", "cursor=5", "cursor=10"}, st.door.trashAsks,
		"the second pass began at the first page, not where the first was cut")

	// The pass after that has nothing to send, and asks nothing of the trash.
	_, err = w.pass(context.Background(), false)
	assert.ErrorContains(t, err, "nothing to send")
	assert.Len(t, st.door.putsOf(), len(puts), "and nothing more through the concept's door")
	assert.Len(t, st.door.trashAsks, 5, "the listing was not read again")
	st.close()
}

// watchOf is a watch of the stand's folder against its door, run by a test a pass at a time.
func (st *watchStand) watchOf(t *testing.T, prune bool, from string) *watch {
	t.Helper()
	w, err := newWatch(st.dir, "kb", &remote{base: st.srv.URL, token: watchToken}, prune, watchInterval, from)
	require.NoError(t, err)
	return w
}

// The archive of a pass is the bytes the walk hashed. A file gone or changed between the walk and the pack
// ends the pack: the archive is cut — it reaches the door, or the request is dropped before its first
// byte — and nothing is stored of it: under --prune the store keeps a concept the walk saw, and nothing is
// pruned for an absence the walk did not see. The state stands and the pass is taken again. A file new
// since the walk is left to the next pass. Whether a cut request reached the door is the transport's, by
// timing: it is not counted, and what was stored is.
func TestWatchPacksTheBytesTheWalkHashed(t *testing.T) {
	saved := "---\ntype: Document\n---\n# A\n\nThe first note, saved again.\n"
	cases := []struct {
		name string
		from string
		// under is what the folder does between the walk and the pack.
		under func(t *testing.T, st *watchStand)
		// moved is the path the pass names, and then what the next pass sends once the walk itself saw
		// it; "" when the pass sends.
		moved string
		then  []string
		// after is what the pass and the next one send, in the plain way; afterVault in the Obsidian way,
		// where the vault is scanned again at the pack and a file new since the walk goes in with them, and
		// the next pass finds it in the store and sends nothing.
		after, afterVault [][]string
	}{
		{name: "a file gone", under: func(t *testing.T, st *watchStand) {
			t.Helper()
			st.put(t, map[string]string{"notes/b.md": ""})
		}, moved: "notes/b.md", then: []string{"a.md"}},
		{name: "a file changed", under: func(t *testing.T, st *watchStand) {
			t.Helper()
			st.put(t, map[string]string{"notes/b.md": "---\ntype: Document\n---\n# B\n\nOther bytes.\n"})
		}, moved: "notes/b.md", then: []string{"a.md", "notes/b.md"}},
		{name: "a file new", under: func(t *testing.T, st *watchStand) {
			t.Helper()
			st.put(t, map[string]string{"new.md": "# New\n"})
		}, after: [][]string{{"a.md", "notes/b.md"}, {"a.md", "new.md", "notes/b.md"}},
			afterVault: [][]string{{"a.md", "new.md", "notes/b.md"}}},
		{name: "a file new in a subdirectory", under: func(t *testing.T, st *watchStand) {
			t.Helper()
			st.put(t, map[string]string{"notes/new.md": "# New\n"})
		}, after: [][]string{{"a.md", "notes/b.md"}, {"a.md", "notes/b.md", "notes/new.md"}},
			afterVault: [][]string{{"a.md", "notes/b.md", "notes/new.md"}}},
	}
	for _, from := range []string{"", service.FromObsidian} {
		for _, c := range cases {
			t.Run(c.name+" from "+map[bool]string{true: "obsidian", false: "markdown"}[from != ""], func(t *testing.T) {
				st := watchSetup(t)
				args := []string{"watch", "--dir", st.dir, "--slug", "kb", "--once", "--prune"}
				if from != "" {
					args = append(args, "--from", from)
				}
				code, out := runArgs(t, args...)
				require.Equal(t, exitOK, code, out.stderr)
				before, _ := stateOf(t, st.statePath())
				stored := st.door.stored()
				st.put(t, map[string]string{"a.md": saved}) // a save: the pass has something to send
				w := st.watchOf(t, true, from)
				w.afterWalk = func() { c.under(t, st) }
				_, err := w.pass(context.Background(), false)
				if c.moved == "" {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, errFolderMoved)
					assert.Contains(t, err.Error(), c.moved)
					after, ok := stateOf(t, st.statePath())
					require.True(t, ok)
					assert.Equal(t, before, after, "the state stands: the pass is taken again")
					assert.Equal(t, stored, st.door.stored(), "nothing was stored of the cut archive, and nothing pruned for an absence the walk did not see")
				}
				w.afterWalk = nil
				_, err = w.pass(context.Background(), false)
				require.NoError(t, err)
				st.close()
				_, archives, queries := st.door.kept()
				for _, q := range queries {
					assert.Equal(t, "prune=true", q)
				}
				// A cut archive is read as nothing, when its request reached the door at all.
				read := [][]string{}
				for _, a := range archives {
					if a != nil {
						read = append(read, a)
					}
				}
				if from != "" && c.moved != "" {
					assert.Equal(t, [][]string{c.then}, archives[1:], "nothing was posted under the move; the next pass sends what its own walk saw")
					return
				}
				if c.moved != "" {
					assert.Equal(t, [][]string{c.then}, read[1:], "the cut archive was read whole by nobody; the next pass sends what its own walk saw")
					return
				}
				asked := 3
				if from != "" {
					asked = 2 // in the Obsidian way the first pass carries a file new since the walk, and the next sends nothing
				}
				assert.Len(t, queries, asked)
				want := c.after
				if from != "" {
					want = c.afterVault
				}
				assert.Equal(t, want, archives[1:], "in the plain way a file the walk did not see waits for the next pass")
			})
		}
	}
}

// A Document's source the folder holds — files/<sha256>, as an export writes one — goes with the archive of
// a pass, and the door stores it by its hash. A file under a source's name whose bytes are not the name's is
// a person's and is left out. A source is no concept's file: the state keeps the Markdown alone, and a
// source new in the folder sends nothing by itself.
func TestWatchCarriesTheFoldersSources(t *testing.T) {
	st := watchSetup(t)
	source := "the bytes a Document was read from"
	sum, other := sumOfBytes([]byte(source)), sumOfBytes([]byte("a name whose bytes no file here has"))
	st.put(t, map[string]string{
		"a.md":           "---\ntype: Document\nx-capsa-source-sha256: " + sum + "\n---\n# A\n\nThe first note.\n",
		"files/" + sum:   source,
		"files/" + other: "a person's file under a source's name",
	})
	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)

	// A source new in the folder and nothing else changed: no archive goes.
	st.put(t, map[string]string{"files/" + sumOfBytes([]byte("a source that came later")): "a source that came later"})
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	st.close()
	_, archives, _ := st.door.kept()
	require.Len(t, archives, 1)
	assert.ElementsMatch(t, []string{"a.md", "notes/b.md", "files/" + sum}, archives[0], "the source goes in; a file that is not its name's bytes stays")
	assert.Equal(t, source, st.door.sources["files/"+sum], "the door was asked for the source under its name")
	state, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, []string{"a.md", "notes/b.md"}, watchKeys(state.Files), "a source is no concept's file: the state keeps the Markdown")
}

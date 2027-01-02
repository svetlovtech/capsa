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
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/service"
)

// `capsa watch`: a folder's Markdown goes into the store as the folder changes. The command is a client of a
// server — CAPSA_SERVER_URL, a token in CAPSA_TOKEN that may write — as `capsa import` is a client: the
// folder is where it stands, a vault on a laptop, and the server elsewhere; `capsa serve` grows no thread,
// no folder and no token of its own.

const (
	// watchDirName is the directory of capsa's home the state of a watched folder stands in.
	watchDirName = "watch"
	// watchConflict is the suffix of a file that holds the store's version of a note changed on both sides.
	// It is never sent: the watch of the store → the folder writes it, and it goes when the person deletes it.
	watchConflict = ".conflict.md"
	// watchInterval is the longest a pass waits: the folder is walked at least every interval, so an event
	// the kernel dropped costs one interval and nothing more. Between the passes an event wakes one as
	// soon as the folder is quiet.
	watchInterval = 2 * time.Second
	// watchBackoff is the first wait before a pass the door did not complete is taken again; it doubles to
	// watchBackoffMax, so a server that is down costs a request a minute.
	watchBackoff    = time.Second
	watchBackoffMax = 60 * time.Second
	// watchStateVersion is the shape of the state file; a file of another shape is as good as none.
	watchStateVersion = 1
)

var (
	// errWatchIncomplete is an import that stopped after it changed something: the same pass finishes the work.
	errWatchIncomplete = errors.New("the import did not finish: the pass is taken again")
	// errNothingToSend is a walk that found the folder as the last pass sent it: no line, no request.
	errNothingToSend = errors.New("nothing to send")
	// errFolderMoved is a file whose bytes moved between the walk and the pack — a save in flight, a rename.
	// The archive ends cut, so the door stores nothing of it and prunes for no absence the walk did not see;
	// the state stands and the folder is walked again.
	errFolderMoved = errors.New("a file moved between the walk and the pack; nothing was sent, the folder is walked again")
	// errUnread is a file of the folder the walk could not read, under --prune. The archive would stand
	// without it, and the door would take its concept to the trash for an absence that is not one: nothing
	// is sent — the import of a directory is refused on the same file — and the state stands.
	errUnread = errors.New("was not read: under --prune the archive would stand without it and its concept would go to the " +
		"trash; nothing was sent and the state stands — make the file readable, or watch without --prune")
)

// stoppedError is the token's own refusal: the watch ends on it and the state stands as it was.
type stoppedError struct {
	status int
	detail string
}

func (e *stoppedError) Error() string {
	why := "it is inactive or ran out"
	if e.status == http.StatusForbidden {
		why = "it has not the scope"
	}
	line := fmt.Sprintf("the server answers %d for the token in %s: %s; mint one where the server runs "+
		"(capsa token create --name watch --scopes write), set it where the command reads it, and run the watch "+
		"again — the state is kept", e.status, tokenEnv, why)
	if e.detail != "" {
		return line + " (" + e.detail + ")"
	}
	return line
}

// watchState is the file of a watched folder, <home>/watch/<slug>.json: for a path, the SHA-256 of what the
// last pass sent. It stands in capsa's home and never in the folder — a person's folder is not capsa's to
// write in. A lost file is a first pass again: the door itself stores nothing twice.
type watchState struct {
	Version int `json:"version"`
	// Cursor is the place of the change feed the store → the folder reads from, the head of the last
	// export a pass completed.
	Cursor int64             `json:"cursor"`
	Files  map[string]string `json:"files"`
	// Gone is, for a path the folder no longer holds, the hash of what was last sent for it: the store's
	// own copy of it — seen again by an export of the watch's import — is never written back.
	Gone map[string]string `json:"gone,omitempty"`
	// Remote is, for a path, the SHA-256 of the store's file as the last pass saw it — what the watch sent
	// for it, or what an export gave. In the Obsidian way a note is never the store's bytes, so this alone
	// says whether the store changed a concept or holds the watch's own send.
	Remote map[string]string `json:"remote,omitempty"`
	// Refused is, for a source's path, the SHA-256 the file's door refused by name — over the server's
	// bound, a format no reader takes, a reader that failed, a name the door refuses. It is said once and
	// sent again when the bytes change; a source of another hash is sent as any other.
	Refused map[string]string `json:"refused,omitempty"`
}

// loadWatchState reads the state file; none, or one that is not the state's, is an empty state — and is
// said so: a watch with no state takes the store's side whole, since the beginning.
func loadWatchState(path string) (watchState, bool, error) {
	st := watchState{Version: watchStateVersion, Files: map[string]string{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, false, nil
	}
	if err != nil {
		return st, false, fmt.Errorf("reading the state file: %w", err)
	}
	var read watchState
	whole := json.Unmarshal(data, &read) == nil && read.Version == watchStateVersion && read.Files != nil
	if !whole {
		return st, false, nil
	}
	if read.Remote == nil {
		read.Remote = map[string]string{}
	}
	if read.Gone == nil {
		read.Gone = map[string]string{}
	}
	if read.Refused == nil {
		read.Refused = map[string]string{}
	}
	return read, true, nil
}

// save writes the state file in place of the old one: a rename, so a run cut while it writes leaves the
// last whole state. Only the user reads it: the paths of a person's files are no one else's.
func (s watchState) save(path string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("the state was not encoded: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("the directory of the state: %w", err)
	}
	f, err := os.CreateTemp(dir, ".watch-*.tmp")
	if err != nil {
		return fmt.Errorf("a temporary file beside the state: %w", err)
	}
	tmp := f.Name()
	if _, err = f.Write(append(data, '\n')); err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err == nil {
		err = os.Chmod(tmp, 0o600)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("writing the state file: %w", err)
	}
	return nil
}

// snapshot is a folder as a walk saw it: every Markdown file under it with the SHA-256 of its bytes and
// their count, and the paths of those that could not be read. The archive of a pass is packed from these
// bytes and no others.
type snapshot struct {
	sums   map[string]string
	sizes  map[string]int64
	unread []string
	// sources are the Documents' sources the folder holds — files/<sha256>, as an export writes one — by
	// name, with the count of bytes the walk saw. A source is no concept's file: it is not compared with
	// the state, counted or pruned, and goes with the archive the Markdown is packed into. Its name is
	// the hash its bytes must have, read at the pack and nowhere else.
	sources map[string]int64
	// srcs are the folder's own sources — files of a format a reader takes — by path, with the hash of
	// their bytes and its count: sent by the file's door and held by the state as a Markdown file is.
	srcs map[string]sourceFile
	// cache is the run's memory of what hashing a source saw; nil, every walk hashes anew.
	cache *sourceCache
}

// movedUnder walks the folder again and names a file of the snapshot that is gone or holds other bytes
// now; "" when each stands as it was hashed. A file new since the walk is nobody's: the next pass sends it.
func (s *snapshot) movedUnder(dir string) string {
	now, err := walkFolder(dir, s.cache)
	if err != nil {
		return "" // the pack's own walk says why
	}
	for p, sum := range s.sums {
		if now.sums[p] != sum {
			return p
		}
	}
	return ""
}

// watchTakes says whether a file of the folder is the watch's: a regular Markdown file, and not a
// conflict's. A dot-path never reaches it — the walk leaves it out — and a link is no file of the
// folder's to send.
func watchTakes(rel string, d fs.DirEntry) bool {
	return d.Type().IsRegular() && strings.HasSuffix(strings.ToLower(d.Name()), ".md") && !strings.HasSuffix(rel, watchConflict)
}

// sourceSize is whether a file of the folder is a Document's source the archive may carry — a regular
// file named files/<sha256>, no larger than the door takes — and how many bytes the walk saw in it. The
// bytes are said at the pack to be the name's or the file is left out.
func sourceSize(rel string, d fs.DirEntry) (int64, bool) {
	if !d.Type().IsRegular() {
		return 0, false
	}
	if _, ok := service.SourceOf(rel); !ok {
		return 0, false
	}
	info, err := d.Info()
	if err != nil || info.Size() > maxSource {
		return 0, false
	}
	return info.Size(), true
}

// walkFolder reads the folder as the import's scan reads it and hashes every Markdown file. A file that
// cannot be read is counted by its path and sent never: one vanishing under an atomic save is read by the
// next walk. Under --prune such a file holds the pass's archive (errUnread): the door would prune by its
// absence.
func walkFolder(dir string, cache *sourceCache) (snapshot, error) {
	s := snapshot{sums: map[string]string{}, sizes: map[string]int64{}, sources: map[string]int64{}, srcs: map[string]sourceFile{}, cache: cache}
	err := walkFiles(dir, func(rt *os.Root, rel string, d fs.DirEntry) error {
		if watchTakesSource(rel, d) {
			s.sumSource(rt, rel, d)
			return nil
		}
		if !watchTakes(rel, d) {
			if size, ok := sourceSize(rel, d); ok {
				s.sources[rel] = size
			}
			return nil
		}
		sum, size, ok := sumOf(rt, rel)
		if !ok {
			s.unread = append(s.unread, rel)
			return nil
		}
		s.sums[rel], s.sizes[rel] = sum, size
		return nil
	})
	return s, err
}

// sumOf is the SHA-256 of a file's bytes and how many there are, read through the root — a link swapped in
// under the walk cannot lead outside the folder — and whether they could be read.
func sumOf(rt *os.Root, rel string) (sum string, size int64, ok bool) {
	f, err := rt.Open(rel)
	if err != nil {
		return "", 0, false
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, false
	}
	return hex.EncodeToString(h.Sum(nil)), n, true
}

// watchCounts is a pass's line: the files the walk saw — those it carries for a change (sent) and the rest
// (unchanged) — those among them the store did not take as the folder has them (failed), those the folder
// no longer holds (gone) and those that could not be read (unread). Nothing of a file's content is here.
type watchCounts struct {
	sent, unchanged, failed, gone int
	took                          time.Duration
	unread                        []string
	// note is the door's own account of what it left, by counts, when it left something.
	note string
	// refused counts, among the sent, the sources the file's door refused by name; said is each one's
	// line — the path and the status — printed once, in the pass that asked.
	refused int
	said    []string
	// skipped is, in the Obsidian way, the paths of the notes the adapter could not convert: they are
	// left out of the archive, and each is one of failed.
	skipped []string
	// store is what the pass took from the store into the folder.
	store storeCounts
}

// seen is how many Markdown files the walk found, read or not.
func (n *watchCounts) seen() int { return n.sent + n.unchanged + len(n.unread) }

// line is the pass's report, one line of counts and the time it took.
func (n *watchCounts) line(slug string) string {
	line := fmt.Sprintf("watch %s: %d sent, %d unchanged, %d failed", slug, n.sent, n.unchanged, n.failed)
	if n.gone > 0 {
		line += fmt.Sprintf(", %d gone", n.gone)
	}
	if len(n.unread) > 0 {
		line += fmt.Sprintf(", %d not read", len(n.unread))
	}
	if n.refused > 0 {
		line += fmt.Sprintf(", %d refused", n.refused)
	}
	return line + fmt.Sprintf(", %d ms", n.took.Milliseconds())
}

// compare sets the state's files against the folder: a path whose hash stands is unchanged, any other is
// sent; a path of the state the folder no longer holds is gone.
func compare(sent map[string]string, now snapshot) watchCounts {
	var n watchCounts
	for p, sum := range now.sums {
		if sent[p] == sum {
			n.unchanged++
		} else {
			n.sent++
		}
	}
	for p := range sent {
		// A source is counted by countSources: its path names a format a reader takes.
		if _, ok := now.sums[p]; !ok && !sourcePath(p) {
			n.gone++
		}
	}
	return n
}

// watch is one watched folder against one server.
type watch struct {
	dir, slug string
	cl        *remote
	prune     bool
	interval  time.Duration
	// from is the Obsidian way when it is set: the folder is a vault, converted where it stands.
	from string
	// path is the state file's; state is what it held at the start and what the last pass wrote.
	path  string
	state watchState
	// afterWalk stands between the walk and what follows it; a test moves a file there.
	afterWalk func()
	// timer makes what the watch waits on — the quiet window, the interval and a backoff. Nil is the
	// clock's own; a test's fires when the test steps it, so a pass is taken when the test says.
	timer func(time.Duration) watchTimer
	// passed says a pass ended, whatever it found, before the watch waits again. Nil: nobody is told.
	passed chan struct{}
	// fresh says no state stood at the start: the store's side is taken whole, since the beginning.
	fresh bool
	// trashed is the base's trash as a pass read its listing: a path it holds, by the name the listing
	// gives it. A pass's own: it is read at the first 404 the concept's door answers, kept only whole, and
	// the pass after reads it again.
	trashed map[string]bool
	// cache is the run's: what the walk saw when it last hashed a source.
	cache sourceCache
}

func newWatch(dir, slug string, cl *remote, prune bool, interval time.Duration, from string) (*watch, error) {
	home, err := capsa.DefaultHome()
	if err != nil {
		return nil, fmt.Errorf("watch: %w", err)
	}
	path := filepath.Join(home, watchDirName, slug+".json")
	state, stood, err := loadWatchState(path)
	if err != nil {
		return nil, fmt.Errorf("watch: the state of %s: %w", slug, err)
	}
	return &watch{dir: dir, slug: slug, cl: cl, prune: prune, interval: interval, from: from, path: path, state: state, fresh: !stood, cache: sourceCache{seen: map[string]sourceStamp{}}}, nil
}

// pass walks the folder, sends it as one archive when it differs from the state, and answers its counts.
// The archive is the folder's Markdown whole, as `capsa import --dir` sends a directory: the door stores
// what differs and leaves the rest, so the pass's own comparison says only whether to send. The state
// becomes the walk's snapshot after a pass the door completed — and only then: what was not stored must be
// sent again. A file gone from the folder is dropped from the state and deprecates nothing, unless
// --prune asked the door to take it. A file the walk could not read is in no archive: under --prune the
// pass is held before anything of it goes, store or folder (errUnread), for the door would take its concept
// as gone.
func (w *watch) pass(ctx context.Context, dry bool) (watchCounts, error) {
	started := time.Now()
	w.trashed = nil // the listing is a pass's own: a refusal of it is not the pass after's
	now, err := walkFolder(w.dir, &w.cache)
	if err != nil {
		return watchCounts{}, fmt.Errorf("watch %s: %w", w.slug, err)
	}
	n := compare(w.state.Files, now)
	refused := maps.Clone(w.state.Refused)
	n.countSources(w.state.Files, refused, nil, now)
	n.took, n.unread = time.Since(started), now.unread
	if dry {
		return n, nil
	}
	if w.prune && len(now.unread) > 0 {
		// The archive would stand without a file the walk saw, and the door — asked to prune — would take
		// its concept to the trash for an absence that is not one. The pass is held before anything of it
		// goes — the feed's export into the folder, the concept's door, the sources, as the archive — as
		// the import of a directory is refused on a file it cannot read: a source the file's door stored
		// would stand in its X.md's place while the archive waits. The state stands and the folder is
		// walked again.
		return n, fmt.Errorf("%s: %w", strings.Join(now.unread, ", "), errUnread)
	}
	if w.afterWalk != nil {
		w.afterWalk()
	}
	// The feed first: what comes from the store is in the folder — and known to the store — before
	// anything of the folder goes to it. In the Obsidian way a note that stands is never written over; the
	// pull counts what it left and the folder's change still goes.
	synced := maps.Clone(w.state.Files)
	c, err := w.pull(ctx, &now, synced)
	c.refusedStood = refused
	if err == nil {
		err = w.send(ctx, &c, &now)
	}
	sent := 0
	if err == nil {
		// The sources go before the archive of Markdown: the text the door reads from a source is
		// the concept's until X.md beside it is stored over it.
		sent, err = w.sendSources(ctx, &n, &c, &now, synced)
	}
	refusedSoFar, said := n.refused, n.said
	if err != nil {
		n.took = time.Since(started)
		return n, err
	}
	n, n.store = compare(synced, now), c
	n.refused, n.said = refusedSoFar, said
	// quiet is the Markdown's own: nothing of it to send and nothing gone. A source alone sends by the
	// file's door and never brings the archive to the import's door.
	quiet := n.sent == 0 && n.gone == 0
	n.countSources(w.state.Files, refused, c.brought, now)
	if quiet {
		// Nothing to send.
		w.follow(synced, w.stood(now))
		if len(n.unread) == 0 && !n.store.asked && sent == 0 {
			return n, errNothingToSend
		}
		return n, w.save()
	}
	if n.sent == 0 && n.gone > 0 && !w.prune && w.from == "" {
		// A file gone alone deprecates nothing: it is dropped from the state, and with --prune the door
		// is asked to take it from the store by the next pass that sends. In the Obsidian way it is a
		// change like another — a link to the note is left as written now — and the folder goes again.
		w.follow(w.state.Files, w.stood(now))
		if n.gone == 0 && len(n.unread) == 0 {
			return n, errNothingToSend
		}
		return n, w.save()
	}
	st, pack, err := w.post(ctx, now)
	if err != nil {
		return n, answered(w.slug, err)
	}
	if !st.Complete {
		return n, fmt.Errorf("watch %s: %w", w.slug, errWatchIncomplete)
	}
	n.failed, n.note, n.skipped = st.Kept+st.Conflicts+st.ClaimedLeft+len(pack.skipped), doorNote(&st), pack.skipped
	if st.Kept+st.Conflicts > 0 {
		// The door keeps a file of a concept changed in capsa since the last import wrote it, or one no
		// import wrote. What the pass carried for a change goes through the concept's door; a file the
		// folder did not change is found by the feed of the next pass.
		if err := w.throughDoor(ctx, &n, &c, now, synced, &st, pack); err != nil {
			return n, err
		}
		return n, nil
	}
	if st.Prune != nil && st.Prune.NeedsYes {
		n.note = strings.TrimSpace(n.note + " " + fmt.Sprintf("the prune took nothing: %d would go, more than a tenth of "+
			"what an import gave", st.Prune.WouldDelete))
	}
	// What the archive carried is what the store holds for it: a note the person lets go is not brought
	// back by the store's own copy.
	if w.state.Remote == nil {
		w.state.Remote = map[string]string{}
	}
	maps.Copy(w.state.Remote, pack.sent)
	w.follow(synced, w.stood(now))
	return n, w.save()
}

// follow makes the state's files the walk's, and a path the folder no longer holds keeps the hash of what
// was last in the store for it: a later export of the watch's own import does not bring back a file the
// person deleted. A path that comes back is forgotten.
func (w *watch) follow(was, now map[string]string) {
	for p, sum := range was {
		if _, there := now[p]; !there {
			if w.state.Gone == nil {
				w.state.Gone = map[string]string{}
			}
			w.state.Gone[p] = sum
		}
	}
	for p := range now {
		delete(w.state.Gone, p)
	}
	w.state.Files = now
}

// noBundleError is the door's 404: the store holds no bundle of that name for this token. The door makes a
// bundle never — one is made where the database is, by an import, or on the server by an administrator —
// and one outside a restricted token's list answers as an unknown one. The watch does not end on it: the
// bundle made, the pass that is taken again goes in.
type noBundleError struct {
	refusal
	slug string
}

func (e *noBundleError) Error() string {
	line := fmt.Sprintf("the store holds no bundle %s for this token: the door makes none — make it with POST "+
		"/api/admin/bundles on the server, or import the folder once where the database is (capsa import --dir DIR "+
		"--slug %s); the state is kept", e.slug, e.slug)
	if e.detail != "" {
		return line + " (" + e.detail + ")"
	}
	return line
}

// answered is what becomes of a door that answered with an error. The token's own refusal ends the watch
// and the state stands as it was — what was not stored must be sent again. Anything else — a server not
// reached, in fault, or a refusal of the files — leaves the state as it stands too: the same pass is taken
// again, and a refusal the person must cure is said until they do.
func answered(slug string, err error) error {
	if a, ok := errors.AsType[refusal](err); ok {
		switch a.status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return &stoppedError{status: a.status, detail: a.detail}
		case http.StatusNotFound:
			return &noBundleError{refusal: a, slug: slug}
		}
	}
	return err
}

// doorNote is the door's account, by counts, of the files it did not store as the folder has them. The
// route's document carries counts and never a path, so a count is all a client can name. A file left in
// the trash is apart: the store holds it as the folder has it, and the delete in capsa stands.
func doorNote(st *service.ImportStats) string {
	if st.Kept+st.Conflicts+st.ClaimedLeft+st.KeptTrashed == 0 {
		return ""
	}
	note := ""
	if st.Kept+st.Conflicts+st.ClaimedLeft > 0 {
		note = fmt.Sprintf("the store did not take them as the folder has them: %d kept (changed in capsa since the last import), "+
			"%d in conflict, %d held by a live lease", st.Kept, st.Conflicts, st.ClaimedLeft)
	}
	if st.KeptTrashed > 0 {
		if note != "" {
			note += "; "
		}
		note += fmt.Sprintf("%d left in the trash (deleted in capsa, and its file says what the concept stores)", st.KeptTrashed)
	}
	return note
}

// save writes the state after a pass that succeeded; a state not written is a pass that did not.
func (w *watch) save() error {
	if err := w.state.save(w.path); err != nil {
		return fmt.Errorf("watch %s: %w", w.slug, err)
	}
	return nil
}

// post sends the folder as one archive to the import's door and reads its document. The body is the walk
// itself, as `capsa import --dir` sends a directory: nothing is held but a buffer, and no temporary file.
// The bytes are the walk's: the pack reads each file against the hash the walk made of it (now).
func (w *watch) post(ctx context.Context, now snapshot) (service.ImportStats, packResult, error) {
	var st service.ImportStats
	var none packResult
	pr, pw := io.Pipe()
	packed := make(chan packResult, 1)
	go func() {
		if w.from != "" {
			packed <- packVault(pw, w.dir, now)
			return
		}
		packed <- packResult{err: packMarkdown(pw, w.dir, now)}
	}()
	q := url.Values{}
	if w.prune {
		q.Set(keyPrune, "true")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.cl.bundleURL(w.slug, "import", q), pr)
	if err != nil {
		_ = pr.Close()
		// The walk ends with the closed pipe; an error of its own is the answer.
		if res := <-packed; res.err != nil && !errors.Is(res.err, io.ErrClosedPipe) {
			return st, none, res.err
		}
		return st, none, fmt.Errorf("the request could not be made: %w", err)
	}
	req.Header.Set("Content-Type", apiMIME)
	res, err := w.cl.send(req)
	_ = pr.Close() // the walk ends when the request does
	pack := <-packed
	if errors.Is(pack.err, errFolderMoved) {
		// The folder's own doing, whatever the door answered to the cut archive.
		return st, none, pack.err
	}
	if err != nil {
		if pack.err != nil && !errors.Is(pack.err, io.ErrClosedPipe) {
			return st, none, pack.err
		}
		return st, none, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return st, none, readRefusal(res)
	}
	if pack.err != nil {
		return st, none, pack.err
	}
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
		return st, none, fmt.Errorf("the server's answer is not the import's document: %w", err)
	}
	return st, pack, nil
}

// packMarkdown writes the folder's Markdown as the route's archive to w — one regular file an entry under
// its name relative to the root, `/` between its parts, in the walk's order — and the Documents' sources
// under files/<sha256> — and closes w with the walk's error when there is one. Each entry is the bytes the
// walk hashed, and no others: a file the walk did not see is left to the next pass, and one gone or changed
// since is errFolderMoved — the archive ends cut, so the door stores nothing of it and --prune takes
// nothing for an absence the walk did not see.
func packMarkdown(w *io.PipeWriter, dir string, now snapshot) error {
	zw := gzip.NewWriter(w)
	tw := tar.NewWriter(zw)
	packed := make(map[string]bool, len(now.sums))
	err := walkFiles(dir, func(rt *os.Root, rel string, d fs.DirEntry) error {
		if !watchTakes(rel, d) {
			if size, seen := now.sources[rel]; seen {
				return putSource(tw, rt, rel, size)
			}
			return nil
		}
		sum, seen := now.sums[rel]
		if !seen {
			return nil // new since the walk: the next pass sends it
		}
		if err := putHashed(tw, rt, rel, sum, now.sizes[rel]); err != nil {
			return err
		}
		packed[rel] = true
		return nil
	})
	if err == nil {
		// A file of the walk the second walk did not meet is gone: its absence from the archive would be
		// the prune's to act on.
		for p := range now.sums {
			if !packed[p] {
				err = fmt.Errorf("%s: %w", p, errFolderMoved)
				break
			}
		}
	}
	if err == nil {
		err = tw.Close()
	}
	if err == nil {
		err = zw.Close()
	}
	_ = w.CloseWithError(err)
	if err != nil {
		return fmt.Errorf("the directory was not packed: %w", err)
	}
	return nil
}

// putSource is a Document's source of the folder in the archive. Its name is the hash its bytes must
// have: read once, they are — and the file goes in as putHashed writes one, against the walk's count;
// are not, and it is left out — a person's file under a source's name, which the door would refuse. A
// source the walk did not see waits for the next pass, as a Markdown file new does.
func putSource(tw *tar.Writer, rt *os.Root, rel string, size int64) error {
	sum, _ := service.SourceOf(rel)
	got, _, ok := sumOf(rt, rel)
	if !ok || got != sum {
		return nil
	}
	return putHashed(tw, rt, rel, sum, size)
}

// putHashed is one file of the archive as the walk hashed it: the count the walk saw in the header, the
// bytes read through the root and hashed as they are copied. A file the root cannot open, one that reads
// to another count or to another hash, is errFolderMoved under its path.
func putHashed(tw *tar.Writer, rt *os.Root, rel, sum string, size int64) error {
	f, err := rt.Open(rel)
	if err != nil {
		return fmt.Errorf("%s: %w", rel, errFolderMoved)
	}
	defer func() { _ = f.Close() }()
	if err := tw.WriteHeader(&tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: archiveMode, Size: size}); err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tw, h), f)
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != sum {
		return fmt.Errorf("%s: %w", rel, errFolderMoved)
	}
	return nil
}

// once is one pass: `--once`, the way of a cron, and `--dry-run`, which walks and reports and sends
// nothing. The line is printed whatever the pass found; the paths of what could not be read follow it.
// A file that moved under the pass, or one that could not be read under --prune, is said alone: nothing was
// sent, and there are no counts to print.
func (w *watch) once(ctx context.Context, out io.Writer, dry bool) error {
	n, err := w.pass(ctx, dry)
	if errors.Is(err, errFolderMoved) || errors.Is(err, errSourceMoved) || errors.Is(err, errUnread) {
		_, _ = fmt.Fprintf(out, "watch %s: %v\n", w.slug, err)
		return err
	}
	w.report(out, &n)
	if errors.Is(err, errNothingToSend) {
		return nil // the line said it: the folder is as the last pass sent it
	}
	return err
}

// report prints a pass's lines: its line of counts, the door's account of what it left, and the paths of
// the files that could not be read. Counts and paths: never a content, on either stream.
func (w *watch) report(out io.Writer, n *watchCounts) {
	if n.store.took() {
		_, _ = fmt.Fprintln(out, n.store.line(w.slug))
	}
	_, _ = fmt.Fprintln(out, n.line(w.slug))
	if n.note != "" {
		_, _ = fmt.Fprintf(out, "watch %s: %s\n", w.slug, n.note)
	}
	for _, p := range n.unread {
		_, _ = fmt.Fprintf(out, "watch %s: %s was not read\n", w.slug, p)
	}
	for _, line := range n.said {
		_, _ = fmt.Fprintf(out, "watch %s: %s\n", w.slug, line)
	}
	for _, p := range n.skipped {
		_, _ = fmt.Fprintf(out, "watch %s: %s was not converted\n", w.slug, p)
	}
}

// over says whether the context ended: Ctrl-C, or a stop.
func over(ctx context.Context) bool { return ctx.Err() != nil }

// run is the watch: a first pass, then a pass whenever the folder wakes it — an event, then the quiet
// window — and at least every interval, until the context ends. A pass the door did not complete, and one
// that --prune holds for a file that could not be read (errUnread), is taken again after a wait that doubles
// to a minute, whatever the folder does meanwhile; a token the server refuses ends the watch.
func (w *watch) run(ctx context.Context, out io.Writer) error {
	k, err := newWake(w.dir, w.timer)
	if err != nil {
		return err
	}
	defer k.close()
	backoff := watchBackoff
	first, unwatched := true, ""
	for {
		w.watchDirs(k, out, &unwatched)
		n, err := w.pass(ctx, false)
		if first {
			// The folder's count and the server it goes to, said once from the first walk.
			_, _ = fmt.Fprintln(out, w.startLine(&n))
			first = false
		}
		if over(ctx) {
			// Ctrl-C: a pass in flight ended at the door's own transaction; one that succeeded is reported.
			if err == nil || errors.Is(err, errNothingToSend) {
				w.report(out, &n)
			}
			return nil
		}
		retry := false
		wait := w.interval
		switch {
		case errors.Is(err, errNothingToSend):
		case err == nil:
			w.report(out, &n)
			backoff = watchBackoff
		case errors.Is(err, errFolderMoved), errors.Is(err, errSourceMoved):
			// A save in flight: nothing reached the door whole and the state stands. The folder's own event
			// wakes the next pass, or the interval does.
			_, _ = fmt.Fprintf(out, "watch %s: %v\n", w.slug, err)
		default:
			stopped, is := errors.AsType[*stoppedError](err)
			if is {
				return stopped
			}
			if !errors.Is(err, errUnread) {
				// A file that could not be read is said alone, as a move is: the counts are of a send that
				// did not happen.
				w.report(out, &n)
			}
			_, _ = fmt.Fprintf(out, "watch %s: %v; the pass is taken again in %s\n", w.slug, err, backoff)
			wait, retry = backoff, true
			backoff = min(2*backoff, watchBackoffMax)
		}
		if w.passed != nil {
			select {
			case w.passed <- struct{}{}:
			default: // a pass ended: one word is enough for whoever waits
			}
		}
		if !retry {
			// An event, then the quiet window; or the interval.
			if !k.due(ctx, w.interval) {
				return nil
			}
			continue
		}
		timer := timerOf(w.timer, wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C():
		}
	}
}

// watchDirs watches the directories made since the last pass. One the watcher cannot take is said once:
// its files are still walked at the interval, as a dropped event's are.
func (w *watch) watchDirs(k *wake, out io.Writer, unwatched *string) {
	if err := k.watchAll(w.dir); err != nil && err.Error() != *unwatched {
		*unwatched = err.Error()
		_, _ = fmt.Fprintf(out, "watch %s: %v; the files under it are walked at the interval\n", w.slug, err)
	}
}

// startLine names the folder, how many Markdown files the first walk saw, and the server they go to. The
// address is shown without what a URL may carry before its host.
func (w *watch) startLine(n *watchCounts) string {
	base := w.cl.base
	if u, err := url.Parse(base); err == nil {
		u.User = nil
		base = u.String()
	}
	return fmt.Sprintf("watch %s: %d Markdown files under %s, base %s", w.slug, n.seen(), w.dir, base)
}

// newWatchCmd is `capsa watch`: a folder's Markdown goes into the store as the folder changes.
func newWatchCmd(c *cli) *cobra.Command {
	var dir, slug, from string
	var prune, once, dryRun bool
	var interval time.Duration
	var plan door
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Send a folder's Markdown to a server's store as the folder changes",
		Long: `Send a folder's Markdown to a server's store as the folder changes.

capsa watch is a client of a server (CAPSA_SERVER_URL, a token in CAPSA_TOKEN that may write), as capsa
import is: the folder is where it stands — a vault on a laptop, the server elsewhere — and capsa serve
grows no thread, no folder and no token of its own.

At the start the folder is walked whole, and what differs from the last pass goes in as one archive through
the import's door: the folder's Markdown as capsa import takes it. Then a change in the folder wakes a
pass, and at least every --interval a pass walks what is there: a file's SHA-256 says whether it changed.
An event is a wake-up alone — a doubled or a dropped one costs nothing.

Not concepts: .obsidian/, .trash/, a dot-file, a symbolic link, anything but Markdown, and
name.conflict.md. A Document's source under files/<sha256> — as an export writes one — goes with the
archive as the export carries it and is counted as no file: the door stores it by its hash. A file
removed from the folder deprecates nothing by itself: it is counted (gone) and
taken from the store only with --prune, as the import's own flag is opt-in.

A file of a format a reader takes — a PDF, a picture, a DOCX, an XLSX, a text, an
HTML page — is a Document's source: it goes to the store by the file's door, one
request a file, the bytes as they stand, and its text comes back beside it as
X.md. A Document is two files in the folder, X.md and X.<ext>, under one name.
A source is hashed again only when its size or its time of modification moved.
The door's refusal by name — over the server's bound (413), a format no reader
takes (415), a reader that failed (422), a name it refuses (400) — is said once
with the path and the status, and the file is sent again when its bytes change; a
send that fails is taken again by the next pass.

The state — the hash of what was sent for a path — stands in capsa's home, in watch/<slug>.json, never
in the folder. A lost state file is a first pass again.

--from obsidian stores an Obsidian vault: a wikilink becomes a link, a tag of the body goes into the
frontmatter. The vault is converted here, where the folder is — as capsa import converts it where the
database is — and what it became goes through the import's door. A note the conversion cannot read is
left out, and its path is said. Here a file gone is a change: a link to it is left as written, so the
folder goes again and deprecates nothing without --prune.

The archive of a pass is the bytes the walk hashed: a file that moves under the pass — a save in flight —
sends nothing, and the folder is walked again. A file the walk cannot read is left to the next walk; under
--prune it holds the pass — nothing is sent and nothing comes from the store while it cannot be read, for
the door would take its concept from the store — and the file is named.

The other direction, the store → the folder, is the feed first: at each pass the change feed is read
since the cursor the state keeps, and when it names the watched base one export since the cursor is
unpacked a file at a time — a file whose bytes differ is written as an editor saves, atomically; the
same bytes are nothing. A Document comes as its text and, under the Document's own name, its source:
X.<ext>, the extension by the bytes. A file of yours under that name is never written over — it is
left, counted, and goes to the store by the file's door — and a source you let go is not brought back. A
files/<sha256> the folder holds, as an export writes one, is the source itself: nothing is written beside
it. A concept deleted in the store keeps its file, and with --prune takes it to
.trash/ — made when absent, never erased; its source stays, it is your file. A delete is not undone in
silence: a file that says what the concept stores leaves it in the trash, and the door counts it
kept_trashed and names it — the first twenty paths. A file whose concept the door answers 404 for — one the
answer leaves unnamed, or one it counted kept — is looked for in the listing of the trash and left there too.
A file that differs from what the concept stores and from what the last import wrote — the file, the stored
content and the last import all differ — brings the concept back only as --yes writes a conflict; a file that
differs from what the concept stores while it is as the last import wrote it is written, and brings it back.
With no state file the first pass is a whole export, compared file by file, and brings every Document as its
text beside its source — and so is a pass after the base moved into a database of its own: the export's door
refuses every cursor below the move, and the watch asks the export whole.

A conflict is a file changed on both sides — in the folder since the last pass, and in the store since
the cursor. The store's version is written to name.conflict.md beside, its first line saying whose
change it was and when; the folder's version goes to the store through the concept's door, with the
version the store stands at. Your file is as you left it; the conflict file is never sent to the store,
and goes when you delete it. A third change is refused by the door and is the next pass's conflict. In
the Obsidian way a note that stands is never written over: no note comes back from the store as it was
written. A concept the vault lacks is written, a file the watch itself wrote is written over when the
store changes it, a person's note the store changed is left and counted, and a conflict's folder version
goes to the store converted.

--once is one pass and exit 0: the way of a cron. --dry-run walks and reports, and sends nothing. Ctrl-C
ends the pass in flight. A server not reached is asked again, with a backoff to 60 s. A token the server
refuses (401, 403) stops the watch, exit 1, and keeps the state. The door makes no bundle: a slug the
store does not hold is refused (404), the line names what to run, and the pass is taken again.`,
		Args: cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// The flags are answered before any configuration is read.
			if slug != "" && !service.ValidSlug(slug) {
				return usagef("--slug is not a bundle's: %q", slug)
			}
			if interval <= 0 {
				return usagef("--interval is a duration above zero, not %q", interval)
			}
			if from != "" && from != service.FromObsidian {
				return usagef("--from knows obsidian alone, not %q", from)
			}
			// The door is read before the root's hook reads a file, as `capsa mcp` reads it.
			var err error
			plan, err = c.throughDoor(func() error { return cmd.Parent().PersistentPreRunE(cmd, nil) })
			if err != nil {
				return err
			}
			// The watch is a client alone: with no server named anywhere it has no door.
			if !plan.environment && c.cfg.ServerURL == "" {
				return usagef("%s is required: capsa watch is a client of a server — it sends the folder to that server's import "+
					"door; name the server where the command reads it (the process's environment, or an env file)", serverEnv)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dir == "" || slug == "" {
				return usagef("watch needs --dir and --slug")
			}
			cl, err := c.clientOf(plan)
			if err != nil {
				return err
			}
			w, err := newWatch(dir, slug, cl, prune, interval, from)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if once || dryRun {
				return w.once(ctx, cmd.ErrOrStderr(), dryRun)
			}
			err = w.run(ctx, cmd.ErrOrStderr())
			if over(ctx) {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "watch %s: stopped\n", slug)
				return nil
			}
			if err != nil {
				return fmt.Errorf("watch %s: %w", slug, err)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "the folder to watch")
	cmd.Flags().StringVarP(&slug, "slug", "s", "", "bundle slug")
	cmd.Flags().BoolVarP(&prune, "prune", "p", false, "take from the store the concepts of the files the folder no longer holds (what was written in capsa stays)")
	cmd.Flags().BoolVar(&once, "once", false, "one pass and exit: the way of a cron")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "walk and report what would be sent; send nothing")
	cmd.Flags().StringVar(&from, "from", "", "what the folder is: obsidian stores an Obsidian vault, converted here, where the folder is (a wikilink becomes a link, a tag of the body goes into the frontmatter)")
	cmd.Flags().DurationVar(&interval, "interval", watchInterval, "a pass walks the folder at least this often, an event dropped or not (a duration, 2s by default)")
	return cmd
}

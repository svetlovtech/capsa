package main

import (
	"archive/tar"
	"bytes"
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
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/service"
)

// The other direction of the watch: the store → the folder. Three doors stand and none is added. The
// change feed says that the watched base changed since the state's cursor; one export since the cursor
// brings what the base holds now, unpacked a file at a time — nothing is held but a file; and a file
// whose bytes differ from the folder's is written as an editor saves. The cursor moves when the export is
// read whole and never before — a failed feed read or export leaves it where it was, and the pass after reads
// the feed from there — and the state is written after a pass that completed, with the hashes, as the state
// of the first direction does.

const (
	// watchTrash is where a concept the store deleted takes its file under --prune: made when absent,
	// never erased, never read — a dot-path is no part of the bundle.
	watchTrash = ".trash"
	// watchTemp is the ending of a file's temporary name in the folder: a dot-file, so the walk never
	// sends it and an editor never lists it.
	watchTemp = ".tmp"
	// watchTempPrefix begins a temporary file's name.
	watchTempPrefix = ".capsa-"
	// maxFeed is the most bytes one page of the change feed takes.
	maxFeed = 16 << 20
)

// change is one row of the change feed as the door answers it: identifiers and a version, never a body.
type change struct {
	Cursor  int64     `json:"cursor"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Actor   string    `json:"actor"`
	Bundle  string    `json:"bundle"`
	Path    string    `json:"path"`
	Version int       `json:"version"`
}

// feed is one page of the change feed, oldest first.
type feed struct {
	Changes []change `json:"changes"`
	Next    int64    `json:"next"`
	HasMore bool     `json:"has_more"`
}

// put is one file the pass sends through the concept's door: the folder's version of a note changed on
// both sides. The version is the one the feed's last row named for the path — the version the store stood
// at when the export was made — and is sent as expected_version, so a third change is refused and never
// overwritten. A path no row names has none. In the Obsidian way data is the note converted, as the
// archive would carry it; in the plain way the file's own bytes are read at the send.
type put struct {
	name    string
	version int
	named   bool
	data    []byte
}

// storeCounts is what a pass took from the store: the files written into the folder, the conflicts — a
// file changed in the folder since the last pass while the store holds other bytes: the store's version
// beside it in a conflict file, the folder's sent through the concept's door —, those left as the person
// has them (a file the store deleted after the person changed it, or the store's own copy of what the
// watch last sent, which is written nowhere) and the files of the concepts the store deleted: taken to
// .trash/ under --prune, left where they stand otherwise.
type storeCounts struct {
	written, left, trashed int
	conflicts              int
	// puts are the conflicts' folder versions, to send before anything else leaves.
	puts []put
	// remote is the store's file of a path as this pass saw it, by name: the state's as the pass began,
	// and what the export and the concept's door gave since. It becomes the state's after a pass that
	// completed.
	remote map[string]string
	// vault is the vault converted this pass, by a file's name, and converted says it was read: once a pass.
	vault     map[string][]byte
	converted bool
	// cursor is the head the export named: where the next pass reads the feed from.
	cursor int64
	// asked says an export was read: the pass has a line of its own.
	asked bool
	// rows is the feed's last row of each path, when there is one.
	rows map[string]*change
	// ours names, by a concept's file, what the file's door wrote this pass from a source: its text is
	// the source's as just read, and a Markdown file beside it is no change of the store's own.
	ours map[string]bool
	// refusedStood is the state's refused as the pass began, and brought the sources the pass wrote
	// into the folder from the store: the line counts by them, not by what the state becomes.
	refusedStood map[string]string
	brought      map[string]bool
}

// took says the pass brought something from the store: a line of its own; an export that took nothing
// moves the cursor and is not spoken of.
func (c *storeCounts) took() bool {
	return c.written+c.conflicts+c.left+c.trashed > 0
}

// line is the pass's account of what came from the store.
func (c *storeCounts) line(slug string) string {
	return fmt.Sprintf("watch %s: from the store %d written, %d conflicts, %d left, %d taken to %s/", slug, c.written, c.conflicts, c.left, c.trashed, watchTrash)
}

// pull is the store → the folder, the feed first. With a state, the feed is read since its cursor: no
// change of the watched base is nothing — the head stands in the state, and the next pass reads from
// there. A change of the base is one export since the cursor; with no state — a first sync, or one lost —
// the export is whole, since 0, compared file by file. A file is written when its bytes differ from the
// folder's and the folder's is as the last pass left it or is not there; the state then holds the hash of
// what was written (synced, and the snapshot the archive is packed from), so the folder → the store pass
// does not send it back. A file the person changed since the last pass is left as it stands, and the
// store's own copy of what the watch last sent is written nowhere. A failure leaves the cursor where it
// was: the pass is taken again. A base that moved into a database of its own after the cursor is refused
// by the export's door at every cursor below the move: the store's side is then taken whole.
func (w *watch) pull(ctx context.Context, now *snapshot, synced map[string]string) (storeCounts, error) {
	var c storeCounts
	since := w.state.Cursor
	head, rows, err := w.readFeed(ctx, since)
	if err != nil {
		return c, answered(w.slug, err)
	}
	if !w.fresh {
		if len(rows) == 0 {
			w.state.Cursor = head // the rows of other bases are not read again
			return c, nil
		}
	} else {
		// No state: the store's side whole, and the feed from the beginning for the rows — a file that
		// differs on both sides is a conflict here as anywhere, and its line names the change.
		since = 0
	}
	c.asked, c.rows = true, rows
	if c.remote = maps.Clone(w.state.Remote); c.remote == nil {
		c.remote = map[string]string{}
	}
	res, err := w.export(ctx, &since)
	if err != nil {
		return c, answered(w.slug, err)
	}
	if res.StatusCode == http.StatusConflict {
		// The base moved into a database of its own after the cursor: what changed before the move is
		// not in the feed the export reads, and the door refuses every cursor below it — a first sync's
		// 0 among them. The store's side is taken whole, as a lost state's is: the export with no
		// cursor, compared file by file. The rows read since the cursor are all the feed has of the
		// base — a change before the move has none, and a conflict of it is written without one.
		_ = res.Body.Close()
		if res, err = w.export(ctx, nil); err != nil {
			return c, answered(w.slug, err)
		}
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return c, answered(w.slug, readRefusal(res))
	}
	if mt, _, err := mime.ParseMediaType(res.Header.Get("Content-Type")); err != nil || mt != apiMIME {
		return c, fmt.Errorf("watch %s: the server answers %q, not an export's archive (%s)", w.slug, res.Header.Get("Content-Type"), apiMIME)
	}
	zr, err := gzip.NewReader(res.Body)
	if err != nil {
		return c, errNotRoute("not in gzip")
	}
	tr := tar.NewReader(zr)
	h, err := exportHead(tr)
	if err != nil {
		return c, fmt.Errorf("watch %s: %w", w.slug, err)
	}
	if err := w.take(tr, h, now, synced, rows, &c); err != nil {
		return c, err
	}
	// The gzip is read to its end: a stream that was cut does not read as a whole archive.
	if _, err := io.Copy(io.Discard, io.LimitReader(zr, maxTail)); err != nil {
		return c, fmt.Errorf("watch %s: %w", w.slug, errNotRoute("it ends early"))
	}
	c.cursor = h.Cursor
	w.state.Cursor, w.state.Remote = h.Cursor, c.remote
	return c, nil
}

// export asks the base's export: since a cursor, or whole when since is nil — the route's own whole
// export, which no move of the base refuses.
func (w *watch) export(ctx context.Context, since *int64) (*http.Response, error) {
	q := url.Values{}
	if since != nil {
		q.Set(keySince, strconv.FormatInt(*since, 10))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.cl.bundleURL(w.slug, "export", q), http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("the request could not be made: %w", err)
	}
	return w.cl.send(req)
}

// readFeed reads the change feed of the watched base since the cursor, a page at a time. It answers the
// head — where the next pass reads from — and the last row of each path, when there is one: whose
// change it was, when, and the version the concept stood at.
func (w *watch) readFeed(ctx context.Context, since int64) (head int64, rows map[string]*change, err error) {
	rows = map[string]*change{}
	for cursor := since; ; cursor = head {
		q := url.Values{"bundle": {w.slug}, "limit": {strconv.Itoa(service.MaxChangesLimit)}}
		if cursor > 0 {
			q.Set(keySince, strconv.FormatInt(cursor, 10))
		}
		var page feed
		if read := w.getJSON(ctx, "/api/v1/changes", q, &page); read != nil {
			return 0, nil, read
		}
		for i := range page.Changes {
			rows[page.Changes[i].Path+".md"] = &page.Changes[i]
		}
		head = page.Next
		if !page.HasMore {
			return head, rows, nil
		}
	}
}

// getJSON reads one route's document.
func (w *watch) getJSON(ctx context.Context, route string, q url.Values, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.cl.base+route+"?"+q.Encode(), http.NoBody)
	if err != nil {
		return fmt.Errorf("the request could not be made: %w", err)
	}
	res, err := w.cl.send(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return readRefusal(res)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxFeed)).Decode(into); err != nil {
		return fmt.Errorf("the server's answer is not the feed's document: %w", err)
	}
	return nil
}

// take walks the export's archive: the files of the removed concepts, then each entry — a concept's file, or
// a Document's source under files/<sha256>, written into the folder under the Document's own name
// (watch_name.go). An archive that is not what the route answers ends the pass with nothing more written.
func (w *watch) take(tr *tar.Reader, head service.ExportHead, now *snapshot, synced map[string]string, rows map[string]*change, c *storeCounts) error {
	n := w.namingOf(now, synced, c)
	defer n.over()
	for _, p := range head.Removed {
		if !plainPath(p) {
			return fmt.Errorf("watch %s: %w", w.slug, errNotRoute(apiExportMeta+" names a path that is not a concept's"))
		}
		name := p + ".md"
		if _, there := now.sums[name]; !there {
			continue
		}
		// Without --prune the file stays; and a file the person changed since the last pass is theirs — a
		// delete in the store takes no edit of theirs away.
		if !w.prune || now.sums[name] != synced[name] {
			c.left++
			continue
		}
		if err := w.trash(name); err != nil {
			return fmt.Errorf("watch %s: taking %s to %s: %w", w.slug, name, watchTrash, err)
		}
		delete(now.sums, name)
		delete(now.sizes, name)
		delete(synced, name)
		c.trashed++
	}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("watch %s: %w", w.slug, errNotRoute("it ends early"))
		}
		if sum, source := service.SourceOf(hdr.Name); source {
			if hdr.Typeflag != tar.TypeReg || hdr.Size > maxSource {
				return fmt.Errorf("watch %s: %w", w.slug, errNotRoute("a source that is not one of the route's"))
			}
			// A source is no concept's file: nothing is compared, nothing is sent back. It is named
			// under the Document whose file named it (watch_name.go).
			if err := n.take(sum, hdr.Size, tr); err != nil {
				return fmt.Errorf("watch %s: %w", w.slug, err)
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg || !entryName(hdr.Name) || hdr.Size > maxEntry {
			return fmt.Errorf("watch %s: %w", w.slug, errNotRoute("an entry that is not one of the route's"))
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxEntry+1))
		if err != nil || len(data) > maxEntry {
			return fmt.Errorf("watch %s: %w", w.slug, errNotRoute("an entry that could not be read to its end"))
		}
		if hdr.Name == apiIndex {
			continue // index.md is the person's: the store's is made from the bundle at an export
		}
		if err := w.takeFile(hdr.Name, data, now, synced, rows[hdr.Name], c); err != nil {
			return err
		}
		if err := n.note(hdr.Name, data); err != nil {
			return fmt.Errorf("watch %s: %w", w.slug, err)
		}
	}
}

// takeFile is one concept's file of the export against the folder's. The same bytes are nothing. A
// file changed in the folder since the last pass AND in the store — the export brings other bytes than
// the watch last sent for it — is a conflict: the store's version is written beside it and the folder's
// goes to the store through the concept's door; the person's file is not touched. The store's holding
// what the watch last sent is no change of its own: the folder's goes to the store and nothing comes
// back. A file that could not be read is left as it stands. The store's own copy of what the watch last sent, met by
// a folder that let the file go, is written nowhere: the person's delete stands and there is no loop.
// Anything else is the store's alone and is written.
func (w *watch) takeFile(name string, data []byte, now *snapshot, synced map[string]string, row *change, c *storeCounts) error {
	if w.from != "" {
		return w.takeNote(name, data, now, synced, row, c)
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	have, there := now.sums[name]
	switch {
	case there && have == digest:
		synced[name] = digest // the store holds it as the folder has it: nothing to send
	case slices.Contains(now.unread, name):
		c.left++
	case there && digest == synced[name]:
		// The store holds what the watch last sent: the change is the folder's alone, and goes to the
		// store with the archive. Nothing is written, and nothing is counted on the store's side.
	case there && have != synced[name]:
		if err := w.writeConflict(name, row, data); err != nil {
			return err
		}
		c.conflicts++
		c.puts = append(c.puts, put{name: name, version: versionOf(row), named: row != nil})
		synced[name] = have // the store will hold it as the folder has it: nothing more to send
	case !there && (synced[name] == digest || w.state.Gone[name] == digest):
		c.left++
	default:
		if err := w.write(name, data); err != nil {
			return fmt.Errorf("watch %s: writing %s: %w", w.slug, name, err)
		}
		now.sums[name], now.sizes[name] = digest, int64(len(data))
		synced[name] = digest
		delete(w.state.Gone, name)
		c.written++
	}
	return nil
}

// watchConflictMark begins the comment line every conflict file is written with: by it the watch knows
// its own file of an earlier pass and writes over it; another of that name is a person's and stands.
const watchConflictMark = "<!-- capsa: the store's version of "

// writeConflict puts the store's version of a file beside the person's, as <name>.conflict.md — the first
// free name when one stands that is not the watch's own. Its first line says whose change it was and
// when: the feed's actor and time, a name and never a secret. A change no row names — one before a move
// of the base, or one a row of the whole bundle carries — is said as made before this pass.
func (w *watch) writeConflict(name string, row *change, data []byte) error {
	who, when := "the store", ""
	if row != nil {
		if who = row.Actor; who == "" {
			who = "the store"
		}
		if when = row.At.UTC().Format(time.RFC3339); row.At.IsZero() {
			when = ""
		}
	}
	line := fmt.Sprintf("%s%s, as %s changed it before this pass.", watchConflictMark, name, who)
	if when != "" {
		line = fmt.Sprintf("%s%s, as %s changed it at %s.", watchConflictMark, name, who, when)
	}
	text := line + " The version that was in the folder went to the store; delete this file when it is read. -->\n" + string(data)
	to := strings.TrimSuffix(name, ".md") + watchConflict
	for i := 2; ; i++ {
		ours, err := w.ownConflict(to)
		if err != nil {
			return err
		}
		if ours {
			break
		}
		if i > 99 {
			return fmt.Errorf("watch %s: %s stands and is not the watch's own, as 98 beside it; the conflict is not written", w.slug, to)
		}
		to = fmt.Sprintf("%s.%d%s", strings.TrimSuffix(name, ".md"), i, watchConflict)
	}
	if err := w.write(to, []byte(text)); err != nil {
		return fmt.Errorf("watch %s: writing %s: %w", w.slug, to, err)
	}
	return nil
}

// ownConflict says whether nothing stands at name, or the watch's own conflict file does.
func (w *watch) ownConflict(name string) (bool, error) {
	rt, err := w.root()
	if err != nil {
		return false, err
	}
	defer func() { _ = rt.Close() }()
	f, err := rt.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, len(watchConflictMark))
	if _, err := io.ReadFull(f, head); err != nil {
		return false, nil
	}
	return string(head) == watchConflictMark, nil
}

// send takes the conflicts' folder versions to the store through the concept's door, before anything else
// leaves: each with the version the feed named. A door that answers 409 — the concept changed a third
// time since — refuses the pass: no state is written, and the next pass reads the new row and writes the
// conflict again.
func (w *watch) send(ctx context.Context, c *storeCounts, now *snapshot) error {
	for _, p := range c.puts {
		data, err := p.data, error(nil)
		if data == nil {
			data, err = w.bytesOf(p.name, now)
		}
		if err != nil {
			return err
		}
		if err := w.putConcept(ctx, p, data); err != nil {
			return err
		}
	}
	return nil
}

// bytesOf is a file of the folder as the walk hashed it: other bytes now — a save in flight — are
// errFolderMoved, and nothing is sent in the pass.
func (w *watch) bytesOf(name string, now *snapshot) ([]byte, error) {
	rt, err := w.root()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rt.Close() }()
	f, err := rt.Open(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, errFolderMoved)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxEntry+1))
	if err != nil || len(data) > maxEntry {
		return nil, fmt.Errorf("%s: %w", name, errFolderMoved)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != now.sums[name] {
		return nil, fmt.Errorf("%s: %w", name, errFolderMoved)
	}
	return data, nil
}

// conceptPut is the body of the concept's door.
type conceptPut struct {
	Content         string `json:"content"`
	ExpectedVersion *int   `json:"expected_version,omitempty"`
}

// conceptRoute is the concept's door of a file's path: each part of the path as a route carries it.
func (w *watch) conceptRoute(name string) string {
	parts := strings.Split(strings.TrimSuffix(name, ".md"), "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return "/api/v1/bundles/" + url.PathEscape(w.slug) + "/concepts/" + strings.Join(parts, "/")
}

// putConcept sends one file through the concept's door.
func (w *watch) putConcept(ctx context.Context, p put, data []byte) error {
	body := conceptPut{Content: string(data)}
	if p.named {
		v := p.version
		body.ExpectedVersion = &v
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("the request could not be made: %w", err)
	}
	parts := strings.Split(strings.TrimSuffix(p.name, ".md"), "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, w.cl.base+w.conceptRoute(p.name), bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("the request could not be made: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := w.cl.send(req)
	if err != nil {
		return answered(w.slug, err)
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK, http.StatusCreated:
		return nil
	case http.StatusConflict:
		return fmt.Errorf("watch %s: the store answers 409 for %s — it changed again after the feed's row; no state is written "+
			"and the next pass writes the conflict again (%s)", w.slug, p.name, readRefusal(res))
	case http.StatusNotFound:
		return fmt.Errorf("watch %s: the store no longer holds %s; the pass is taken again", w.slug, p.name)
	}
	return answered(w.slug, readRefusal(res))
}

// throughDoor is what becomes of a pass whose archive the import's door kept files of. The door takes
// from an archive a file only over what the last import wrote: a concept an agent changed since — or the
// watch itself, through the concept's door — and one no import wrote are refused at every pass, and a
// file changed in the folder would never reach the store again. So what the pass carried for a change
// goes through that door, a path at a time, the store's file read first. A store holding what the folder
// held at the last pass changed nothing since: the change is the folder's alone, and the file is stored
// with the version the store stands at. A store holding other bytes changed too: they are written beside
// as a conflict's are, and the file is stored the same way. Then the state is written — the door's
// counts are said — and a file the door kept that the folder did not change is the next pass's, by the
// feed. A refusal of the concept's door writes none, and the pass is taken again. A file the door left in the
// trash is none of this: it is no failure, its concept's 404 is the rule, and its place in the state is written
// as a carried one's is — so one such file beside a kept or a conflicting one keeps the other from its recovery
// no more. A file the concept's door answers 404 for is asked of the trash's listing, whatever the door's
// document counted it — kept_trashed, or kept because it says what the last import wrote while the concept
// was edited natively and then deleted: a path the listing names is left there as a named one is, and one it
// does not name is a concept the store lost, and the pass is taken again.
func (w *watch) throughDoor(ctx context.Context, n *watchCounts, c *storeCounts, now snapshot, synced map[string]string, st *service.ImportStats, pack packResult) error {
	if c.remote == nil {
		c.remote = map[string]string{}
	}
	carried := 0
	for _, name := range slices.Sorted(maps.Keys(now.sums)) {
		if synced[name] == now.sums[name] || slices.Contains(now.unread, name) {
			continue
		}
		var data []byte
		var err error
		if w.from == "" {
			data, err = w.bytesOf(name, &now)
		} else {
			data, err = w.convertedOf(name, &now, c)
		}
		if err != nil {
			return err
		}
		if !slices.Contains(st.KeptTrashedPaths.Paths, strings.TrimSuffix(name, ".md")) {
			if err := w.putChanged(ctx, name, data, c); err != nil {
				if !errors.Is(err, errLeftInTrash) {
					return err
				}
			} else {
				carried++
			}
		}
		synced[name], c.remote[name] = now.sums[name], sumOfBytes(data)
	}
	m := compare(synced, now)
	n.sent, n.unchanged, n.gone = m.sent, m.unchanged, m.gone
	n.countSources(w.state.Files, c.refusedStood, c.brought, now)
	n.store = *c
	n.failed, n.note = st.ClaimedLeft+len(pack.skipped), strings.TrimSpace(doorNote(st)+"; "+fmt.Sprintf(
		"%d changed in the folder went through the concept's door", carried))
	w.follow(synced, w.stood(now))
	if c.remote == nil {
		c.remote = map[string]string{}
	}
	w.state.Remote = c.remote
	maps.Copy(w.state.Remote, pack.sent)
	return w.save()
}

// errLeftInTrash says a file the pass carried has its concept in the trash, unnamed by the door's answer: the
// concept's door answers 404 for it as for an unknown one, and nothing goes through that door — a write of
// the path would bring the concept back. The pass writes its place in the state, as a named one's.
var errLeftInTrash = errors.New("the concept is in the trash")

// putChanged stores one file the pass carried, through the concept's door, as the store stands: its
// version is read first, and is the one the door expects. The store's bytes are the file's own when the
// door took it with the archive; the folder's as the last pass left them when the store changed nothing
// since — and anything else is the store's own change, written beside. A 404 is a concept the store no
// longer holds as live: it is asked of the trash's listing before the pass is given up, on every 404 — the
// document counts a kept file whose concept was deleted after a native edit as kept, not kept_trashed, and
// names its first twenty kept-trashed paths alone — and one the listing holds answers errLeftInTrash.
func (w *watch) putChanged(ctx context.Context, name string, data []byte, c *storeCounts) error {
	var view conceptView
	if err := w.getJSON(ctx, w.conceptRoute(name), url.Values{}, &view); err != nil {
		if a, ok := errors.AsType[refusal](err); ok && a.status == http.StatusNotFound {
			inTrash, err := w.inTrash(ctx, strings.TrimSuffix(name, ".md"))
			if err != nil {
				return answered(w.slug, err)
			}
			if inTrash {
				return errLeftInTrash
			}
			return fmt.Errorf("watch %s: the store no longer holds %s; the pass is taken again", w.slug, name)
		}
		return answered(w.slug, err)
	}
	switch sum := sumOfBytes([]byte(view.Content)); {
	case sum == sumOfBytes(data):
		return nil // the door stored it with the archive
	case sum != w.knownOf(name, c) && !c.ours[name]:
		// A concept the file's door wrote this pass is not a change of the store's own: the Markdown
		// beside the source is the person's word on the text, and goes in without a conflict.
		if err := w.writeConflict(name, c.rows[name], []byte(view.Content)); err != nil {
			return err
		}
		c.conflicts++
	}
	return w.putConcept(ctx, put{name: name, version: view.Version, named: true, data: data}, data)
}

// conceptView is the concept's door's document, as the watch reads it.
type conceptView struct {
	Version int    `json:"version"`
	Content string `json:"content"`
}

// trashListing is one page of the trash's listing as the route answers it: the deleted concepts' paths, the
// newest deletion first, and where a page stands after this one, the cursor that continues it.
type trashListing struct {
	Concepts []struct {
		Path string `json:"path"`
	} `json:"concepts"`
	NextCursor string `json:"next_cursor"`
}

// inTrash says whether the base's trash holds a path, by the listing the restore reads: a page at a time
// until no cursor stands, and kept for the pass once it is whole — a pass asks it of a 404 at most once a
// path. A listing a door refuses, or that stops before its last page, is kept not at all: the refusal is
// the answer, and the pass after reads the listing again from its first page. A door that refuses the
// listing is answered as any other refusal of its route is.
func (w *watch) inTrash(ctx context.Context, p string) (bool, error) {
	if w.trashed == nil {
		paths := map[string]bool{}
		q := url.Values{}
		for {
			var page trashListing
			if err := w.getJSON(ctx, "/api/v1/bundles/"+url.PathEscape(w.slug)+"/trash", q, &page); err != nil {
				return false, err
			}
			for i := range page.Concepts {
				paths[page.Concepts[i].Path] = true
			}
			if page.NextCursor == "" {
				break
			}
			q.Set("cursor", page.NextCursor)
		}
		w.trashed = paths
	}
	return w.trashed[p], nil
}

// knownOf is the store's file of a path as the last pass left it known: in the Obsidian way the hash the
// state keeps of the store's bytes; in the plain way the folder's own, for a file the store holds as the
// folder has it when a pass completes.
func (w *watch) knownOf(name string, c *storeCounts) string {
	if w.from != "" {
		return c.remote[name]
	}
	return w.state.Files[name]
}

// root opens the folder as the walk reads it.
func (w *watch) root() (*os.Root, error) {
	rt, err := os.OpenRoot(w.dir)
	if err != nil {
		return nil, fmt.Errorf("opening the folder: %w", err)
	}
	return rt, nil
}

// write puts a concept's file into the folder as an editor saves: a temporary file beside it — a dot-file
// the walk never takes — renamed over, so a reader never sees half a note. The directories it needs are made.
func (w *watch) write(name string, data []byte) error {
	return w.writeFrom(name, func(f *os.File) error {
		if _, err := f.Write(data); err != nil {
			return fmt.Errorf("the bytes: %w", err)
		}
		return nil
	})
}

// writeFrom is write with the bytes given by put, read from wherever they stand — a concept's file whole,
// a source's stream. A put that fails takes its file with it.
func (w *watch) writeFrom(name string, put func(*os.File) error) error {
	rt, err := w.root()
	if err != nil {
		return err
	}
	defer func() { _ = rt.Close() }()
	dir := filepath.Dir(name)
	if dir != "." {
		if err := rt.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("making the directory %s: %w", dir, err)
		}
	}
	tmp := filepath.ToSlash(path.Join(dir, watchTempPrefix+filepath.Base(name)+watchTemp))
	if err := rt.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing %s, left by a run cut while it wrote: %w", tmp, err)
	}
	f, err := rt.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, archiveMode)
	if err != nil {
		return fmt.Errorf("making %s: %w", tmp, err)
	}
	if err = put(f); err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err == nil {
		err = rt.Rename(tmp, name)
	}
	if err != nil {
		_ = rt.Remove(tmp)
		return fmt.Errorf("writing %s: %w", name, err)
	}
	return nil
}

func (w *watch) trash(name string) error {
	rt, err := w.root()
	if err != nil {
		return err
	}
	defer func() { _ = rt.Close() }()
	to := path.Join(watchTrash, name)
	for i := 1; !pathFree(rt, to); i++ {
		to = fmt.Sprintf("%s/%s.%d%s", watchTrash, strings.TrimSuffix(name, ".md"), i, ".md")
	}
	if err := rt.MkdirAll(path.Dir(to), 0o700); err != nil {
		return fmt.Errorf("making %s: %w", path.Dir(to), err)
	}
	if err := rt.Rename(name, to); err != nil {
		return fmt.Errorf("moving %s to %s: %w", name, to, err)
	}
	return nil
}

// pathFree says whether nothing stands at name under the root — a name that cannot be asked is not free.
func pathFree(rt *os.Root, name string) bool {
	_, err := rt.Stat(name)
	return errors.Is(err, fs.ErrNotExist)
}

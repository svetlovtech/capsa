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
// whose bytes differ from the folder's is written as an editor saves. The cursor moves after a pass that
// completed, with the hashes, as WAT1's state does.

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

// storeCounts is what a pass took from the store: the files written into the folder, those left as the
// person has them — changed in the folder since the last pass while the store holds other bytes, or the
// store's own copy of what the watch last sent, which is written nowhere — and the files of the concepts
// the store deleted: taken to .trash/ under --prune, left where they stand otherwise.
type storeCounts struct {
	written, left, trashed int
	// cursor is the head the export named: where the next pass reads the feed from.
	cursor int64
	// asked says an export was read: the pass has a line of its own.
	asked bool
}

// took says the pass brought something from the store: a line of its own; an export that took nothing
// moves the cursor and is not spoken of.
func (c *storeCounts) took() bool { return c.asked && c.written+c.left+c.trashed > 0 }

// line is the pass's account of what came from the store.
func (c *storeCounts) line(slug string) string {
	return fmt.Sprintf("watch %s: from the store %d written, %d left, %d taken to %s/", slug, c.written, c.left, c.trashed, watchTrash)
}

// pull is the store → the folder, the feed first. With a state, the feed is read since its cursor: no
// change of the watched base is nothing — the head stands in the state, and the next pass reads from
// there. A change of the base is one export since the cursor; with no state — a first sync, or one lost —
// the export is whole, since 0, compared file by file. A file is written when its bytes differ from the
// folder's and the folder's is as the last pass left it or is not there; the state then holds the hash of
// what was written (synced, and the snapshot the archive is packed from), so the folder → the store pass
// does not send it back. A file the person changed since the last pass is left as it stands, and the
// store's own copy of what the watch last sent is written nowhere. A failure leaves the cursor where it
// was: the pass is taken again.
func (w *watch) pull(ctx context.Context, now *snapshot, synced map[string]string) (storeCounts, error) {
	var c storeCounts
	since := w.state.Cursor
	if !w.fresh {
		head, named, err := w.readFeed(ctx, since)
		if err != nil {
			return c, answered(w.slug, err)
		}
		w.state.Cursor = head // the rows of other bases are not read again
		if !named {
			return c, nil
		}
	} else {
		since = 0
	}
	c.asked = true
	q := url.Values{keySince: {strconv.FormatInt(since, 10)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.cl.bundleURL(w.slug, "export", q), http.NoBody)
	if err != nil {
		return c, fmt.Errorf("the request could not be made: %w", err)
	}
	res, err := w.cl.send(req)
	if err != nil {
		return c, answered(w.slug, err)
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
	head, err := exportHead(tr)
	if err != nil {
		return c, fmt.Errorf("watch %s: %w", w.slug, err)
	}
	if err := w.take(tr, head, now, synced, &c); err != nil {
		return c, err
	}
	// The gzip is read to its end: a stream that was cut does not read as a whole archive.
	if _, err := io.Copy(io.Discard, io.LimitReader(zr, maxTail)); err != nil {
		return c, fmt.Errorf("watch %s: %w", w.slug, errNotRoute("it ends early"))
	}
	c.cursor = head.Cursor
	w.state.Cursor = head.Cursor
	return c, nil
}

// readFeed reads the change feed of the watched base since the cursor, a page at a time. It answers the
// head — where the next pass reads from — and whether a change of the base is among the rows.
func (w *watch) readFeed(ctx context.Context, since int64) (head int64, named bool, err error) {
	for cursor := since; ; cursor = head {
		q := url.Values{"bundle": {w.slug}, "limit": {strconv.Itoa(service.MaxChangesLimit)}}
		if cursor > 0 {
			q.Set(keySince, strconv.FormatInt(cursor, 10))
		}
		var page feed
		if read := w.getJSON(ctx, "/api/v1/changes", q, &page); read != nil {
			return 0, false, read
		}
		if len(page.Changes) > 0 {
			named = true
		}
		head = page.Next
		if !page.HasMore {
			return head, named, nil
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

// take walks the export's archive: the files of the removed concepts, then each entry. An archive that is
// not what the route answers ends the pass with nothing more written.
func (w *watch) take(tr *tar.Reader, head service.ExportHead, now *snapshot, synced map[string]string, c *storeCounts) error {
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
		if err := w.takeFile(hdr.Name, data, now, synced, c); err != nil {
			return err
		}
	}
}

// takeFile is one concept's file of the export against the folder's. The same bytes are nothing. A file
// the person changed since the last pass — or one that could not be read — is left as it stands. The
// store's own copy of what the watch last sent, met by a folder that let the file go, is written nowhere:
// the person's delete stands and there is no loop. Anything else is the store's alone and is written.
func (w *watch) takeFile(name string, data []byte, now *snapshot, synced map[string]string, c *storeCounts) error {
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	have, there := now.sums[name]
	switch {
	case there && have == digest:
		synced[name] = digest // the store holds it as the folder has it: nothing to send
	case there && have != synced[name], slices.Contains(now.unread, name):
		c.left++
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
	if _, err = f.Write(data); err == nil {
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

// trash takes a file of the folder to .trash/ under its own path — or under the first name that is free
// there — so nothing already in it is ever erased.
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

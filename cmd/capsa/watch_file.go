package main

import (
	"bytes"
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
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/filetext"
)

// errSourceMoved is a source whose bytes moved between the walk and the send: the request ends short and
// the door stores nothing of it. The state stands and the folder is walked again.
var errSourceMoved = errors.New("moved between the walk and the send; the folder is walked again")

// sourceHold is how much of a source's end the send keeps back until the file is read whole: a file that
// moved under the send ends the request before its last bytes, short of the length it declared.
const sourceHold = 64 << 10

// A file of a format a reader takes — a PDF, a picture, a DOCX, a text — is a Document's source. Dropped
// in a watched folder it goes to the store through the file's door, one request a file, and its text comes
// back beside it as X.md: a Document is two files in a folder, the concept's and the source's, under one
// name. The source is taken by the walk as a Markdown file is, and held by the state as one.

// watchConflictDot begins the end of a conflict's file of any type — name.conflict.md, name.conflict.pdf,
// name.2.conflict.md —: never the watch's, whatever stands under it.
const watchConflictDot = ".conflict."

// sourceExts is the readers' own list of what a file of a taken format is named on a disk, asked of the
// readers' table once a run: the watch keeps no list of its own.
var sourceExts = sync.OnceValue(func() map[string]bool {
	exts := make(map[string]bool)
	for _, ext := range filetext.Extensions() {
		exts[ext] = true
	}
	return exts
})

// sourceFile is a source of the folder as the walk saw it: the SHA-256 of its bytes and their count.
type sourceFile struct {
	sum  string
	size int64
}

// sourceStamp is what a walk saw of a source when it hashed it: the count and the time of modification
// that say at the next walk whether its bytes can have moved.
type sourceStamp struct {
	size int64
	mod  time.Time
	sum  string
}

// sourceCache holds, by a path, what the walk saw when it last hashed a source. A pass comes every
// interval and at each event, and a folder of large files would be read whole each time: a source whose
// count and time of modification stand as the cache's is not opened again — the walk takes the hash it
// took. The cache is the run's: it stands in no state file, and the first walk of a run hashes every
// source anew.
type sourceCache struct{ seen map[string]sourceStamp }

// openSource is how the walk opens a source; a test stands in to count the opens.
var openSource = func(rt *os.Root, rel string) (*os.File, error) { return rt.Open(rel) }

// watchTakesSource says whether a file of the folder is a Document's source the walk takes: a regular file
// whose extension is one a reader's format is named by on a disk, and not a conflict's. A link is no file
// of the folder's, as for Markdown.
func watchTakesSource(rel string, d fs.DirEntry) bool {
	return d.Type().IsRegular() && sourceExts()[strings.ToLower(strings.TrimPrefix(extOf(d.Name()), "."))] &&
		!strings.Contains(rel, watchConflictDot)
}

// extOf is a name's last extension, with its dot; "" when it has none.
func extOf(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[i:]
	}
	return ""
}

// sumSource hashes a source of the folder, unless the cache says its bytes cannot have moved since the
// last walk did. A file that cannot be read is counted by its path, as a Markdown file's is.
func (s *snapshot) sumSource(rt *os.Root, rel string, d fs.DirEntry) {
	info, err := d.Info()
	if err != nil {
		return // gone under the walk: the next one reads it
	}
	if s.cache != nil {
		if was, ok := s.cache.seen[rel]; ok && was.size == info.Size() && was.mod.Equal(info.ModTime()) {
			s.srcs[rel] = sourceFile{sum: was.sum, size: was.size}
			return
		}
	}
	f, err := openSource(rt, rel)
	if err != nil {
		s.unread = append(s.unread, rel)
		return
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	_ = f.Close()
	if err != nil {
		s.unread = append(s.unread, rel)
		return
	}
	s.srcs[rel] = sourceFile{sum: hex.EncodeToString(h.Sum(nil)), size: n}
	if s.cache != nil {
		if s.cache.seen == nil {
			s.cache.seen = map[string]sourceStamp{}
		}
		s.cache.seen[rel] = sourceStamp{size: n, mod: info.ModTime(), sum: s.srcs[rel].sum}
	}
}

// all is every file of the walk under its hash: the Markdown and the sources.
func (s *snapshot) all() map[string]string {
	out := maps.Clone(s.sums)
	for p, f := range s.srcs {
		out[p] = f.sum
	}
	return out
}

// countSources adds to a pass's line what the walk found of the sources: those it carries to the file's
// door (sent) and those the state holds — as sent, or as refused while their bytes stand (unchanged). A
// path of the state the folder no longer holds is gone; compare has left the sources out of its count.
// sent and refused are what the state held as the pass began, and brought the sources the pass wrote
// from the store: what this pass sends is counted sent, whatever the state will hold after it.
func (n *watchCounts) countSources(sent, refused map[string]string, brought map[string]bool, now snapshot) {
	for p, f := range now.srcs {
		if sent[p] == f.sum || refused[p] == f.sum || brought[p] {
			n.unchanged++
		} else {
			n.sent++
		}
	}
	for p := range sent {
		if _, md := now.sums[p]; md || !sourcePath(p) {
			continue
		}
		if _, src := now.srcs[p]; !src {
			n.gone++
		}
	}
}

// sourcePath says whether a path is a source's: its extension names a format a reader takes.
func sourcePath(p string) bool {
	return sourceExts()[strings.ToLower(strings.TrimPrefix(extOf(p), "."))]
}

// stood is what the state's files become after a pass the door completed: the Markdown, and the sources
// the door took, each under their hash. A source the door refused by name stands in refused alone, while
// its bytes stand; a refused hash whose file is gone or changed is forgotten here.
func (w *watch) stood(now snapshot) map[string]string {
	out := now.all()
	for p, sum := range w.state.Refused {
		if now.srcs[p].sum != sum {
			delete(w.state.Refused, p)
			continue
		}
		delete(out, p)
	}
	return out
}

// fileAnswer is the file's door's document, as the watch reads it: the concept the text became.

type fileAnswer struct {
	Path string `json:"path"`
}

// sendSources takes the folder's sources to the store through the file's door, before the archive of the
// Markdown — so X.md beside X.<ext> has the last word on the concept's text. Each source the state does
// not hold as sent, or as refused while its bytes stand, goes in one request a file, in the walk's order.
// A refusal by name is neither a stop nor a retry: the path is said once with its status, the state
// remembers the hash as refused, and the file is sent again when its bytes change. A door that fails —
// the server's, the network's — ends the pass: nothing is marked sent and the next pass sends it again.
// 401 and 403 end the watch and 404 is the bundle's, as on every door.
// It says how many sources the door took or refused: a pass that changed the state writes it, though
// nothing else happened.
func (w *watch) sendSources(ctx context.Context, n *watchCounts, c *storeCounts, now *snapshot, synced map[string]string) (int, error) {
	if c.ours == nil {
		c.ours = map[string]bool{}
	}
	if w.state.Refused == nil {
		w.state.Refused = map[string]string{}
	}
	sent := 0
	for _, p := range slices.Sorted(maps.Keys(now.srcs)) {
		f := now.srcs[p]
		if synced[p] == f.sum || w.state.Refused[p] == f.sum || slices.Contains(now.unread, p) {
			continue
		}
		sent++
		ans, err := w.putFile(ctx, p, f)
		if a, byName := refusedByName(err); byName {
			w.state.Refused[p] = f.sum
			n.refused++
			line := fmt.Sprintf("%s: the file's door answers %d, %s; it is not sent again until its bytes change",
				p, a.status, strings.ToLower(http.StatusText(a.status)))
			if a.detail != "" {
				line += " (" + a.detail + ")"
			}
			n.said = append(n.said, line)
			continue
		}
		if err != nil {
			return sent, answered(w.slug, err)
		}
		synced[p] = f.sum
		delete(w.state.Refused, p)
		c.ours[ans.Path+".md"] = true
	}
	return sent, nil
}

// refusedByName says whether a door's error is the file's door refusing a file by name: a name it refuses
// (400), the server's bound (413), a format no reader takes (415), a reader that failed (422).
func refusedByName(err error) (refusal, bool) {
	a, ok := errors.AsType[refusal](err)
	if !ok {
		return refusal{}, false
	}
	switch a.status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return a, true
	}
	return refusal{}, false
}

// putFile sends one source through the file's door, PUT /api/v1/bundles/{slug}/files/{path…}: the bytes as
// the whole body, streamed from the folder, Content-Type by the extension when the table knows it — the
// bytes decide the reader — and no title. A file no longer than the hold is read whole first: nothing is
// asked of the door until it is the walk's. A longer one streams, hashed on the way, its end kept back
// until the whole file read is the walk's. A file that moved is errSourceMoved, the next pass's, whatever
// the door answered to a stream cut short of its length.
func (w *watch) putFile(ctx context.Context, rel string, s sourceFile) (fileAnswer, error) {
	var ans fileAnswer
	rt, err := w.root()
	if err != nil {
		return ans, err
	}
	defer func() { _ = rt.Close() }()
	f, err := rt.Open(rel)
	if err != nil {
		return ans, fmt.Errorf("%s: %w", rel, errSourceMoved)
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, sourceHold+1)
	n, rerr := io.ReadFull(f, head)
	if rerr != nil && !errors.Is(rerr, io.ErrUnexpectedEOF) && !errors.Is(rerr, io.EOF) {
		return ans, fmt.Errorf("%s: %w", rel, errSourceMoved)
	}
	head = head[:n]
	if n <= sourceHold {
		if int64(n) != s.size || sumOfBytes(head) != s.sum {
			return ans, fmt.Errorf("%s: %w", rel, errSourceMoved)
		}
		return w.sendFile(ctx, rel, int64(n), io.NopCloser(bytes.NewReader(head)), nil)
	}
	pr, pw := io.Pipe()
	copied := make(chan error, 1)
	go func() { copied <- streamSource(pw, f, head, rel, s) }()
	return w.sendFile(ctx, rel, s.size, pr, copied)
}

// sendFile is the request of a source's send, and the door's answer. copied, for a body streamed from the
// folder, ends with the file's read: its error is the watch's own, whatever the door answered.
func (w *watch) sendFile(ctx context.Context, rel string, length int64, body io.Reader, copied <-chan error) (fileAnswer, error) {
	var ans fileAnswer
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, w.cl.base+w.fileRoute(rel), body)
	if err != nil {
		if copied != nil {
			if cerr := <-copied; cerr != nil {
				return ans, cerr
			}
		}
		return ans, fmt.Errorf("the request could not be made: %w", err)
	}
	req.ContentLength = length
	if mt := mime.TypeByExtension(strings.ToLower(extOf(rel))); mt != "" {
		req.Header.Set("Content-Type", mt)
	}
	res, err := w.cl.send(req)
	if closer, ok := body.(io.Closer); ok {
		_ = closer.Close() // the file's read ends when the request does
	}
	var cerr error
	if copied != nil {
		cerr = <-copied
		if errors.Is(cerr, errSourceMoved) {
			if res != nil {
				_ = res.Body.Close()
			}
			return ans, cerr
		}
	}
	if err != nil {
		return ans, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusCreated {
		if cerr != nil {
			return ans, cerr
		}
		return ans, readRefusal(res)
	}
	if cerr != nil {
		return ans, cerr
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxDetail)).Decode(&ans); err != nil {
		return ans, fmt.Errorf("the server's answer is not the file's document: %w", err)
	}
	return ans, nil
}

// fileRoute is the file's door of a source's path: each part of the path as the route carries it.
func (w *watch) fileRoute(rel string) string {
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return "/api/v1/bundles/" + url.PathEscape(w.slug) + "/files/" + strings.Join(parts, "/")
}

// streamSource copies what of a source stands after its head to the request's body, hashing it on the
// way, and lets the held tail go only when the file read whole is the walk's: another count or other
// bytes is errSourceMoved, said after what went before was the pipe's. The pipe is closed here, with the
// read's error when there is one; the request's own end is not the watch's.
func streamSource(pw *io.PipeWriter, f io.Reader, head []byte, rel string, s sourceFile) error {
	h, tail := sha256.New(), &heldTail{w: pw}
	_, _ = h.Write(head)
	_, _ = tail.Write(head)
	n, err := io.Copy(io.MultiWriter(h, tail), io.LimitReader(f, s.size+1-int64(len(head))))
	if err == nil && (int64(len(head))+n != s.size || hex.EncodeToString(h.Sum(nil)) != s.sum) {
		err = errSourceMoved
	}
	if err == nil {
		_, err = pw.Write(tail.buf)
	}
	_ = pw.CloseWithError(err)
	if errors.Is(err, io.ErrClosedPipe) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	return nil
}

// heldTail keeps the last sourceHold bytes it is given back from the pipe until they are asked for.
type heldTail struct {
	w   *io.PipeWriter
	buf []byte
}

func (h *heldTail) Write(p []byte) (int, error) {
	h.buf = append(h.buf, p...)
	if over := len(h.buf) - sourceHold; over > 0 {
		if _, err := h.w.Write(h.buf[:over]); err != nil {
			return 0, fmt.Errorf("the request's body: %w", err)
		}
		h.buf = append(h.buf[:0], h.buf[over:]...)
	}
	return len(p), nil
}

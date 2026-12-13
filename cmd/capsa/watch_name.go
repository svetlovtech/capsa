package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/svetlovtech/capsa/internal/filetext"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
)

// A Document's source comes to a folder under the Document's own name. In an export's archive a Document
// is two entries — X.md, then its source as files/<sha256>, once a hash — and the second is written as
// <the directory of X>/<X>.<ext>, the extension by the bytes' first bytes: a Document is two files beside
// one another, the concept's and the source's. A file of a person's is never written over: the store keeps
// the blob by its hash, so the file is left and goes back to the store by the file's door.

// sourceHead is how many bytes of a source are read before its format is named: what a sniff asks of the
// first bytes.
const sourceHead = 512

// errWrongSource is a source the archive carries whose count or bytes are not the ones its name says: the
// write that finds it leaves nothing.
var errWrongSource = errors.New("the bytes are not the ones its name says")

// documentSource is the hash a concept's file names for its source: a Document's whose frontmatter carries
// a well-formed x-capsa-source-sha256 — 64 lower-case hex characters. Any other file names none.
func documentSource(name string, data []byte) (string, bool) {
	p, ok := strings.CutSuffix(name, ".md")
	if !ok {
		return "", false
	}
	c, err := okf.ParseConcept(p, path.Dir(p), data)
	if err != nil || c.Type != okf.DocumentType {
		return "", false
	}
	sum, _ := c.Frontmatter[okf.SourceSHAKey].(string)
	if len(sum) != sha256.Size*2 || sum != strings.ToLower(sum) {
		return "", false
	}
	if _, err := hex.DecodeString(sum); err != nil {
		return "", false
	}
	return sum, true
}

// naming is what one archive's walk keeps of the Documents' sources: the files that wait for a hash's
// entry, and — once an entry is past — where the hash's bytes stand in the folder, for a Document the
// archive carries later under the same hash: a file written under a name, or a spool for the walk's rest.
// An empty place is a hash nothing is brought back for.
type naming struct {
	w      *watch
	now    *snapshot
	synced map[string]string
	c      *storeCounts
	// waiting is, by a hash, the Documents' files carried before its entry.
	waiting map[string][]string
	// holds is, by a hash whose entry is past, a file of the folder holding its bytes.
	holds map[string]string
	// spools are the dot-files a source was kept in until the archive ends.
	spools []string
}

// namingOf is the walk of one archive.
func (w *watch) namingOf(now *snapshot, synced map[string]string, c *storeCounts) *naming {
	return &naming{w: w, now: now, synced: synced, c: c,
		waiting: map[string][]string{}, holds: map[string]string{}}
}

// over removes the spools: the archive ended, whole or not.
func (n *naming) over() {
	if len(n.spools) == 0 {
		return
	}
	rt, err := n.w.root()
	if err != nil {
		return
	}
	defer func() { _ = rt.Close() }()
	for _, s := range n.spools {
		_ = rt.Remove(s)
	}
}

// note is a concept's file the archive carried that names a source: a Document's. Its source's entry
// stands after it, and the Document waits; when the entry is past — a later Document under a hash the
// archive carries once — the source is named under it at once, from where the entry left the bytes.
func (n *naming) note(name string, data []byte) error {
	sum, ok := documentSource(name, data)
	if !ok {
		return nil
	}
	if _, past := n.holds[sum]; !past {
		n.waiting[sum] = append(n.waiting[sum], name)
		return nil
	}
	return n.nameLater(sum, name)
}

// take is the entry of a Document's source, files/<sha256>: the Documents that waited for the hash have it
// named under them, by the four rules of name. A source no Document waits for — an archive of another
// order — is spooled until the archive ends, and named at the entry of a Document that names it.
func (n *naming) take(sum string, size int64, tr *tar.Reader) error {
	docs := n.waiting[sum]
	if len(docs) == 0 {
		spool, err := n.spool(sum, size, tr)
		if err != nil {
			return err
		}
		n.holds[sum] = spool
		return nil
	}
	delete(n.waiting, sum)
	// (a) A file of the walk already holds these bytes, whatever its name — the source as an export
	// writes one, files/<sha256>, among them, by its name and its count. (b) A hash among the gone is not
	// brought back. Both are the hash's own: no Document naming it is given a file.
	if n.walkHolds(sum, size) || goneHolds(n.w.state.Gone, sum) {
		n.holds[sum] = ""
		if _, err := io.Copy(io.Discard, tr); err != nil { // the entry is left to the archive
			return fmt.Errorf("reading the source's entry: %w", err)
		}
		return nil
	}
	// The stream is read once: when more than one Document waited for it, it is spooled for the rest.
	in := &sourceInput{r: tr, size: size, stream: true}
	if len(docs) > 1 {
		spool, err := n.spool(sum, size, tr)
		if err != nil {
			return err
		}
		in, n.holds[sum] = nil, spool
	}
	for i, doc := range docs {
		if i > 0 || in == nil {
			if err := n.nameLater(sum, doc); err != nil {
				return err
			}
			continue
		}
		took, err := n.name(doc, sum, in)
		if err != nil {
			return err
		}
		if !took {
			// (c) A file of a person's stood under the name: the bytes are kept for a Document to come.
			spool, err := n.spool(sum, size, in.rest())
			if err != nil {
				return err
			}
			n.holds[sum] = spool
		}
	}
	return nil
}

// nameLater names a source under a Document that came after its entry: the bytes from where the entry left
// them, or nothing when the hash is not brought back.
func (n *naming) nameLater(sum, doc string) error {
	held := n.holds[sum]
	if held == "" {
		return nil
	}
	_, err := n.name(doc, sum, &sourceInput{file: held})
	return err
}

// name writes a Document's source under its own name — <the directory of X>/<X>.<ext>, the extension by
// the bytes — unless a file stands there with other bytes: (c) it is the person's, left and counted, and
// the walk sends it to the store by the file's door in this pass; (d) else the file is written as a
// concept's file is, and the state holds its hash, so it is not sent back. It says whether the bytes were
// taken from where they were read.
func (n *naming) name(doc, sum string, in *sourceInput) (bool, error) {
	head, err := in.prefix(n.w)
	if err != nil {
		return false, err
	}
	target := strings.TrimSuffix(doc, ".md") + "." + filetext.ExtensionOf(head)
	free, err := n.w.freeAt(target)
	if err != nil {
		in.shut()
		return false, err
	}
	if !free {
		in.shut()
		n.c.left++
		return false, nil
	}
	err = n.w.writeFrom(target, func(f *os.File) error {
		return copySource(f, in.rest(), in.size, sum)
	})
	in.shut()
	if err != nil {
		return false, fmt.Errorf("the source of %s: %w", doc, err)
	}
	n.now.srcs[target] = sourceFile{sum: sum, size: in.size}
	n.synced[target] = sum
	if n.c.brought == nil {
		n.c.brought = map[string]bool{}
	}
	n.c.brought[target] = true
	n.c.written++
	n.holds[sum] = target
	return true, nil
}

// walkHolds says whether a file of the walk holds a hash's bytes: a Markdown file or a source the walk
// hashed, or a source as an export writes one — files/<sha256> — that stands with their count; its name
// says its hash, and the pack reads the bytes.
func (n *naming) walkHolds(sum string, size int64) bool {
	for _, s := range n.now.sums {
		if s == sum {
			return true
		}
	}
	for _, f := range n.now.srcs {
		if f.sum == sum {
			return true
		}
	}
	held, ok := n.now.sources[service.SourceName(sum)]
	return ok && held == size
}

// goneHolds says whether a path the person let go had these bytes.
func goneHolds(gone map[string]string, sum string) bool {
	for _, s := range gone {
		if s == sum {
			return true
		}
	}
	return false
}

// spool keeps a source in a dot-file of the folder until the archive ends: the walk never takes one.
func (n *naming) spool(sum string, size int64, r io.Reader) (string, error) {
	spool := fmt.Sprintf("%ssource-%s%s", watchTempPrefix, sum[:16], watchTemp)
	if err := n.w.writeFrom(spool, func(f *os.File) error { return copySource(f, r, size, sum) }); err != nil {
		return "", err
	}
	n.spools = append(n.spools, spool)
	return spool, nil
}

// sourceInput is where a Document's source is read at its naming: the archive's stream at its entry — read
// once, by the first name that takes it — or a file of the folder that holds the bytes. The first bytes
// are read for the format and kept.
type sourceInput struct {
	r      io.Reader
	size   int64
	stream bool
	// file is a file of the folder holding the bytes; close releases it.
	file  string
	close func()
	head  []byte
}

// prefix is the source's first bytes; the rest stand after them in r.
func (in *sourceInput) prefix(w *watch) ([]byte, error) {
	if in.head != nil {
		return in.head, nil
	}
	r := in.r
	if in.file != "" {
		rt, err := w.root()
		if err != nil {
			return nil, err
		}
		f, err := rt.Open(in.file)
		if err != nil {
			_ = rt.Close()
			return nil, fmt.Errorf("%s: %w", in.file, errSourceMoved)
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			_ = rt.Close()
			return nil, fmt.Errorf("%s: %w", in.file, errSourceMoved)
		}
		in.size, in.r, in.close = info.Size(), f, func() { _ = f.Close(); _ = rt.Close() }
		r = f
	}
	buf := make([]byte, sourceHead)
	n, err := io.ReadFull(r, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		in.shut()
		return nil, fmt.Errorf("reading %s: %w", sourceNamed(in), err)
	}
	in.head = buf[:n]
	return in.head, nil
}

// sourceNamed is where an input reads from, as a line names it.
func sourceNamed(in *sourceInput) string {
	if in.file != "" {
		return in.file
	}
	return "the source"
}

// rest is the source after its first bytes.
func (in *sourceInput) rest() io.Reader {
	return io.MultiReader(bytes.NewReader(in.head), in.r)
}

// shut releases a file of the folder the input was read from.
func (in *sourceInput) shut() {
	if in.close != nil {
		in.close()
		in.close = nil
	}
}

// copySource writes a source's bytes into f, counting and hashing them: another count or other bytes is
// errWrongSource, and the write that finds it leaves nothing.
func copySource(f *os.File, r io.Reader, size int64, sum string) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), r)
	if err == nil && n != size {
		err = errWrongSource
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != sum {
		err = errWrongSource
	}
	return err
}

// freeAt says whether nothing stands at name under the folder — a name that cannot be asked is not free.
func (w *watch) freeAt(name string) (bool, error) {
	rt, err := w.root()
	if err != nil {
		return false, err
	}
	defer func() { _ = rt.Close() }()
	_, err = rt.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("asking %s: %w", name, err)
	}
	return false, nil
}

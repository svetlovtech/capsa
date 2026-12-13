package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"maps"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/filetext"
)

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
func (s snapshot) all() map[string]string {
	out := maps.Clone(s.sums)
	for p, f := range s.srcs {
		out[p] = f.sum
	}
	return out
}

// countSources adds to a pass's line what the walk found of the sources: those it carries to the file's
// door (sent) and those the state holds — as sent, or as refused while their bytes stand (unchanged). A
// path of the state the folder no longer holds is gone; compare has left the sources out of its count.
func (n *watchCounts) countSources(sent, refused map[string]string, now snapshot) {
	for p, f := range now.srcs {
		if sent[p] == f.sum || refused[p] == f.sum {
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

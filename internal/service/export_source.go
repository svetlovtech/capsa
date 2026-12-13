package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A Document's source in an export. A Document is a concept whose text was read from a file, and the file is
// in the store by the SHA-256 its frontmatter names (okf.SourceSHAKey): an export carries it under
// files/<sha256>, once a hash. A bundle without a Document writes the directory it wrote before, and nothing
// under files/. The import takes a source back by the hash (import_source.go).

// SourceDir is the directory of an export where a Document's source is carried.
const SourceDir = "files"

// SourceName is a source's name under an export's root: SourceDir and the SHA-256 of its bytes.
func SourceName(sum string) string { return SourceDir + "/" + sum }

// ErrSourcePath is a collision in an export: a concept stands under files/<sha256>/ and a Document's source
// goes to files/<sha256>. One path cannot be a file and a directory, and an export omits neither: the export
// of the bundle ends with it, an export into a directory at the write and one that streams before its first
// byte (refuseCollision).
var ErrSourcePath = errors.New("a directory stands where a Document's source goes; a concept under it and the source cannot share one path")

// sourceHashOf is the hash of the source a concept's file names, as an export reads a stored row
// (sourceSum); a file that does not parse names none.
func sourceHashOf(c *store.ConceptContent) (string, bool) {
	parsed, err := okf.ParseConcept(c.Path, path.Dir(c.Path), []byte(c.Content))
	if err != nil {
		return "", false
	}
	return sourceSum(parsed)
}

// validSourceHash says whether sum is a SHA-256 as a source is named: 64 lower-case hex characters.
func validSourceHash(sum string) bool {
	if len(sum) != sha256.Size*2 {
		return false
	}
	for _, ch := range sum {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// sourceDirOf is the name a concept's path stands under files/<name>/ when the name is a SHA-256 as a source
// is named: the path a Document's source of that hash takes in an export, where it cannot stand with the
// concept under it.
func sourceDirOf(p string) (string, bool) {
	first, rest, split := strings.Cut(p, "/")
	if !split || first != SourceDir {
		return "", false
	}
	name, _, under := strings.Cut(rest, "/")
	if !under || !validSourceHash(name) {
		return "", false
	}
	return name, true
}

// drySink is an export's walk into nothing: it names the files and the sources the walk carries, and writes
// none. A walk made into it asks of the store what the export asks of a file and of a source — an index it
// lists for nobody — so what it names is what an archive would hold.
type drySink struct {
	files   []string
	sources []string
}

func (d *drySink) file(c store.ConceptContent) error { //nolint:gocritic // exportSink's signature: one walk feeds every sink alike
	d.files = append(d.files, c.Path)
	return nil
}
func (d *drySink) source(sum string, _ *store.BlobMeta, _ io.Reader) error {
	d.sources = append(d.sources, sum)
	return nil
}
func (d *drySink) index(*store.Bundle, []indexEntry) error { return nil }
func (d *drySink) remove(string) error                     { return nil }

// refuseCollision ends an export that streams when what it carries holds a collision (ErrSourcePath): such
// an archive is one the import refuses, and an answer that has begun has no status to give. So the walk is
// made once more, into nothing, before the first byte — and only where a path the export carries stands under
// files/<sha256>/: a bundle with no such concept is asked nothing more. The paths are what the export has
// read already — the feed's, or the rows of a whole bundle — never a listing of their own.
func refuseCollision(walk func(*drySink) error, paths []string) error {
	if !slices.ContainsFunc(paths, func(p string) bool {
		_, ok := sourceDirOf(p)
		return ok
	}) {
		return nil
	}
	var d drySink
	if err := walk(&d); err != nil {
		return err
	}
	for _, sum := range d.sources {
		for _, p := range d.files {
			if dir, ok := sourceDirOf(p); ok && dir == sum {
				return fmt.Errorf("export bundle: %s: %w", SourceName(sum), ErrSourcePath)
			}
		}
	}
	return nil
}

// carriedPaths names the concepts an export in step with the feed carries: those the feed changed and a
// delete did not take away, or — a change of the whole bundle — every concept the store holds. A whole
// window's concepts are read here once, as its walk would read them, and kept in the window for its walks:
// the listing is the export's own, and the check adds none. A window that is not whole asks nothing.
func carriedPaths(ctx context.Context, repo store.Store, b *store.Bundle, w *exportWindow) ([]string, error) {
	if !w.whole {
		var paths []string
		for _, p := range slices.Sorted(maps.Keys(w.paths)) {
			if !w.gone[p] {
				paths = append(paths, p)
			}
		}
		return paths, nil
	}
	rows, err := repo.ListConceptContents(ctx, b.Slug)
	if err != nil {
		return nil, fmt.Errorf("export bundle: %w", err)
	}
	w.rows = rows
	paths := make([]string, 0, len(rows))
	for i := range rows {
		paths = append(paths, rows[i].Path)
	}
	return paths, nil
}

// exportWalk is one export's walk over its sink: a concept's file through the sink and, after a Document's,
// its source under files/<sha256> when the store holds it — once a hash in the export. A source the store
// does not hold is not carried, and nothing says so: the concept's file names it, as before the export.
type exportWalk struct {
	repo store.Store
	b    *store.Bundle
	e    exportSink
	seen map[string]bool
}

// concept writes a concept's file and carries the source of a Document.
func (w *exportWalk) concept(ctx context.Context, c *store.ConceptContent) error {
	if err := w.e.file(*c); err != nil {
		return err
	}
	if w.repo == nil {
		return nil // no store behind the walk: the files alone
	}
	sum, ok := sourceHashOf(c)
	if !ok || w.seen[sum] {
		return nil
	}
	w.seen[sum] = true
	meta, rc, err := w.repo.GetBlob(ctx, w.b, sum)
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrBlobInvalid):
		return nil
	case err != nil:
		return fmt.Errorf("export bundle: the source %s: %w", sum, err)
	}
	defer func() { _ = rc.Close() }()
	return w.e.source(sum, meta, rc)
}

// writeSource writes a Document's source under root as files/<sha256>: size bytes of r, private to the
// owner, as a concept's file is. With changedOnly, a file that is already there with the hash's bytes is
// left alone — its time of modification stays. It says whether a file was written. A copy that ends before
// its size, or whose bytes are not the ones its name says, leaves nothing: a half-written source is removed.
func writeSource(root *os.Root, sum string, size int64, r io.Reader, changedOnly bool) (bool, error) {
	rel := SourceName(sum)
	if changedOnly {
		if holds, err := holdsSource(root, rel, size, sum); err != nil || holds {
			return false, err
		}
	}
	// A concept under files/<sha256>/ and a Document's source cannot share one path: the export of the
	// bundle ends here, by name — nothing of it is omitted silently.
	if info, err := root.Lstat(rel); err == nil && info.IsDir() {
		return false, fmt.Errorf("write %s: %w", rel, ErrSourcePath)
	}
	if err := root.MkdirAll(SourceDir, 0o750); err != nil {
		return false, fmt.Errorf("create the files directory: %w", err)
	}
	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return false, fmt.Errorf("write %s: %w", rel, err)
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), r)
	err = errors.Join(copyErr, f.Close())
	if err == nil && n != size {
		err = fmt.Errorf("%w: %d bytes of %d", store.ErrBlobHash, n, size)
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != sum {
		err = store.ErrBlobHash
	}
	if err != nil {
		_ = root.Remove(rel)
		return false, fmt.Errorf("write %s: %w", rel, err)
	}
	return true, nil
}

// holdsSource says whether the source is under root with these bytes: the count first, then the hash of what
// is there — read once and held by nothing. A file that cannot be read, or is another, is not the source: the
// write that follows reports its own error.
func holdsSource(root *os.Root, rel string, size int64, sum string) (bool, error) {
	f, err := root.Open(rel)
	if err != nil {
		return false, nil
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil || n != size {
		return false, nil
	}
	return hex.EncodeToString(h.Sum(nil)) == sum, nil
}

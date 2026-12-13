package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"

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
		return false, fmt.Errorf("write %s: a directory stands where a Document's source goes; a concept under it and the source cannot share one path", rel)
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

package filestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// hashForm is the one name a blob takes: the SHA-256 of its bytes, 64 lower-case hex characters. A hash of
// another form is refused before a path is made.
var hashForm = regexp.MustCompile(`^[0-9a-f]{64}$`)

// pairForm is a directory of the store: the two hex characters a hash's name begins with.
var pairForm = regexp.MustCompile(`^[0-9a-f]{2}$`)

// ErrNotDir marks a directory that stands as a file: the store is not opened over it.
var errNotDir = errors.New("capsa: the file store's path is not a directory")

// Local is the Store of one directory, content-addressed: a blob at <dir>/<aa>/<bb>/<sha256> — two hex
// bytes, two directories, the file —, reached through an os.Root so no path leaves the directory. A blob is
// written to a temporary name beside its own and renamed, so a reader meets whole bytes or none.
type Local struct {
	root *os.Root
	dir  string
	max  int64
}

// NewLocal opens dir as a store, making it where it stands not, with the bound of a write in bytes (zero
// or below: defaultMax). The directory and what it holds are capsa's alone: 0700 and 0600.
func NewLocal(dir string, bound int64) (*Local, error) {
	if dir == "" {
		return nil, fmt.Errorf("%w: no directory is named", errNotDir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		if info, serr := os.Lstat(dir); serr == nil && !info.IsDir() {
			return nil, fmt.Errorf("%w: the path stands as a file", errNotDir)
		}
		return nil, fmt.Errorf("filestore: make the directory: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("filestore: ask the directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %s", errNotDir, dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("filestore: open the directory: %w", err)
	}
	if bound <= 0 {
		bound = defaultMax
	}
	return &Local{root: root, dir: dir, max: bound}, nil
}

// Dir is the directory the store keeps, as it was named.
func (l *Local) Dir() string { return l.dir }

// Max is the bound of a write in bytes.
func (l *Local) Max() int64 { return l.max }

// Close releases the directory's handle. The blobs stay.
func (l *Local) Close() error {
	if err := l.root.Close(); err != nil {
		return fmt.Errorf("filestore: close the directory: %w", err)
	}
	return nil
}

// pathOf is a well-formed hash's place in the directory.
func pathOf(sum string) string { return sum[:2] + "/" + sum[2:4] + "/" + sum }

// Put is Store.Put. The declared size is asked against the bound before a byte is read, and the stream is
// counted as it flows: one that ends before its size, or gives more than it, or whose bytes hash to another
// name, is refused whole — the temporary file goes with it, and nothing of the blob stays. A hash the store
// holds writes nothing and reads none of the stream; its time moves, so a blob a write may still be standing
// for is never taken for old.
func (l *Local) Put(ctx context.Context, sum string, size int64, r io.Reader) error {
	if !hashForm.MatchString(sum) || size < 0 {
		return store.ErrBlobInvalid
	}
	if size > l.max {
		return &store.BlobTooLargeError{Size: size, Max: l.max}
	}
	switch _, err := l.Stat(ctx, sum); {
	case err == nil:
		now := time.Now()
		if err := l.root.Chtimes(pathOf(sum), now, now); err != nil {
			return fmt.Errorf("filestore: touch the blob: %w", mapErr(err))
		}
		return nil
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	dir := sum[:2] + "/" + sum[2:4]
	if err := l.root.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("filestore: make the blob's directory: %w", err)
	}
	// The temporary file is made by its absolute place — the store's own directory under the two of the
	// hash — so the name is exclusive; the rename goes through the root.
	tmp, err := os.CreateTemp(filepath.Join(l.dir, dir), ".put-*")
	if err != nil {
		return fmt.Errorf("filestore: make the temporary file: %w", err)
	}
	tmpPath := dir + "/" + filepath.Base(tmp.Name())
	err = l.write(tmp, sum, size, r)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		if err = l.root.Rename(tmpPath, pathOf(sum)); err != nil {
			err = fmt.Errorf("filestore: name the blob: %w", err)
		}
	}
	if err != nil {
		_ = l.root.Remove(tmpPath)
		return err
	}
	return nil
}

// write puts size bytes of r into tmp and checks them against the hash: exactly the declared count, and no
// byte more. A context that ended while the stream flowed takes the write back too.
func (l *Local) write(tmp *os.File, sum string, size int64, r io.Reader) error {
	h := sha256.New()
	n, err := io.CopyN(io.MultiWriter(tmp, h), r, size)
	if err != nil {
		return fmt.Errorf("%w: the stream gave %d bytes and declared %d", store.ErrBlobHash, n, size)
	}
	var one [1]byte
	// ReadFull answers io.EOF with nothing read at a stream's end: a byte more than declared is a refusal.
	if n, _ := io.ReadFull(r, one[:]); n > 0 {
		return fmt.Errorf("%w: the stream gave more than the %d bytes it declared", store.ErrBlobHash, size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%w: the bytes hash to %s", store.ErrBlobHash, got)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("filestore: flush the temporary file: %w", err)
	}
	return nil
}

// Stat is Store.Stat: the size of the file the hash names.
func (l *Local) Stat(_ context.Context, sum string) (int64, error) {
	if !hashForm.MatchString(sum) {
		return 0, store.ErrBlobInvalid
	}
	info, err := l.root.Stat(pathOf(sum))
	switch {
	case err == nil:
		return info.Size(), nil
	case errors.Is(err, fs.ErrNotExist):
		return 0, store.ErrNotFound
	default:
		return 0, fmt.Errorf("filestore: ask the blob: %w", mapErr(err))
	}
}

// ModTime is Store.ModTime: the file's time — set by the write that named it, and moved by a Put of a hash
// the store holds.
func (l *Local) ModTime(_ context.Context, sum string) (time.Time, error) {
	if !hashForm.MatchString(sum) {
		return time.Time{}, store.ErrBlobInvalid
	}
	info, err := l.root.Stat(pathOf(sum))
	switch {
	case err == nil:
		return info.ModTime(), nil
	case errors.Is(err, fs.ErrNotExist):
		return time.Time{}, store.ErrNotFound
	default:
		return time.Time{}, fmt.Errorf("filestore: ask the blob: %w", mapErr(err))
	}
}

// List is Store.List: the two directories of a blob's name are the store's, and a file named by a hash under
// them is a blob. What stands there of another name — a temporary file a cut write left — is not the store's
// and is left out. A blob taken while the list ran is left out too.
func (l *Local) List(ctx context.Context, visit func(Blob) error) error {
	fsys := l.root.FS()
	tops, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return fmt.Errorf("filestore: list the store: %w", mapErr(err))
	}
	for _, top := range tops {
		if !top.IsDir() || !pairForm.MatchString(top.Name()) {
			continue
		}
		seconds, err := fs.ReadDir(fsys, top.Name())
		if err != nil {
			return fmt.Errorf("filestore: list the store: %w", mapErr(err))
		}
		for _, second := range seconds {
			if !second.IsDir() || !pairForm.MatchString(second.Name()) {
				continue
			}
			dir := top.Name() + "/" + second.Name()
			files, err := fs.ReadDir(fsys, dir)
			if err != nil {
				return fmt.Errorf("filestore: list the store: %w", mapErr(err))
			}
			for _, file := range files {
				if !file.Type().IsRegular() || !hashForm.MatchString(file.Name()) {
					continue
				}
				info, err := file.Info()
				if errors.Is(err, fs.ErrNotExist) {
					continue // taken between the listing and the read of its facts
				}
				if err != nil {
					return fmt.Errorf("filestore: list the store: %w", mapErr(err))
				}
				if err := ctx.Err(); err != nil {
					return fmt.Errorf("filestore: the list was cut: %w", err)
				}
				if err := visit(Blob{SHA256: file.Name(), Size: info.Size(), ModTime: info.ModTime()}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Open is Store.Open: the bytes as they were stored.
func (l *Local) Open(_ context.Context, sum string) (io.ReadCloser, error) {
	if !hashForm.MatchString(sum) {
		return nil, store.ErrBlobInvalid
	}
	f, err := l.root.Open(pathOf(sum))
	switch {
	case err == nil:
		return f, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, store.ErrNotFound
	default:
		return nil, fmt.Errorf("filestore: open the blob: %w", mapErr(err))
	}
}

// Delete is Store.Delete: the file goes; the directories it stood in stay, empty.
func (l *Local) Delete(_ context.Context, sum string) error {
	if !hashForm.MatchString(sum) {
		return store.ErrBlobInvalid
	}
	err := l.root.Remove(pathOf(sum))
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return store.ErrNotFound
	default:
		return fmt.Errorf("filestore: delete the blob: %w", mapErr(err))
	}
}

// mapErr keeps a missing path — the directory removed under the store — as the store's not-found; every
// other error is the system's own.
func mapErr(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return store.ErrNotFound
	}
	return err
}

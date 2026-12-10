package service

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// A whole bundle moves between capsa and a script in two ways: the files a request carried are stored
// as an import, and the files of an export are answered as one archive. Neither is an MCP tool: an
// import is asked for by a person or a script, and a model is never offered one on every turn
// (docs/design.md).

// A private directory is made by the service alone, under the OS temp: 0700 from its making, and gone
// when the call that made it ends, a failed one too.
const (
	importTempPattern = "capsa-import-*"
	exportTempPattern = "capsa-export-*"
)

// ErrPartName is a file of a request whose name is not a path in the bundle. The refusal names the rule
// and the file's place in the request, never its name.
var ErrPartName = errors.New("a part's name is not a path in the bundle")

// ImportParts is what a request carried, one file at a time: each is handed to yield with its path and
// a reader of its bytes, which is read where it stands and never held whole. It ends with nil after the
// last file, or sooner with the error yield answered.
type ImportParts func(yield func(name string, r io.Reader) error) error

// ImportRequest stores what a request carried as the import of a directory: the files go into a private
// directory and ImportBundleWith runs over it with no option set — no prune, no wrap, no allowed
// secret, no exclusion. A file whose name is not a path in the bundle stops the request before anything
// is stored. The token's bundle restriction is checked by the route before the call; actor is the name
// the audit row carries.
func (s *Service) ImportRequest(ctx context.Context, actor, slug string, parts ImportParts) (*ImportStats, error) {
	if !validSlug(slug) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, slug)
	}
	dir, err := os.MkdirTemp("", importTempPattern)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := writeRequestFiles(dir, parts); err != nil {
		return nil, err
	}
	return s.ImportBundleWith(ctx, actor, dir, slug, ImportOptions{})
}

// writeRequestFiles writes what a request carried under dir through an os.Root: a path in the bundle
// names its file, and nothing a request carries reaches outside dir.
func writeRequestFiles(dir string, parts ImportParts) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("import bundle: %w", err)
	}
	defer func() { _ = root.Close() }()
	n := 0
	err = parts(func(name string, r io.Reader) error {
		n++
		if !bundlePath(name) {
			return fmt.Errorf("%w: file %d", ErrPartName, n)
		}
		return writeRequestFile(root, name, r)
	})
	if err != nil {
		return fmt.Errorf("import bundle: %w", err)
	}
	return nil
}

// writeRequestFile streams one file's bytes to its place under root. Two parts of one name: the last is
// the file.
func writeRequestFile(root *os.Root, name string, r io.Reader) error {
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", name, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// bundlePath says whether name is a path in a bundle: relative, /-separated, no empty segment, no ..,
// no backslash, no leading slash and no control character.
func bundlePath(name string) bool {
	if strings.Contains(name, `\`) || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return false
	}
	for seg := range strings.SplitSeq(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// ExportArchive writes the bundle to w as one gzip'd tar stream: the files ExportBundle writes into a
// directory, index.md among them, and no others — written by the same code, so there is no second
// writer of a file. The token's bundle restriction holds as on every read: a foreign bundle is
// ErrNoBundle, like an unknown one. Returns how many files the archive holds. The archive is a copy of
// the bundle's content: whoever downloads it protects it (docs/hardening.md).
func (s *Service) ExportArchive(ctx context.Context, tok *store.Token, slug string, w io.Writer) (int, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return 0, err
	}
	if err := visible(tok, b); err != nil {
		return 0, err
	}
	dir, err := os.MkdirTemp("", exportTempPattern)
	if err != nil {
		return 0, fmt.Errorf("export bundle: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if _, err := s.ExportBundle(ctx, slug, dir, false); err != nil {
		return 0, err
	}
	return writeArchive(dir, w)
}

// writeArchive writes the regular files under dir to w, in path order: a file's name in the archive is
// its path from dir, and its mode is the directory's.
func writeArchive(dir string, w io.Writer) (int, error) {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	n := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("export bundle: read a file's info: %w", err)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if err := archiveFile(tw, dir, p, info); err != nil {
			return err
		}
		n++
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("export bundle: write the archive: %w", err)
	}
	if err := tw.Close(); err != nil {
		return 0, fmt.Errorf("export bundle: write the archive: %w", err)
	}
	if err := gz.Close(); err != nil {
		return 0, fmt.Errorf("export bundle: write the archive: %w", err)
	}
	return n, nil
}

// archiveFile puts one file of dir into the archive as tw's next entry.
func archiveFile(tw *tar.Writer, dir, p string, info fs.FileInfo) error {
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return fmt.Errorf("export bundle: write the archive: %w", err)
	}
	if err := tw.WriteHeader(&tar.Header{
		Name: filepath.ToSlash(rel), Mode: int64(info.Mode().Perm()), Size: info.Size(), Typeflag: tar.TypeReg,
	}); err != nil {
		return fmt.Errorf("export bundle: write the archive: %w", err)
	}
	f, err := os.Open(p)
	if err != nil {
		return fmt.Errorf("export bundle: write the archive: %w", err)
	}
	if _, err := io.Copy(tw, f); err != nil {
		_ = f.Close()
		return fmt.Errorf("export bundle: write the archive: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("export bundle: write the archive: %w", err)
	}
	return nil
}

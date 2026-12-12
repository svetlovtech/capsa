// Package example holds the starter bundle `capsa example` writes: the smoke
// test's three fictional concepts, as the binary ships them.
package example

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Bundle is the starter bundle: an OKF v0.3 directory — index.md and three
// concepts under concepts/ — about a fictional monitoring stack. The files are
// testdata/smoke's; a test holds the two as one.
//
//go:embed index.md concepts
var Bundle embed.FS

// The refusals of Write: each leaves the directory as it was.
var (
	// ErrNotEmpty: the directory holds an entry, and nothing is written over a file.
	ErrNotEmpty = errors.New("the directory holds an entry")
	// ErrNotDirectory: the path is a file.
	ErrNotDirectory = errors.New("the path is a file, not a directory")
)

const (
	dirMode  os.FileMode = 0o755
	fileMode os.FileMode = 0o644
)

// Write writes Bundle's files under dir — made when it is not there — and
// answers how many it wrote. A directory that holds anything is refused with
// ErrNotEmpty and a path that is a file with ErrNotDirectory: nothing is
// written in either case, and no file is ever written over. A file that cannot
// be written takes back those written before it — its own files alone, never one another hand wrote
// while it worked — and dir with them when Write made it.
func Write(dir string) (int, error) {
	names, err := fileNames(Bundle)
	if err != nil {
		return 0, err
	}
	made, err := checkDir(dir)
	if err != nil {
		return 0, err
	}
	// The directories the bundle needs and that stand now were there before this call: they stay. The
	// rest are this call's — a write makes them — and go when a write fails.
	kept := standingDirs(dir, names)
	var written []string
	for _, name := range names {
		if err := writeOne(dir, name); err != nil {
			return 0, errors.Join(err, undo(dir, names, written, kept, made))
		}
		written = append(written, name)
	}
	return len(names), nil
}

// standingDirs is the set of the bundle's directories under dir that stand now.
func standingDirs(dir string, names []string) map[string]bool {
	root := filepath.Clean(dir)
	kept := map[string]bool{}
	for _, name := range names {
		if d := filepath.Dir(filepath.Join(root, filepath.FromSlash(name))); d != root {
			if _, err := os.Stat(d); err == nil {
				kept[d] = true
			}
		}
	}
	return kept
}

// fileNames is every file of the bundle, slash-separated, in the order a walk
// reads them: a directory before what it holds.
func fileNames(fsys fs.FS) ([]string, error) {
	var names []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk the bundle: %w", err)
	}
	return names, nil
}

// checkDir says whether dir is to be made: it refuses a directory that holds
// an entry and a path that is a file, and answers false for one that stands
// empty.
func checkDir(dir string) (bool, error) {
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("the directory %s: %w", dir, err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%w: %s", ErrNotDirectory, dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, fmt.Errorf("the directory %s: %w", dir, err)
	}
	if len(entries) > 0 {
		return false, fmt.Errorf("%w: %s holds %d", ErrNotEmpty, dir, len(entries))
	}
	return false, nil
}

// writeOne writes one file of the bundle under dir; a test replaces it.
var writeOne = writeFile

// writeFile writes one file of the bundle under dir: its directory made when
// absent, the file created — never opened over one that stands.
func writeFile(dir, name string) error {
	target := filepath.Join(dir, filepath.FromSlash(name))
	data, err := Bundle.ReadFile(name)
	if err != nil {
		return fmt.Errorf("the bundle's %s: %w", name, err)
	}
	if err := os.MkdirAll(filepath.Dir(target), dirMode); err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		// The partial file is this call's: it goes now, and a removal that fails is said with the rest.
		err = errors.Join(werr, cerr)
		if rerr := os.Remove(target); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, rerr)
		}
		return fmt.Errorf("write %s: %w", target, err)
	}
	return nil
}

// undo takes back what a failed write left under dir: each file Write wrote, by
// its path — one another hand wrote is not among them — then the bundle's
// directories that did not stand before the write, empty now — never a tree, and
// dir itself only when Write made it. The directory is compared cleaned: one
// named with a separator at its end is the same directory to the cleanup as one
// without. What is not there is no error; what cannot go is said.
func undo(dir string, names, written []string, kept map[string]bool, made bool) error {
	root := filepath.Clean(dir)
	var errs []error
	for _, name := range written {
		target := filepath.Join(root, filepath.FromSlash(name))
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	var dirs []string
	for _, name := range names {
		if d := filepath.Dir(filepath.Join(root, filepath.FromSlash(name))); d != root && !kept[d] && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	// The deepest first: a directory goes when what it holds is gone.
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
	for _, d := range dirs {
		if err := os.Remove(d); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if made {
		if err := os.Remove(root); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Package example holds the starter bundle `capsa example` writes: three
// fictional concepts of a first project, as the binary ships them.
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
// concepts under concepts/ — about a fictional monitoring stack, written to
// lint to no finding. The files are testdata/smoke's; a test holds the two as one.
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
// be written takes back what this call wrote and made — its files, the
// directories it created, never a thing another hand made — and dir with them
// when this call made it.
func Write(dir string) (int, error) {
	names, err := fileNames(Bundle)
	if err != nil {
		return 0, err
	}
	made, err := checkDir(dir)
	if err != nil {
		return 0, err
	}
	root := filepath.Clean(dir)
	// What this call creates: the destination, when its exclusive making succeeded, and every
	// directory a write made — never one inferred from an earlier look.
	var mine []string
	if made {
		if err := os.MkdirAll(filepath.Dir(root), dirMode); err != nil {
			return 0, fmt.Errorf("write the directory %s: %w", root, err)
		}
		if err := mkdirOne(root, dirMode); err != nil {
			if !errors.Is(err, fs.ErrExist) {
				return 0, fmt.Errorf("write the directory %s: %w", root, err)
			}
			// Another hand made it first: it stands, and it is not this call's to take back.
		} else {
			mine = append(mine, root)
		}
	}
	var written []string
	for _, name := range names {
		created, err := writeOne(root, name)
		mine = append(mine, created...)
		if err != nil {
			return 0, errors.Join(err, undo(root, written, mine))
		}
		written = append(written, name)
	}
	return len(names), nil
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

// mkdirOne makes one directory, exclusively; a test replaces it.
var mkdirOne = os.Mkdir

// writeOne writes one file of the bundle under dir and answers the directories
// the call made for it; a test replaces it.
var writeOne = writeFile

// writeFile writes one file of the bundle under dir: the directories it needs
// are made one level at a time and exclusively — a level that stands, or that
// another hand made first, is not answered — and the file is created, never
// opened over one that stands.
func writeFile(dir, name string) ([]string, error) {
	target := filepath.Join(dir, filepath.FromSlash(name))
	data, err := Bundle.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("the bundle's %s: %w", name, err)
	}
	mine, err := makeDirs(dir, filepath.Dir(target))
	if err != nil {
		return mine, fmt.Errorf("write %s: %w", target, err)
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return mine, fmt.Errorf("write %s: %w", target, err)
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		// The partial file is this call's: it goes now, and a removal that fails is said with the rest.
		err = errors.Join(werr, cerr)
		if rerr := os.Remove(target); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, rerr)
		}
		return mine, fmt.Errorf("write %s: %w", target, err)
	}
	return mine, nil
}

// makeDirs makes the directories between dir and root that do not stand, the
// shallowest first and each exclusively, and answers those this call made. A
// level that another hand made first is passed and is not among them.
func makeDirs(root, dir string) ([]string, error) {
	if dir == root {
		return nil, nil
	}
	var missing []string
	for d := dir; ; d = filepath.Dir(d) {
		_, err := os.Stat(d)
		switch {
		case err == nil:
		case errors.Is(err, fs.ErrNotExist):
			missing = append(missing, d)
		default:
			return nil, fmt.Errorf("the directory %s: %w", d, err)
		}
		if d == root || d == filepath.Dir(d) {
			break
		}
	}
	slices.Reverse(missing)
	var mine []string
	for _, d := range missing {
		if err := os.Mkdir(d, dirMode); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return mine, fmt.Errorf("make the directory %s: %w", d, err)
		}
		mine = append(mine, d)
	}
	return mine, nil
}

// undo takes back what a failed write left under root: each file this call
// wrote, by its path — one another hand wrote is not among them — then the
// directories this call created, the deepest first, each only when it is empty —
// never a tree. The directory is compared cleaned: one named with a separator
// at its end is the same directory to the cleanup as one without. What is not
// there is no error; what cannot go is said.
func undo(root string, written, mine []string) error {
	var errs []error
	for _, name := range written {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(name))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	slices.SortFunc(mine, func(a, b string) int { return len(b) - len(a) })
	seen := map[string]bool{}
	for _, d := range mine {
		if seen[d] {
			continue
		}
		seen[d] = true
		if err := os.Remove(d); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

package fetch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// EnvRoots names the setting whose list of absolute paths a file may be read from by its path.
const EnvRoots = "CAPSA_FILE_ROOTS"

var (
	// ErrNoRoots marks a path asked while no root is named: a file goes in by its URL alone then.
	ErrNoRoots = errors.New("capsa: no root is named")

	// ErrOutsideRoots marks a path that does not stand under a root: a traversal, a link out, a directory — or
	// anything that is not a regular file.
	ErrOutsideRoots = errors.New("capsa: the path is not a file under a root")
)

// Open opens for reading — and nothing more: no byte is read here — the file a path names under the roots
// CAPSA_FILE_ROOTS names. With no root named, no path is taken. The path is absolute and, as written, stands
// under a root; then every link on its way is walked by the operating system under that root alone, so a link
// out is refused as a traversal is. A directory and anything that is not a regular file is refused. The name
// answered is the file's path under its root — the name a Document takes. The caller closes the file.
func Open(p string, roots []string) (*os.File, string, error) {
	if len(roots) == 0 {
		return nil, "", fmt.Errorf("%w — %s names the paths a file may be read from", ErrNoRoots, EnvRoots)
	}
	if !filepath.IsAbs(p) {
		return nil, "", fmt.Errorf("%w: %s is not an absolute path", ErrOutsideRoots, p)
	}
	rel, root, err := under(filepath.Clean(p), roots)
	if err != nil {
		return nil, "", err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, "", fmt.Errorf("open the root: %w", err)
	}
	defer func() { _ = dir.Close() }()
	// Asked of the file as it stands under the root — links walked — before it is opened: a file that is not a
	// regular one is refused here, where asking costs nothing.
	if info, err := dir.Stat(rel); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", fmt.Errorf("no file stands at %s: %w", p, err)
		}
		return nil, "", fmt.Errorf("%w: %s", ErrOutsideRoots, p)
	} else if !info.Mode().IsRegular() {
		return nil, "", fmt.Errorf("%w: %s is not a regular file", ErrOutsideRoots, p)
	}
	f, err := dir.Open(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", fmt.Errorf("no file stands at %s: %w", p, err)
		}
		return nil, "", fmt.Errorf("%w: %s — a traversal or a link out", ErrOutsideRoots, p)
	}
	return f, filepath.ToSlash(rel), nil
}

// under is the root an absolute, cleaned path stands under as written, and the path relative to it. The root
// itself is a directory, and no file.
func under(p string, roots []string) (rel, root string, err error) {
	for _, named := range roots {
		root = filepath.Clean(named)
		rel, err = filepath.Rel(root, p)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		return rel, root, nil
	}
	return "", "", fmt.Errorf("%w: %s — %s names the roots", ErrOutsideRoots, p, EnvRoots)
}

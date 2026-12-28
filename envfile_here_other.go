//go:build !unix

package capsa

import "os"

// openNoFollow opens the file at path for reading: the system has no flag to refuse a link at the open,
// so the selection's own Lstat is the link's guard here, and the documents say what a build for this
// system asks and leaves unasked. The tests put a counting fake there.
var openNoFollow = func(path string) (*os.File, error) {
	return os.Open(path)
}

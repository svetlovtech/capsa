//go:build !unix

package capsa

import "io/fs"

// ownedAlone: a system without a file's owner has none to compare, and its mode's bits say nothing of
// who may write — the access list does, which capsa does not read. A regular file that is no link is the
// user's own.
func ownedAlone(fs.FileInfo, int) bool { return true }

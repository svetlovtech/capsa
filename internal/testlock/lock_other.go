//go:build !unix

package testlock

import "os"

// lockFile does nothing where the system has no file lock: the tests of one
// test binary run one at a time on their server anyway, and HELIX_URL names
// a server that must be theirs alone.
func lockFile(*os.File) error { return nil }

// unlockFile is lockFile's other half.
func unlockFile(*os.File) error { return nil }

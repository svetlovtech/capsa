//go:build !unix

package testlock

import "os"

// lockFile does nothing where the system has no file lock: the tests of one binary run one at a time on their server anyway.
func lockFile(*os.File) error { return nil }

func unlockFile(*os.File) error { return nil }

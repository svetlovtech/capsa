//go:build unix

package testlock

import (
	"fmt"
	"os"
	"syscall"
)

// lockFile takes an exclusive lock on the file, waiting for whoever holds
// it. The kernel releases it when the process ends, however it ended.
func lockFile(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("flock %s: %w", f.Name(), err)
	}
	return nil
}

// unlockFile releases the lock lockFile took.
func unlockFile(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		return fmt.Errorf("funlock %s: %w", f.Name(), err)
	}
	return nil
}

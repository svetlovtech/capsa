//go:build unix

package capsa

import (
	"os"
	"syscall"
)

// openNoFollow opens the file at path for reading without following a link: a link in the name is
// refused at the open (ELOOP) and the file behind one is never opened by it, and a name that is not a
// regular file is asked for without waiting on it (O_NONBLOCK — a FIFO would hold the open for a
// writer). The load asks the descriptor it answers for what the selection asked of the name. The tests
// put a counting fake there.
var openNoFollow = func(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

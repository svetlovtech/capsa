//go:build darwin

package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"syscall"
)

// systemStart reads the moment a process started: the seconds of it, the first field of the kinfo_proc the
// kernel answers to kern.proc.pid. Sysctl ends its string at the first zero byte, and the bytes after are
// zero for every year before 2106: the seconds are read little-endian, as both architectures write them.
// A moment cut by a zero byte in its middle reads the same at every ask of the same process, which is all
// the pid file needs of it.
func systemStart(pid string) (int, error) {
	s, err := syscall.Sysctl("kern.proc.pid." + pid)
	if err != nil {
		return 0, fmt.Errorf("process %s: %w", pid, err)
	}
	if s == "" {
		return 0, fmt.Errorf("process %s: no start in its record", pid)
	}
	var b [8]byte
	copy(b[:], s)
	sec := binary.LittleEndian.Uint64(b[:])
	if sec > math.MaxInt32 {
		return 0, fmt.Errorf("process %s: its start is out of range", pid)
	}
	return int(sec), nil
}

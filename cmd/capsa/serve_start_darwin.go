//go:build darwin

package main

import (
	"fmt"
	"math"
	"strconv"
	"syscall"
	"unsafe"
)

// The kernel's own numbers, which the standard library's syscall does not name for this system: the top
// of the kernel's tree, the node of the processes, the question about one process by its pid, and the
// system call that asks (xnu, bsd/sys/sysctl.h and bsd/kern/syscalls.master, read 2026-12-13).
const (
	sysCTLKern     = 1
	sysKernProc    = 14
	sysKernProcPID = 1
	sysSYSCTL      = 202
)

// kernProcRoom is the room of the kernel's answer to a question about one process: struct kinfo_proc as a
// 64-bit process reads it, and more than it.
const kernProcRoom = 768

// systemStart reads the moment a process started: the seconds of it, the first field of the record the
// kernel answers to a question by the MIB — the question `ps` asks, [CTL_KERN, KERN_PROC, KERN_PROC_PID,
// pid]. The name form, kern.proc.pid.<pid>, is not asked: macOS 26 refuses it with «no such file» for a
// process that runs (measured by CI's macOS leg, 2026-12-13). A pid no process has is no error from the
// kernel: its answer is empty, and that is the error here.
func systemStart(pid string) (int, error) {
	n, err := strconv.Atoi(pid)
	if err != nil || n <= 0 || n > math.MaxInt32 {
		return 0, fmt.Errorf("process %s: not a pid", pid)
	}
	pid32 := int32(n) // #nosec G109 -- n is above zero and under MaxInt32, as the line before asks
	mib := [4]int32{sysCTLKern, sysKernProc, sysKernProcPID, pid32}
	var buf [kernProcRoom]byte
	size := uintptr(len(buf))
	_, _, errno := syscall.Syscall6(sysSYSCTL, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, 0) // #nosec G103 -- the three addresses of this function's own, each of a buffer that outlives the call
	if errno != 0 {
		return 0, fmt.Errorf("process %s: %w", pid, errno)
	}
	start, err := kernProcStart(buf[:size])
	if err != nil {
		return 0, fmt.Errorf("process %s: %w", pid, err)
	}
	return start, nil
}

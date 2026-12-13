//go:build darwin

package main

import "syscall"

// processEnded says whether a process is gone: the system takes the exit of a process whose starter
// ended, and answers no more for its pid.
func processEnded(pid int) bool {
	return syscall.Kill(pid, 0) != nil
}

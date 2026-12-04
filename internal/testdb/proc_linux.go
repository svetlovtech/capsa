//go:build linux

package testdb

import (
	"os/exec"
	"syscall"
)

// processAlive reports whether a process of that pid exists: what tells a
// working directory nobody owns from one a running test binary uses.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// killWithParent makes the child die with the test binary: the kernel sends
// it SIGKILL when its parent ends, whatever the way it ended — a panic, a
// SIGKILL, a ^C nobody caught. The child leaves its working directory
// behind then; Main removes it when it runs.
func killWithParent(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}

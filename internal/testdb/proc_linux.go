//go:build linux

package testdb

import (
	"os/exec"
	"syscall"
)

// killWithParent makes the child die with the test binary: the kernel sends
// it SIGKILL when its parent ends, whatever the way it ended — a panic, a
// SIGKILL, a ^C nobody caught. The child leaves its working directory
// behind then; Main removes it when it runs.
func killWithParent(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}

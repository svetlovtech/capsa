//go:build !linux

package testdb

import "os/exec"

// killWithParent does nothing where the system has no parent-death signal:
// the server is stopped by Main, and a test binary killed without it leaves
// its child running. On these systems the server runs in a container.
func killWithParent(*exec.Cmd) {}

// processAlive answers true where the system's signals are not read here:
// no working directory is swept.
func processAlive(int) bool { return true }

//go:build unix && !linux && !darwin

package main

import (
	"errors"
	"fmt"
)

// systemStart: this system is not measured, and a server cannot be told from a process that has its pid.
func systemStart(pid string) (int, error) {
	return 0, fmt.Errorf("process %s: %w", pid, errors.New("this system is not built for a server started in a session of its own — start capsa serve by the system's own means"))
}

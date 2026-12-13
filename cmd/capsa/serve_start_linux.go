//go:build linux

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// procPath is where the kernel shows a process.
const procPath = "/proc"

// systemStart reads the moment a process started: the kernel's ticks since its boot, the 22nd field of
// its stat. The second field, the name, stands in parentheses and may hold spaces: the fields are counted
// after the last one.
func systemStart(pid string) (int, error) {
	raw, err := os.ReadFile(filepath.Join(procPath, pid, "stat"))
	if err != nil {
		return 0, fmt.Errorf("process %s: %w", pid, err)
	}
	_, after, found := bytes.CutLast(raw, []byte(")"))
	if !found {
		return 0, fmt.Errorf("process %s: no start in its stat", pid)
	}
	fields := strings.Fields(string(after))
	if len(fields) < 20 {
		return 0, fmt.Errorf("process %s: no start in its stat", pid)
	}
	start, err := strconv.Atoi(fields[19])
	if err != nil {
		return 0, fmt.Errorf("process %s: its start is not a number", pid)
	}
	return start, nil
}

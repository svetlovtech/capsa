//go:build linux

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// processEnded says whether a process runs no more: it is gone, or it has ended and waits for the one
// that holds it to take its exit — a process whose starter ended is not always reaped at once.
func processEnded(pid int) bool {
	raw, err := os.ReadFile(filepath.Join(procPath, strconv.Itoa(pid), "stat"))
	if err != nil {
		return true
	}
	i := bytes.LastIndexByte(raw, ')')
	return i >= 0 && strings.HasPrefix(string(raw[i+1:]), " Z")
}

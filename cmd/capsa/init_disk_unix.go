//go:build unix

package main

import (
	"io/fs"
	"syscall"
)

// ownedBy: the directory is the operator's.
func ownedBy(info fs.FileInfo, uid int) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && uid >= 0 && int64(st.Uid) == int64(uid)
}

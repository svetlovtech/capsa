//go:build unix

package capsa

import (
	"io/fs"
	"syscall"
)

// ownedAlone: the file is the user's own, and neither the group nor the other may write it.
func ownedAlone(info fs.FileInfo, uid int) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uid < 0 || int64(st.Uid) != int64(uid) {
		return false
	}
	return info.Mode().Perm()&0o022 == 0
}

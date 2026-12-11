package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// privateMode is a subtest — what names it — over a file the command wrote: its
// mode is 0600. Where the filesystem keeps no file's mode (NTFS answers 0666 to
// every file, and the permission a write asked for is not read back) the subtest
// skips and says why: it is counted as a skip, never as a pass.
func privateMode(t *testing.T, what string, info fs.FileInfo) {
	t.Helper()
	t.Run(what, func(t *testing.T) {
		if !keepsModes(t) {
			t.Skip("the filesystem keeps no file mode: the 0600 a write asked for is not read back")
		}
		assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	})
}

// keepsModes says whether the test's filesystem keeps the mode a file is written
// with: a file asked for as 0600 and answered as 0600.
func keepsModes(t *testing.T) bool {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probe")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Mode().Perm() == 0o600
}

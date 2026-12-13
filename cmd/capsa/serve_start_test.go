package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A log file never passes its bound: one that would is turned over first, and the one before is the last
// alone. A full file standing from a server that ended is turned over at the next start.
func TestServeLogIsBounded(t *testing.T) {
	dir := t.TempDir()
	path, before := filepath.Join(dir, serveLogName), filepath.Join(dir, serveLogName+serveLogOlder)
	l, err := openServeLog(path)
	require.NoError(t, err)

	_, err = l.Write(make([]byte, serveLogMax-10))
	require.NoError(t, err)
	_, err = l.Write([]byte("five\n"))
	require.NoError(t, err)
	assert.NoFileExists(t, before, "a file under its bound is not turned over")

	_, err = l.Write([]byte("one line more\n"))
	require.NoError(t, err)
	old, err := os.ReadFile(before)
	require.NoError(t, err)
	assert.Len(t, old, serveLogMax-5, "the file before is what stood at the bound")
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, int64(len("one line more\n")), info.Size(), "the new file holds what came after")

	// One write longer than a file keeps its end alone.
	_, err = l.Write(make([]byte, serveLogMax+50))
	require.NoError(t, err)
	info, err = os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, int64(serveLogMax), info.Size(), "no file is longer than the bound")

	// A full file from a server that ended: the next start makes it the one before, whatever stood there.
	// The first writer is closed first: on Windows an open file is not renamed.
	require.NoError(t, l.Close())
	require.NoError(t, os.WriteFile(before, []byte("older"), 0o600))
	l, err = openServeLog(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	assert.FileExists(t, before)
	info, err = os.Stat(before)
	require.NoError(t, err)
	assert.Equal(t, int64(serveLogMax), info.Size(), "the full file is the one before now")
}

// The pid file names a process by its pid and by the moment it started; a file that names neither is
// nobody's.
func TestParseServeRecord(t *testing.T) {
	rec, err := parseServeRecord([]byte("pid=4242\nstart=98765\n"))
	require.NoError(t, err)
	assert.Equal(t, serveRecord{pid: 4242, start: 98765}, rec)

	for name, raw := range map[string]string{
		"empty":          "",
		"another's file": "hello\n",
		"the pid alone":  "pid=4242\n",
		"not a number":   "pid=four\nstart=9\n",
	} {
		_, err := parseServeRecord([]byte(raw))
		assert.Error(t, err, name)
	}
}

// The kernel of a Mac answers a question about one process by a record whose first eight bytes are the
// seconds of its start. An empty answer is a pid no process has: the kernel says no error for it.
func TestKernProcStart(t *testing.T) {
	var answer [24]byte
	binary.LittleEndian.PutUint64(answer[:8], 1760000000)
	start, err := kernProcStart(answer[:])
	require.NoError(t, err)
	assert.Equal(t, 1760000000, start)

	for name, b := range map[string][]byte{
		"empty":        {},
		"cut":          {1, 2, 3},
		"zero":         {0, 0, 0, 0, 0, 0, 0, 0},
		"out of range": {0, 0, 0, 0, 1, 0, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := kernProcStart(b)
			assert.Error(t, err)
		})
	}
}

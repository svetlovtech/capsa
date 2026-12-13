package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/filetext"
)

// The walk takes a file of every format a reader takes, by the extension the readers' table names on a
// disk — the list is asked of the table, and the test repeats none of it — and nothing else: a file of
// another type is nobody's, a name with .conflict. before its extension is never the watch's, and a link
// is no file of the folder's.
func TestWatchWalkTakesTheReadersFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{
		"specs/spec.pdf": []byte("%PDF-1.7\n1 0 obj\n"),
		"pics/a.png":     []byte("\x89PNG\r\n\x1a\n\x00\x00"),
		"docs/d.docx":    []byte("PK\x03\x04word/document.xml"),
		"notes/n.txt":    []byte("a note in plain text\n"),
		"pages/p.html":   []byte("<!DOCTYPE html>\n<html><body>p</body></html>\n"),
		"pics/a.JPG":     []byte("\xff\xd8\xff\xe0"),
	}
	never := []string{"archive.zip", "docs/d.doc", "specs/spec.conflict.pdf", "link.pdf", ".hidden.pdf"}
	for name, data := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0o600))
	}
	for _, name := range never[:2] {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("%PDF-1.7\n"), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".hidden.pdf"), []byte("%PDF-1.7\n"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join(dir, "specs/spec.pdf"), filepath.Join(dir, "link.pdf")))

	s, err := walkFolder(dir, nil)
	require.NoError(t, err)
	assert.Empty(t, s.unread)
	for name, data := range files {
		assert.Equal(t, sourceFile{sum: sumOfBytes(data), size: int64(len(data))}, s.srcs[name], name)
	}
	for _, name := range never {
		assert.Zero(t, s.srcs[name], "%s is not the watch's", name)
	}
	assert.Empty(t, s.sums, "a source is no concept's file")

	// Every extension the readers name is taken: the folder holds one file of each.
	dir = t.TempDir()
	for _, ext := range filetext.Extensions() {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "f."+ext), []byte("x"), 0o600))
	}
	s, err = walkFolder(dir, nil)
	require.NoError(t, err)
	assert.Len(t, s.srcs, len(filetext.Extensions()), "the walk keeps no list of its own")
}

// A source is hashed anew only when its size or its time of modification differs from the last walk's,
// and at the first walk of a run; between, the walk takes the hash it took. A pass comes every interval,
// and a folder of large files would be read whole each time.
func TestWatchHashesASourceOnlyWhenItMoved(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "specs", "spec.pdf")
	require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o700))
	write := func(data string) {
		require.NoError(t, os.WriteFile(name, []byte(data), 0o600))
		at := time.Now().Add(2 * time.Second).UTC()
		require.NoError(t, os.Chtimes(name, at, at))
	}
	write("%PDF-1.7\nfirst\n")
	opens := 0
	own := openSource
	openSource = func(rt *os.Root, rel string) (*os.File, error) {
		opens++
		return rt.Open(rel)
	}
	t.Cleanup(func() { openSource = own })

	var cache sourceCache
	first, err := walkFolder(dir, &cache)
	require.NoError(t, err)
	second, err := walkFolder(dir, &cache)
	require.NoError(t, err)
	assert.Equal(t, 1, opens, "a source unchanged between two walks is opened once")
	assert.Equal(t, first.srcs, second.srcs)

	// The same count and a new time: hashed again, and the hash is the new bytes'.
	write("%PDF-1.7\nother\n")
	third, err := walkFolder(dir, &cache)
	require.NoError(t, err)
	assert.Equal(t, 2, opens)
	require.Len(t, third.srcs, 1)
	assert.Equal(t, sumOfBytes([]byte("%PDF-1.7\nother\n")), third.srcs["specs/spec.pdf"].sum)

	// Another count is hashed again without a new time.
	require.NoError(t, os.WriteFile(name, []byte("%PDF-1.7\nthird, longer\n"), 0o600))
	at := time.Now().Add(2 * time.Second).UTC()
	require.NoError(t, os.Chtimes(name, at, at))
	_, err = walkFolder(dir, &cache)
	require.NoError(t, err)
	assert.Equal(t, 3, opens)

	// The first walk of a run has no cache: every source is read.
	_, err = walkFolder(dir, nil)
	require.NoError(t, err)
	assert.Equal(t, 4, opens)
}

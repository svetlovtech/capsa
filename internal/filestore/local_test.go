package filestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

func sumOf(b string) string { h := sha256.Sum256([]byte(b)); return hex.EncodeToString(h[:]) }

// errReader fails on its first read: a stream a held hash must never ask.
type errReader struct{ reads int }

func (e *errReader) Read([]byte) (int, error) { e.reads++; return 0, errors.New("read") }

func openLocal(t *testing.T) *Local {
	t.Helper()
	l, err := NewLocal(filepath.Join(t.TempDir(), "files"), 1<<20)
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	return l
}

// filesUnder answers every regular file under dir, its path relative to it.
func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	require.NoError(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, rerr := filepath.Rel(dir, p)
			if rerr != nil {
				return rerr
			}
			names = append(names, rel)
		}
		return err
	}))
	return names
}

func TestLocalStoresByContent(t *testing.T) {
	l := openLocal(t)
	ctx := context.Background()
	a, b := "the first file's bytes\n", "the second one's, longer than the first\n"
	for _, text := range []string{a, b} {
		require.NoError(t, l.Put(ctx, sumOf(text), int64(len(text)), bytes.NewBufferString(text)))
	}
	for _, text := range []string{a, b} {
		sum := sumOf(text)
		size, err := l.Stat(ctx, sum)
		require.NoError(t, err)
		assert.Equal(t, int64(len(text)), size)
		rc, err := l.Open(ctx, sum)
		require.NoError(t, err)
		got, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		assert.Equal(t, text, string(got))
		// The place is the design's: two hex bytes, two directories, the hash — and nothing else.
		_, err = os.Stat(filepath.Join(l.Dir(), sum[:2], sum[2:4], sum))
		require.NoError(t, err)
	}
	assert.Len(t, filesUnder(t, l.Dir()), 2)
}

func TestLocalPutOfAHeldHashWritesNothing(t *testing.T) {
	l := openLocal(t)
	ctx := context.Background()
	text := "stored once\n"
	sum := sumOf(text)
	require.NoError(t, l.Put(ctx, sum, int64(len(text)), bytes.NewBufferString(text)))
	before := filesUnder(t, l.Dir())
	// The blob's time stands an hour back: the Put that follows must move it.
	old := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(l.Dir(), sum[:2], sum[2:4], sum), old, old))

	r := &errReader{}
	require.NoError(t, l.Put(ctx, sum, 1<<10, r))
	assert.Zero(t, r.reads, "a held hash reads none of the stream")
	assert.Equal(t, before, filesUnder(t, l.Dir()))
	rc, err := l.Open(ctx, sum)
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, text, string(got))
	at, err := l.ModTime(ctx, sum)
	require.NoError(t, err)
	assert.True(t, at.After(old), "a Put of a hash the store holds moves the blob's time, and nothing else")
}

func TestLocalListsItsBlobs(t *testing.T) {
	l := openLocal(t)
	ctx := context.Background()
	texts := []string{"the first file's bytes\n", "the second one's, longer than the first\n", "the third\n"}
	for _, text := range texts {
		require.NoError(t, l.Put(ctx, sumOf(text), int64(len(text)), bytes.NewBufferString(text)))
	}
	// What is not a blob of the store's own: a temporary file a cut write leaves beside the blobs, and a
	// directory of another name.
	first := sumOf(texts[0])
	require.NoError(t, os.WriteFile(filepath.Join(l.Dir(), first[:2], first[2:4], ".put-123"), []byte("half"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(l.Dir(), "zz"), 0o700))
	want := make([]Blob, 0, len(texts))
	for _, text := range texts {
		sum := sumOf(text)
		at, err := l.ModTime(ctx, sum)
		require.NoError(t, err)
		want = append(want, Blob{SHA256: sum, Size: int64(len(text)), ModTime: at})
	}
	slices.SortFunc(want, func(a, b Blob) int { return strings.Compare(a.SHA256, b.SHA256) })

	var got []Blob
	require.NoError(t, l.List(ctx, func(b Blob) error { got = append(got, b); return nil }))
	assert.Equal(t, want, got, "every blob once, in the order of the names, and nothing else")

	stopped := errors.New("enough")
	n := 0
	require.ErrorIs(t, l.List(ctx, func(Blob) error {
		n++
		if n == 2 {
			return stopped
		}
		return nil
	}), stopped, "a visit that answers an error ends the list with it")

	_, err := l.ModTime(ctx, sumOf("never stored"))
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = l.ModTime(ctx, "short")
	assert.ErrorIs(t, err, store.ErrBlobInvalid)
}

func TestLocalPutRefusedWhole(t *testing.T) {
	text := "some bytes to store\n"
	sum := sumOf(text)
	cases := []struct {
		name  string
		sum   string
		size  int64
		give  io.Reader
		check func(t *testing.T, err error)
	}{
		{name: "a hash of another form", sum: "ABC", size: 4, give: bytes.NewBufferString(text),
			check: assertBlobInvalid},
		{name: "an upper-case hash", sum: string(bytes.ToUpper([]byte(sum[:4]))) + sum[4:], size: 4, give: bytes.NewBufferString(text),
			check: assertBlobInvalid},
		{name: "a negative size", sum: sum, size: -1, give: bytes.NewBufferString(text), check: assertBlobInvalid},
		{name: "a size over the bound, before a byte", sum: sum, size: 2 << 20, give: &errReader{},
			check: func(_ *testing.T, err error) {
				var over *store.BlobTooLargeError
				require.ErrorAs(t, err, &over)
				assert.Equal(t, int64(2<<20), over.Size)
				assert.Equal(t, int64(1<<20), over.Max)
			}},
		{name: "bytes not their hash", sum: sumOf("other bytes"), size: int64(len(text)), give: bytes.NewBufferString(text),
			check: assertBlobHash},
		{name: "a stream that ends before its size", sum: sum, size: int64(len(text)) + 1, give: bytes.NewBufferString(text),
			check: assertBlobHash},
		{name: "a stream that gives more than its size", sum: sum, size: int64(len(text)) - 1, give: bytes.NewBufferString(text),
			check: assertBlobHash},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := openLocal(t)
			err := l.Put(context.Background(), c.sum, c.size, c.give)
			require.Error(t, err)
			c.check(t, err)
			assert.Empty(t, filesUnder(t, l.Dir()), "nothing of a refused write stays — no blob, no temporary file")
			if _, err := l.Stat(context.Background(), sum); c.sum == sum {
				assert.ErrorIs(t, err, store.ErrNotFound)
			}
		})
	}
}

func assertBlobInvalid(t *testing.T, err error) {
	t.Helper()
	assert.ErrorIs(t, err, store.ErrBlobInvalid)
	assert.NotErrorIs(t, err, store.ErrBlobHash)
}

func assertBlobHash(t *testing.T, err error) {
	t.Helper()
	assert.ErrorIs(t, err, store.ErrBlobHash)
}

func TestLocalUnknownAndMalformed(t *testing.T) {
	l := openLocal(t)
	ctx := context.Background()
	unknown := sumOf("never stored")
	_, err := l.Stat(ctx, unknown)
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = l.Open(ctx, unknown)
	assert.ErrorIs(t, err, store.ErrNotFound)
	assert.ErrorIs(t, l.Delete(ctx, unknown), store.ErrNotFound)
	for _, bad := range []string{"", "abc", string(bytes.ToUpper([]byte(unknown[:4]))) + unknown[4:]} {
		_, err = l.Stat(ctx, bad)
		assert.ErrorIs(t, err, store.ErrBlobInvalid)
		_, err = l.Open(ctx, bad)
		assert.ErrorIs(t, err, store.ErrBlobInvalid)
		assert.ErrorIs(t, l.Delete(ctx, bad), store.ErrBlobInvalid)
	}
	assert.NoError(t, l.Put(ctx, sumOf("x"), 1, bytes.NewBufferString("x")))
	require.NoError(t, l.Delete(ctx, sumOf("x")))
	_, err = l.Stat(ctx, sumOf("x"))
	assert.ErrorIs(t, err, store.ErrNotFound)
	assert.Empty(t, filesUnder(t, l.Dir()))
}

func TestNewLocal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	l, err := NewLocal(dir, 0)
	require.NoError(t, err)
	defer l.Close()
	assert.Equal(t, dir, l.Dir())
	assert.Equal(t, int64(defaultMax), l.Max(), "zero is the default bound")

	_, err = NewLocal("", 1)
	assert.ErrorIs(t, err, errNotDir)
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))
	_, err = NewLocal(file, 1)
	assert.ErrorIs(t, err, errNotDir)
}

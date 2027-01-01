package service

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/filestore/filestoretest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// putAsset uploads a file as an asset as a write-scoped token would, with its length declared.
func putAsset(ctx context.Context, f serviceFixture, name, mediaType, title string, content []byte, r *countingReader) (*Asset, error) {
	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	return f.svc.PutAsset(ctx, tok, f.slug, name, title, mediaType, int64(len(content)), r)
}

// assetFixture is the fixture with a bundle made and the file store set to a directory of the test's own.
func assetFixture(t *testing.T) (serviceFixture, context.Context, *store.Bundle, string) {
	t.Helper()
	f := newServiceFixture(t)
	_, err := f.svc.CreateBundle(t.Context(), "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	ctx := t.Context()
	b, err := f.svc.bundle(ctx, f.slug)
	require.NoError(t, err)
	dir := t.TempDir()
	f.svc.SetFileDir(dir)
	return f, ctx, b, dir
}

// An upload with no file store set is refused by name before a byte is read, and nothing is written.
func TestAnAssetIsRefusedByNameWithNoStore(t *testing.T) {
	f := newServiceFixture(t)
	_, err := f.svc.CreateBundle(t.Context(), "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	ctx := t.Context()
	b, err := f.svc.bundle(ctx, f.slug)
	require.NoError(t, err)
	_ = b

	counting := &countingReader{r: bytes.NewReader([]byte("a note"))}
	_, err = putAsset(ctx, f, "note.txt", "text/plain", "", []byte("a note"), counting)
	assert.ErrorIs(t, err, filestore.ErrNoStore)
	assert.ErrorIs(t, err, errAssetStore)
	assert.Zero(t, counting.reads, "not a byte was read")
	_, err = f.repo.GetConceptOf(ctx, b, "note")
	assert.ErrorIs(t, err, store.ErrNotFound)
}

// A file uploaded as an asset is stored by its content: the bytes in the file store under their hash, the text
// the concept's of the type Asset with the file's facts in its frontmatter, the chunks the text's, and the
// asset's row beside the concept — its state read. The same file again is no change. A stream over the bound is
// refused whole and nothing stays in the store.
func TestAnAssetIsStoredByItsContent(t *testing.T) {
	f, ctx, b, dir := assetFixture(t)
	content := []byte("# Deploy flow\n\nEverything deploys from the repo root.\n")

	a, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", content, &countingReader{r: bytes.NewReader(content)})
	require.NoError(t, err)
	assert.Equal(t, "docs/deploy", a.Path)
	assert.Equal(t, 1, a.Version)
	assert.Equal(t, 1, a.Chunks)
	assert.Equal(t, store.AssetRead, a.Asset.State)
	assert.Equal(t, sumOf(content), a.Asset.SHA256)
	assert.Equal(t, int64(len(content)), a.Asset.Size)
	assert.Equal(t, store.AssetUpload, a.Asset.Kind)

	// The bytes are in the store, under their hash, and nowhere else: the database holds no blob of them.
	fs, err := filestore.NewLocal(dir, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = fs.Close() })
	size, err := fs.Stat(ctx, sumOf(content))
	require.NoError(t, err)
	assert.Equal(t, int64(len(content)), size)
	n, err := f.repo.CountBlobs(ctx)
	require.NoError(t, err)
	assert.Equal(t, store.BlobSizes{}, n)

	// The concept is a concept of the type Asset, with the file's facts in its frontmatter and its text as the
	// body; memory_get reads it as any concept's.
	c, err := f.repo.GetConceptOf(ctx, b, "docs/deploy")
	require.NoError(t, err)
	assert.Equal(t, okf.AssetType, c.Type)
	assert.Contains(t, string(c.Frontmatter), okf.AssetSHAKey)
	assert.Contains(t, string(c.Frontmatter), sumOf(content))
	assert.Contains(t, c.Body, "Everything deploys")

	// The same file again: no change, the same version, and the row as it was.
	again, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", content, &countingReader{r: bytes.NewReader(content)})
	require.NoError(t, err)
	assert.Equal(t, 1, again.Version)
	assert.Equal(t, a.Asset.ID, again.Asset.ID)

	// Over the bound by what the stream declares: refused before a byte, and nothing in the store.
	over := &countingReader{r: bytes.NewReader([]byte("x"))}
	_, err = putAsset(ctx, f, "big.bin", "application/octet-stream", "", bytes.Repeat([]byte("x"), int(f.svc.FileMaxBytes())+1), over)
	var tooLarge *store.BlobTooLargeError
	require.ErrorAs(t, err, &tooLarge)
	assert.Zero(t, over.reads, "not a byte was read")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "one hash is in the store, and the refused file is not")

	// A stream not what its length declared: refused whole, nothing in the store.
	_, err = putAsset(ctx, f, "short.txt", "text/plain", "", []byte("a longer note"), &countingReader{r: bytes.NewReader([]byte("short"))})
	assert.ErrorIs(t, err, store.ErrBlobHash)
	_, err = f.repo.GetAsset(ctx, b, "short")
	assert.ErrorIs(t, err, store.ErrNotFound, "no half an asset")
	entries, err = os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

// A picture and a PDF with no reader are stored with their facts alone, their state read. A picture's chunk
// is one, of an empty text — its reader is the one that named its type from the bytes — and no vector is
// asked of it in the upload: a multimodal model's, not a text model's. A PDF with no reader set is stored as
// written with no text, as a Document's is, and no chunk is made of nothing.
func TestAnAssetPictureAndPDF(t *testing.T) {
	for _, tc := range []struct {
		name   string
		file   string
		mime   string
		chunks int
		reader string
	}{
		{name: "a picture", file: "blue-4x2.jpg", mime: "image/jpeg", chunks: 1, reader: "image"},
		{name: "a PDF with no reader", file: "blank.pdf", mime: "application/pdf", reader: pdfNoReaderNote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, ctx, b, _ := assetFixture(t)
			content, err := os.ReadFile(filepath.Join("..", "filetext", "testdata", tc.file))
			require.NoError(t, err)
			a, err := putAsset(ctx, f, tc.file, tc.mime, "", content, &countingReader{r: bytes.NewReader(content)})
			require.NoError(t, err)
			assert.Equal(t, store.AssetRead, a.Asset.State)
			assert.Zero(t, a.Text.Characters, "no text was read")
			assert.Equal(t, tc.chunks, a.Chunks)
			assert.Equal(t, sumOf(content), a.Asset.SHA256)
			assert.Equal(t, tc.reader, a.Text.Reader)
			c, err := f.repo.GetConceptOf(ctx, b, a.Path)
			require.NoError(t, err)
			assert.Equal(t, okf.AssetType, c.Type)
			assert.Empty(t, strings.TrimSpace(c.Body), "the body is empty: the facts alone are stored")
		})
	}
}

// An upload over the S3 store: the bytes are the object under their hash in the bucket — one object, and no
// blob in the database — and the concept's frontmatter names the same hash. The same file again puts
// nothing: the bucket is asked for its hash and not written. A stream not what its length declared is
// refused whole, and a stream over the bound before a byte; in both the bucket keeps what it kept.
func TestAnAssetIsStoredInABucket(t *testing.T) {
	f := newServiceFixture(t)
	_, err := f.svc.CreateBundle(t.Context(), "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	ctx := t.Context()
	b, err := f.svc.bundle(ctx, f.slug)
	require.NoError(t, err)
	bucket := filestoretest.NewS3(t)
	f.svc.SetFileStore(bucket.Store(t))

	content := []byte("# Deploy flow\n\nEverything deploys from the repo root.\n")
	a, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", content, &countingReader{r: bytes.NewReader(content)})
	require.NoError(t, err)
	assert.Equal(t, sumOf(content), a.Asset.SHA256)
	got, ok := bucket.Object(sumOf(content))
	require.True(t, ok, "the bytes are the object under their hash")
	assert.Equal(t, content, got)
	assert.Equal(t, 1, bucket.Objects())
	n, err := f.repo.CountBlobs(ctx)
	require.NoError(t, err)
	assert.Equal(t, store.BlobSizes{}, n, "the database holds no blob of them")
	c, err := f.repo.GetConceptOf(ctx, b, "docs/deploy")
	require.NoError(t, err)
	assert.Equal(t, okf.AssetType, c.Type)
	assert.Contains(t, string(c.Frontmatter), sumOf(content))

	// The same file again: no change, and the bucket is asked for its hash and the object copied onto itself —
	// its time moves, as for any Put of a hash the store holds —, and no PUT is made.
	calls, copies := bucket.Calls(), bucket.Copies()
	again, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", content, &countingReader{r: bytes.NewReader(content)})
	require.NoError(t, err)
	assert.Equal(t, 1, again.Version)
	assert.Equal(t, calls+2, bucket.Calls(), "a HEAD and a COPY, and no PUT")
	assert.Equal(t, copies+1, bucket.Copies(), "the object's time moved")

	// A stream not what its length declared: refused whole, no half an asset and no object.
	_, err = putAsset(ctx, f, "short.txt", "text/plain", "", []byte("a longer note"), &countingReader{r: bytes.NewReader([]byte("short"))})
	assert.ErrorIs(t, err, store.ErrBlobHash)
	_, err = f.repo.GetAsset(ctx, b, "short")
	assert.ErrorIs(t, err, store.ErrNotFound)
	assert.Equal(t, 1, bucket.Objects())

	// Over the bound by what the stream declares: refused before a byte.
	over := &countingReader{r: bytes.NewReader([]byte("x"))}
	_, err = putAsset(ctx, f, "big.bin", "application/octet-stream", "", bytes.Repeat([]byte("x"), int(f.svc.FileMaxBytes())+1), over)
	var tooLarge *store.BlobTooLargeError
	require.ErrorAs(t, err, &tooLarge)
	assert.Zero(t, over.reads, "not a byte was read")
	assert.Equal(t, 1, bucket.Objects(), "the bucket keeps what it kept")
}

package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// sumOf is a file's name in blobs: its SHA-256 as 64 lower-case hex characters.
func sumOf(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// countingReader counts how many times a byte of it was asked for.
type countingReader struct {
	r     io.Reader
	reads int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.reads++
	return c.r.Read(p)
}

// putFile stores a file through the door as a write-scoped token would, with its length declared.
func putFile(f serviceFixture, name, mediaType, title string, content []byte, r io.Reader) (*File, error) {
	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	return f.svc.PutFile(context.Background(), tok, f.slug, name, title, mediaType, int64(len(content)), r)
}

// A file is stored as written and its text becomes a Document in the same request: the blob is found by its
// hash, the frontmatter carries the hash and the reader, the chunks are the text's. The same source again is
// no change.
func TestAFileIsStoredWithItsText(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	content := []byte("# Deploy flow\n\nEverything deploys from the repo root.\n\n## Steps\n\n- step one\n- step two\n")

	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	file, err := putFile(f, "docs/deploy.txt", "text/plain; charset=utf-8", "The deploy flow", content, bytes.NewReader(content))
	require.NoError(t, err)
	assert.Equal(t, "docs/deploy", file.Path)
	assert.Equal(t, 1, file.Version)
	assert.Equal(t, sumOf(content), file.SHA256)
	assert.EqualValues(t, len(content), file.Bytes)
	assert.Equal(t, "txt", file.Text.Reader)
	assert.Equal(t, utf8.RuneCount(content), file.Text.Characters)

	// The blob, by its hash, as it was written.
	meta, rc, err := f.svc.GetFile(ctx, tok, f.slug, file.SHA256)
	require.NoError(t, err)
	back, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, "text/plain", meta.MediaType)
	assert.True(t, bytes.Equal(content, back), "the bytes as they were written")

	// The concept: a Document with the source's hash and its reader.
	v, err := f.svc.GetConcept(ctx, tok, f.slug, file.Path)
	require.NoError(t, err)
	c, err := okf.ParseConcept(file.Path, "docs", []byte(v.Content))
	require.NoError(t, err)
	assert.Equal(t, okf.DocumentType, c.Type)
	assert.Equal(t, "The deploy flow", c.Title)
	assert.Equal(t, file.SHA256, c.Frontmatter[okf.SourceSHAKey])
	assert.Equal(t, "txt", c.Frontmatter[okf.SourceReaderKey])
	assert.Contains(t, c.Body, "Everything deploys from the repo root.")

	// The same source again: the same version — no change, never a second version.
	again, err := putFile(f, "docs/deploy.txt", "text/plain", "The deploy flow", content, bytes.NewReader(content))
	require.NoError(t, err)
	assert.Equal(t, 1, again.Version, "the same file is no change")
	assert.Equal(t, file.SHA256, again.SHA256)
}

// A stream that ends before the length its client declared is refused whole: no blob, no concept. A read-scoped
// token is refused before a byte is read.
func TestAFileRefusedStoresNothing(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)

	_, err = putFile(f, "short.txt", "text/plain", "", bytes.Repeat([]byte("x"), 100), strings.NewReader("short"))
	require.ErrorIs(t, err, store.ErrBlobHash)
	n, err := f.repo.CountBlobs(ctx)
	require.NoError(t, err)
	assert.Equal(t, store.BlobSizes{}, n, "no blob")

	tok := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	counting := &countingReader{r: bytes.NewReader([]byte("a note"))}
	_, err = f.svc.PutFile(ctx, tok, f.slug, "note.txt", "", "text/plain", 6, counting)
	assert.ErrorIs(t, err, ErrForbidden)
	assert.Zero(t, counting.reads, "not a byte was read")
}

// A bundle without a Document is exported and imported as it was before the door: the export of the bundle an
// export was imported into is the first export, byte for byte.
func TestABundleWithoutADocumentExportsAndImportsByteForByte(t *testing.T) {
	svc, _ := newService(t, nil)
	src, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", src, "smoke", false, false)
	require.NoError(t, err)
	first := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "smoke", first, false)
	require.NoError(t, err)
	was := treeOf(t, first)
	require.NotEmpty(t, was)

	again := writeFiles(t, nil)
	for rel, data := range was {
		if data == nil {
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(again, rel)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(again, rel), data, 0o600))
	}
	_, err = svc.ImportBundle(t.Context(), "import", again, "copy", false, false)
	require.NoError(t, err)
	second := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "copy", second, false)
	require.NoError(t, err)
	assert.Equal(t, was, treeOf(t, second), "the export of the bundle without a Document, byte for byte")
}

// The Document a stored file became lints clean in the store, as the file lints clean on disk: no error, no warning.
func TestLintBundleIsCleanOnAStoredDocument(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	content := []byte("# Deploy flow\n\nEverything deploys from the repo root.\n")
	_, err = putFile(f, "docs/deploy.txt", "text/plain; charset=utf-8", "The deploy flow", content, bytes.NewReader(content))
	require.NoError(t, err)

	rep, err := f.svc.LintBundle(ctx, token(t, f.svc, store.ScopeRead), f.slug, okf.LintOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, rep.Files)
	assert.Zero(t, rep.Errors, "%v", keysOf(rep))
	assert.Zero(t, rep.Warnings, "%v", keysOf(rep))
}

// A file over a task another token's lease holds is refused as every write of the concept is: the lease is named,
// the task stands and no blob stays.
func TestAFileOverAClaimedTaskIsRefused(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	holder := token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	_, err = f.svc.TaskCreate(ctx, holder, f.slug, TaskInput{Title: "made"})
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(ctx, holder, f.slug, "tasks/made", "")
	require.NoError(t, err)
	before := f.get(t, "tasks/made")

	rival := token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	_, err = f.svc.PutFile(ctx, rival, f.slug, "tasks/made.txt", "", "text/plain", 6, strings.NewReader("a note"))
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	after := f.get(t, "tasks/made")
	assert.Equal(t, before.Version, after.Version, "the task stands")
	assert.Equal(t, okf.TaskInProgress, after.Status)
	n, err := f.repo.CountBlobs(ctx)
	require.NoError(t, err)
	assert.Equal(t, store.BlobSizes{}, n, "no blob")
}

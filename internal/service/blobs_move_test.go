package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// filesOf is an exported directory's files by their relative path, with their bytes.
func filesOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(raw)
		return nil
	}))
	return out
}

// A base's export is the same before its blobs' bytes move to the file store and after it. The pass moves the
// source's blob; the export read from the file store names the same files with the same bytes as the export read
// from the column — a Document's source byte for byte, and its sum apart from nothing.
func TestAnExportIsTheSameBeforeAndAfterTheBlobsMove(t *testing.T) {
	svc, repo := newService(t, nil)
	b, err := repo.UpsertBundle(t.Context(), "files", "files", "", "1", nil)
	require.NoError(t, err)
	content := bytes.Repeat([]byte("a Document's source, as it was written\n"), 3000)
	sum := sha256.Sum256(content)
	hexSum := hex.EncodeToString(sum[:])
	_, err = repo.PutBlob(t.Context(), b, hexSum, int64(len(content)), "text/plain", bytes.NewReader(content), nil)
	require.NoError(t, err)
	doc := &store.Concept{BundleID: b.ID, Path: "docs/spec", Type: "Document", Status: "stable",
		Content: "---\ntype: Document\n" + okf.SourceSHAKey + ": " + hexSum + "\n---\nthe text\n", ContentHash: "hash-spec"}
	_, err = repo.UpsertConceptIn(t.Context(), doc, b, "editor", store.WriteOptions{})
	require.NoError(t, err)

	before, after := t.TempDir(), t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "files", before, false)
	require.NoError(t, err)
	require.Contains(t, filesOf(t, before), SourceName(hexSum), "the export carries the source")

	local, err := filestore.NewLocal(t.TempDir(), 0)
	require.NoError(t, err)
	repo.(store.Files).SetFileStore(local)
	moved, err := svc.MoveBlobsPass(t.Context(), 16)
	require.NoError(t, err)
	assert.Equal(t, BlobMoveResult{Moved: 1, Complete: true}, moved)

	_, err = svc.ExportBundle(t.Context(), "files", after, false)
	require.NoError(t, err)
	got := filesOf(t, after)
	assert.Equal(t, filesOf(t, before), got, "the same files, the same bytes")
	assert.Equal(t, string(content), got[SourceName(hexSum)], "the source's bytes")

	st, err := svc.Stats(t.Context())
	require.NoError(t, err)
	assert.Zero(t, st.BlobsWaiting, "nothing waits after the pass")
}

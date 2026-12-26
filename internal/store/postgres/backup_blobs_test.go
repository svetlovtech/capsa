package postgres

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// backupWithFiles writes the archive of one database with the installation's file store, where the moved blobs'
// bytes stand, and answers the path, the manifest and the error.
func backupWithFiles(t *testing.T, src Source, files store.BlobFileStore) (string, Manifest, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "capsa.bak")
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	m, err := BackupWith(t.Context(), file, about, []Source{src}, files)
	return path, m, err
}

// The bound of the step. A blob the file store holds is carried in the archive's part, and a restore writes the
// part into the file store before the rows: read from the restored base, both blobs answer the bytes they were
// written with — the one from the file store, the one from the column.
func TestABackupCarriesTheBlobsTheFileStoreHolds(t *testing.T) {
	p, _, s, _ := seeded(t)
	b := baseOf(t, s, "files")
	inColumn := blobBytes(1<<20 + 1)
	inStore := blobBytes(1<<20 + 37)
	putBlob(t, s, b, inColumn, "application/octet-stream", nil)
	fs := localStore(t)
	s.SetFileStore(fs)
	putBlob(t, s, b, inStore, "application/octet-stream", nil)
	s.SetFileStore(nil)

	_, _, err := backupWithFiles(t, home(p), nil)
	require.Error(t, err, "a blob stands moved and no file store is set: the backup stops")
	assert.Contains(t, err.Error(), "none is set")

	path, m, err := backupWithFiles(t, home(p), fs)
	require.NoError(t, err)
	require.NotNil(t, m.Blobs, "the manifest names the part")
	assert.Equal(t, []BlobFile{{SHA256: sumOf(inStore), Size: int64(len(inStore))}}, m.Blobs.Files, "and the column's blob is not in it")

	target := emptyWithExtensions(t)
	into := localStore(t)
	restored, err := restoreOfOpt(t, path, RestoreOptions{FileStore: into}, home(target))
	require.NoError(t, err)
	assert.Equal(t, m.Blobs, restored.Blobs)

	rs, err := NewDim(t.Context(), target.DB(t), uint(about.Width))
	require.NoError(t, err)
	defer func() { _ = rs.Close() }()
	rs.SetFileStore(into)
	var id string
	require.NoError(t, target.DB(t).QueryRowContext(t.Context(), `SELECT id FROM bundles WHERE slug = $1`, "files").Scan(&id))
	rb := &store.Bundle{ID: id}
	_, got := getBlob(t, rs, rb, sumOf(inStore))
	assert.Equal(t, inStore, got, "from the file store the restore wrote")
	_, got = getBlob(t, rs, rb, sumOf(inColumn))
	assert.Equal(t, inColumn, got, "from the column, as before")
	size, err := into.Stat(t.Context(), sumOf(inStore))
	require.NoError(t, err)
	assert.Equal(t, int64(len(inStore)), size)
}

// A blob the file store lacks stops the backup before a byte is written: the archive would restore a base
// without its file.
func TestABackupStopsWhereTheFileStoreLacksABlob(t *testing.T) {
	p, _, s, _ := seeded(t)
	b := baseOf(t, s, "files")
	fs := localStore(t)
	s.SetFileStore(fs)
	content := blobBytes(1<<20 + 37)
	sum := sumOf(content)
	putBlob(t, s, b, content, "application/octet-stream", nil)
	require.NoError(t, fs.Delete(t.Context(), sum))

	_, m, err := backupWithFiles(t, home(p), fs)
	require.Error(t, err)
	assert.Contains(t, err.Error(), sum)
	assert.Nil(t, m.Blobs)
}

// A restore of an archive with a part writes nothing where no file store is set: the rows would promise files
// nobody holds. With a store the same archive loads.
func TestARestoreOfAPartNeedsAFileStore(t *testing.T) {
	p, _, s, _ := seeded(t)
	b := baseOf(t, s, "files")
	fs := localStore(t)
	s.SetFileStore(fs)
	content := blobBytes(1<<20 + 37)
	putBlob(t, s, b, content, "application/octet-stream", nil)
	path, _, err := backupWithFiles(t, home(p), fs)
	require.NoError(t, err)

	target := emptyWithExtensions(t)
	_, err = restoreOfOpt(t, path, RestoreOptions{}, home(target))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no file store")
	untouched(t, home(target))

	_, err = restoreOfOpt(t, path, RestoreOptions{FileStore: localStore(t)}, home(target))
	require.NoError(t, err)
}

// An archive with a part is damaged to a byte changed in the part: the digest covers it.
func TestAPartChangedIsDamaged(t *testing.T) {
	p, _, s, _ := seeded(t)
	b := baseOf(t, s, "files")
	fs := localStore(t)
	s.SetFileStore(fs)
	putBlob(t, s, b, blobBytes(1<<10), "application/octet-stream", nil)
	path, m, err := backupWithFiles(t, home(p), fs)
	require.NoError(t, err)

	file, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	a, err := ReadArchive(file)
	require.NoError(t, err)
	changed := rewrite(t, path, func(raw []byte) []byte {
		raw[len(raw)-1] ^= 0xff
		return raw
	})
	_, err = ReadArchive(mustOpen(t, changed))
	require.ErrorIs(t, err, ErrDamaged)
	_ = a
	_ = m
}

package postgres

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/store"
)

// localStore is a file store of the test's own: a directory made for it, under no bound of its own.
func localStore(t *testing.T) *filestore.Local {
	t.Helper()
	fs, err := filestore.NewLocal(t.TempDir(), 0)
	require.NoError(t, err)
	return fs
}

// columnIsEmpty asks whether a blob's row carries its bytes in the column: false while it does.
func columnIsEmpty(t *testing.T, s *Store, bundleID, sum string) bool {
	t.Helper()
	var empty bool
	require.NoError(t, s.db.QueryRowContext(t.Context(), `SELECT content IS NULL FROM blobs WHERE bundle_id = $1 AND sha256 = $2`, bundleID, sum).Scan(&empty))
	return empty
}

// A blob written with a file store set stands in the store by its sum, and its row carries no byte: a read answers
// the same bytes; its write carries its audit row, as a blob's in the column does; and the same bytes again answer
// the row that stands, read nothing of the stream and write no row.
func TestABlobWrittenWithAFileStoreStandsThere(t *testing.T) {
	s, _ := opened(t)
	fs := localStore(t)
	s.SetFileStore(fs)
	b := baseOf(t, s, "files")
	content := blobBytes(1<<20 + 37)
	sum := sumOf(content)
	audit := &store.AuditRow{Actor: "cli:test", Action: blobPut}

	m := putBlob(t, s, b, content, "application/octet-stream", audit)
	assert.Equal(t, int64(len(content)), m.Size)
	assert.True(t, columnIsEmpty(t, s, b.ID, sum), "the column is NULL")
	assert.Equal(t, 1, rowsOfAction(t, s, blobPut), "the blob's row is in the audit log")
	size, err := fs.Stat(t.Context(), sum)
	require.NoError(t, err)
	assert.Equal(t, int64(len(content)), size, "the file is the store's, by the sum")
	_, got := getBlob(t, s, b, sum)
	assert.Equal(t, content, got)

	again, err := s.PutBlob(t.Context(), b, sum, int64(len(content)), "application/octet-stream", refusingReader{}, audit)
	require.NoError(t, err)
	assert.Equal(t, m, again)
	assert.Equal(t, 1, rowsOfAction(t, s, blobPut), "the same bytes again write no row")
}

// A row that carries its bytes in the column — a base not yet moved, or one written where no store is set — is
// read from the column with a store set: the same bytes from either place.
func TestABlobInTheColumnIsReadFromTheColumnWithAStoreSet(t *testing.T) {
	s, _ := opened(t)
	b := baseOf(t, s, "files")
	content := blobBytes(1<<20 + 37)
	sum := sumOf(content)
	putBlob(t, s, b, content, "application/octet-stream", nil)
	s.SetFileStore(localStore(t))
	_, got := getBlob(t, s, b, sum)
	assert.Equal(t, content, got)
}

// A row whose bytes stand in the file store answers an error, never a quiet end, where no store is set or the
// store lacks the file: the row promises the bytes.
func TestAMovedBlobIsAnErrorWhereItsFileIsNot(t *testing.T) {
	s, _ := opened(t)
	b := baseOf(t, s, "files")
	content := blobBytes(1<<20 + 37)
	sum := sumOf(content)
	s.SetFileStore(localStore(t))
	putBlob(t, s, b, content, "application/octet-stream", nil)

	s.SetFileStore(nil)
	_, rc, err := s.GetBlob(t.Context(), b, sum)
	require.ErrorIs(t, err, errBlobNoFile)
	assert.Nil(t, rc)

	// Another store, an empty one: the file is lacking.
	s.SetFileStore(localStore(t))
	_, rc, err = s.GetBlob(t.Context(), b, sum)
	require.ErrorIs(t, err, store.ErrNotFound)
	assert.Nil(t, rc)
}

// A file the store refuses whole refuses the write, and no row stays of it: one over the store's bound, and one
// whose bytes are not what their hash names.
func TestAFileTheStoreRefusesLeavesNoRow(t *testing.T) {
	s, _ := opened(t)
	fs, err := filestore.NewLocal(t.TempDir(), 1<<10)
	require.NoError(t, err)
	s.SetFileStore(fs)
	b := baseOf(t, s, "files")
	content := blobBytes(1<<20 + 37)

	_, err = s.PutBlob(t.Context(), b, sumOf(content), int64(len(content)), "application/octet-stream", bytes.NewReader(content), nil)
	require.ErrorIs(t, err, store.ErrBlobTooLarge)
	_, err = s.BlobMeta(t.Context(), b, sumOf(content))
	assert.ErrorIs(t, err, store.ErrNotFound)

	// Under a store of no bound of its own: a stream whose bytes are not what their hash names.
	s.SetFileStore(localStore(t))
	other := sumOf(blobBytes(len(content) + 1))
	_, err = s.PutBlob(t.Context(), b, other, int64(len(content)), "application/octet-stream", bytes.NewReader(content), nil)
	require.ErrorIs(t, err, store.ErrBlobHash)
	_, err = s.BlobMeta(t.Context(), b, other)
	assert.ErrorIs(t, err, store.ErrNotFound)
}

// A concept its options refuse takes the row back with it under a file store too: the file stays in the store —
// an orphan nothing prunes — and no row and no audit row of either stands.
func TestARefusedConceptLeavesNoBlobRowUnderAFileStore(t *testing.T) {
	s, _ := opened(t)
	fs := localStore(t)
	s.SetFileStore(fs)
	b := baseOf(t, s, "files")
	content := blobBytes(1<<20 + 37)
	sum := sumOf(content)
	doc := &store.Concept{BundleID: b.ID, Path: "spec.md", Type: "Note", Status: "stable", Content: "a document's text", ContentHash: sum + "spec.md"}
	w := store.ConceptWrite{Concept: doc, Options: store.WriteOptions{ExpectedVersion: 7}}
	_, _, err := s.PutBlobConcept(t.Context(), b, sum, int64(len(content)), "text/markdown", bytes.NewReader(content),
		&store.AuditRow{Actor: "cli:test", Action: blobPut}, w, "cli:test")
	require.ErrorIs(t, err, store.ErrVersionConflict)
	_, err = s.BlobMeta(t.Context(), b, sum)
	assert.ErrorIs(t, err, store.ErrNotFound)
	assert.Zero(t, rowsOfAction(t, s, blobPut), "no audit row of the blob stands")
	_, err = fs.Stat(t.Context(), sum)
	require.NoError(t, err, "the file stands in the store, an orphan")
}

// A file and its concept land together under a file store with their two rows — blob.put and concept.put — as they
// do in the column; and the same bytes again under another path write the concept's row alone: the blob that stands
// is not this write's.
func TestAFileAndItsConceptLandTogetherUnderAFileStore(t *testing.T) {
	s, _ := opened(t)
	s.SetFileStore(localStore(t))
	b := baseOf(t, s, "files")
	content := blobBytes(1<<10 + 5)
	sum := sumOf(content)
	blobAudit := &store.AuditRow{Actor: "api:agent", Action: blobPut}
	conceptAudit := &store.AuditRow{Actor: "api:agent", Action: store.ActionConceptPut}
	doc := func(path string) store.ConceptWrite {
		return store.ConceptWrite{Concept: &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable",
			Content: "a document's text", ContentHash: sum + path}, Options: store.WriteOptions{Audit: conceptAudit}}
	}

	_, write, err := s.PutBlobConcept(t.Context(), b, sum, int64(len(content)), "text/plain", bytes.NewReader(content), blobAudit, doc("spec.md"), "api:agent")
	require.NoError(t, err)
	assert.Equal(t, 1, write.Version)
	assert.True(t, columnIsEmpty(t, s, b.ID, sum), "the column is NULL")
	assert.Equal(t, 1, rowsOfAction(t, s, blobPut), "the blob's row")
	assert.Equal(t, 1, rowsOfAction(t, s, store.ActionConceptPut), "the concept's row")

	_, write, err = s.PutBlobConcept(t.Context(), b, sum, int64(len(content)), "text/plain", refusingReader{}, blobAudit, doc("guide.md"), "api:agent")
	require.NoError(t, err)
	assert.Equal(t, 1, write.Version)
	assert.Equal(t, 1, rowsOfAction(t, s, blobPut), "a blob that stands writes no row again")
	assert.Equal(t, 2, rowsOfAction(t, s, store.ActionConceptPut), "and the concept is written")
}

// rowsOf is how many rows of the audit log carry an action.
func rowsOfAction(t *testing.T, s *Store, action string) int {
	t.Helper()
	var n int
	require.NoError(t, s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_log WHERE action = $1`, action).Scan(&n))
	return n
}

// The pass moves what stands, a page behind a cursor: a row carrying its bytes in the column is read, put to the
// file store by its sum and emptied by one statement, and a read answers the same bytes; the last page counts what
// waits, and the pass writes ONE row at its end; a page over an end moves nothing and writes none.
func TestThePassMovesTheRowsThatCarryTheirBytes(t *testing.T) {
	s, _ := opened(t)
	b := baseOf(t, s, "files")
	a := blobBytes(1<<20 + 37)
	c := blobBytes(1<<20 + 63)
	putBlob(t, s, b, a, "text/plain", nil)
	putBlob(t, s, b, c, "text/plain", nil)
	fs := localStore(t)
	s.SetFileStore(fs)
	audit := &store.AuditRow{Actor: "cli:index", Action: blobMove}

	m, err := s.MoveBlobs(t.Context(), nil, 1, audit)
	require.NoError(t, err)
	assert.Equal(t, 1, m.Moved)
	assert.True(t, m.More)
	assert.Zero(t, m.Waiting, "a page that is not the last counts nothing")
	assert.Zero(t, rowsOfAction(t, s, blobMove), "the pass's row is at its end")
	assert.Equal(t, store.BlobCursor{BundleID: b.ID, SHA256: min(sumOf(a), sumOf(c))}, m.Last)
	assert.True(t, columnIsEmpty(t, s, b.ID, m.Last.SHA256), "the row of the page is emptied")

	m, err = s.MoveBlobs(t.Context(), &m.Last, 1, audit)
	require.NoError(t, err)
	assert.Equal(t, 1, m.Moved)
	assert.False(t, m.More)
	assert.Zero(t, m.Waiting)
	assert.True(t, m.Complete)
	assert.Equal(t, 1, rowsOfAction(t, s, blobMove), "the pass's one row")
	for _, content := range [][]byte{a, c} {
		_, got := getBlob(t, s, b, sumOf(content))
		assert.Equal(t, content, got)
		assert.True(t, columnIsEmpty(t, s, b.ID, sumOf(content)))
	}

	m, err = s.MoveBlobs(t.Context(), &m.Last, 1, audit)
	require.NoError(t, err)
	assert.Zero(t, m.Moved)
	assert.Zero(t, m.Waiting)
	assert.Equal(t, 1, rowsOfAction(t, s, blobMove), "a pass that moved nothing writes no row")
}

// A row the store refuses — its bytes are not what their sum names — stands as it was and is named: the pass
// goes past it, its row says complete false, and the rows after it are moved all the same.
func TestARowTheStoreRefusesStandsAndIsNamed(t *testing.T) {
	s, _ := opened(t)
	b := baseOf(t, s, "files")
	a := blobBytes(1<<20 + 37)
	c := blobBytes(1<<20 + 63)
	putBlob(t, s, b, a, "text/plain", nil)
	putBlob(t, s, b, c, "text/plain", nil)
	// The first row's bytes are made other than their sum names: the column keeps the check, so the size goes with them.
	first := min(sumOf(a), sumOf(c))
	_, err := s.db.ExecContext(t.Context(), `UPDATE blobs SET size = 1, content = '\x00' WHERE bundle_id = $1 AND sha256 = $2`, b.ID, first)
	require.NoError(t, err)
	s.SetFileStore(localStore(t))

	m, err := s.MoveBlobs(t.Context(), nil, 10, &store.AuditRow{Actor: "cli:index", Action: blobMove})
	require.NoError(t, err)
	assert.Equal(t, 1, m.Moved)
	assert.Equal(t, []store.BlobRef{{BundleID: b.ID, SHA256: first}}, m.Failed)
	assert.False(t, m.Complete)
	assert.Equal(t, 1, m.Waiting)
	assert.False(t, m.More)
	var carries bool
	require.NoError(t, s.db.QueryRowContext(t.Context(), `SELECT content IS NOT NULL FROM blobs WHERE bundle_id = $1 AND sha256 = $2`, b.ID, first).Scan(&carries))
	assert.True(t, carries, "the refused row stands as it was")
}

package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/store"
)

// blobBytes is a file of n bytes made by a rule, so a test's blob is the same at every run: a byte is the three
// bytes of its offset, one apart, with a constant — alike nowhere far from its neighbour.
func blobBytes(n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(i>>16) ^ byte(i>>8) ^ byte(i) ^ 0x5a
	}
	return out
}

// sumOf is a file's name in blobs: its SHA-256 as 64 lower-case hex characters.
func sumOf(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// baseOf stands a base in the store for a test's blobs.
func baseOf(t *testing.T, s *Store, slug string) *store.Bundle {
	t.Helper()
	b, err := s.UpsertBundle(t.Context(), slug, slug, "", "1", nil)
	require.NoError(t, err)
	return b
}

// putBlob stores content under its hash and answers its row.
func putBlob(t *testing.T, s *Store, b *store.Bundle, content []byte, mediaType string, audit *store.AuditRow) *store.BlobMeta {
	t.Helper()
	m, err := s.PutBlob(t.Context(), b, sumOf(content), int64(len(content)), mediaType, bytes.NewReader(content), audit)
	require.NoError(t, err)
	return m
}

// getBlob reads a blob to its end through the store and answers its row and its bytes.
func getBlob(t *testing.T, s *Store, b *store.Bundle, sum string) (m *store.BlobMeta, content []byte) {
	t.Helper()
	m, rc, err := s.GetBlob(t.Context(), b, sum)
	require.NoError(t, err)
	out, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	return m, out
}

// refusingReader fails the test when a byte of it is read.
type refusingReader struct{}

func (refusingReader) Read([]byte) (int, error) {
	return 0, errors.New("a stream that should not have been read was")
}

// A blob is stored as it was written and found again by its hash: through the store, as a stream; its row
// answers without its bytes; the same bytes again answer the row that stands, in the base alone; an audit row
// names it; and the column keeps the server's compression off.
func TestABlobIsStoredAsWrittenAndFoundAgain(t *testing.T) {
	s, db := opened(t)
	b := baseOf(t, s, "files")
	content := blobBytes(1<<20 + 37)
	sum := sumOf(content)

	m := putBlob(t, s, b, content, "application/octet-stream", &store.AuditRow{Actor: "cli:test", Action: blobPut})
	assert.Equal(t, sum, m.SHA256)
	assert.EqualValues(t, len(content), m.Size)
	assert.Equal(t, "application/octet-stream", m.MediaType)
	assert.False(t, m.CreatedAt.IsZero())

	got, back := getBlob(t, s, b, sum)
	assert.Equal(t, m, got)
	assert.True(t, bytes.Equal(content, back), "the bytes as they were written")

	meta, err := s.BlobMeta(t.Context(), b, sum)
	require.NoError(t, err)
	assert.Equal(t, m, meta, "the row answers without its bytes")

	// The same bytes again: the row that stands, and nothing of the stream is read.
	again, err := s.PutBlob(t.Context(), b, sum, int64(len(content)), "application/octet-stream", refusingReader{},
		&store.AuditRow{Actor: "cli:test", Action: blobPut})
	require.NoError(t, err)
	assert.Equal(t, m, again, "the row that stands answers")

	// The same bytes are another base's own row.
	other := baseOf(t, s, "other")
	putBlob(t, s, other, content, "text/plain", &store.AuditRow{Actor: "cli:test", Action: blobPut})
	sizes, err := s.CountBlobs(t.Context())
	require.NoError(t, err)
	assert.Equal(t, store.BlobSizes{Count: 2, Bytes: 2 * int64(len(content))}, sizes)

	// What does not stand, and what cannot be a name.
	_, err = s.BlobMeta(t.Context(), b, sumOf([]byte("another file")))
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, _, err = s.GetBlob(t.Context(), b, sumOf([]byte("another file")))
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, _, err = s.GetBlob(t.Context(), b, "not-a-hash")
	assert.ErrorIs(t, err, store.ErrBlobInvalid)

	// One audit row a write: the second wrote none. It names the blob by its hash and carries counts.
	rows, err := s.RecentAudit(t.Context(), 10)
	require.NoError(t, err)
	var puts int
	for _, r := range rows {
		if r.Action == blobPut {
			puts++
			assert.Equal(t, sum, r.Path)
		}
	}
	assert.Equal(t, 2, puts, "a row for each base the bytes were written to")

	// The bytes are the client's own: the server compresses none of them.
	var storage string
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT attstorage FROM pg_attribute WHERE attrelid = 'blobs'::regclass AND attname = 'content'`).Scan(&storage))
	assert.Equal(t, "e", storage, "EXTERNAL")
}

// A blob over the bound is refused by a count — the size and the bound in the error — before a byte is read or
// written; a blob at the bound is stored; a store given no bound keeps the default.
func TestABlobOverTheBoundIsRefusedWhole(t *testing.T) {
	s, _ := opened(t)
	b := baseOf(t, s, "files")
	assert.EqualValues(t, DefaultFileMax, s.fileMaxOf(), "the default until a setting names one")

	s.SetFileMax(1 << 20)
	content := blobBytes(1<<20 + 1)
	_, err := s.PutBlob(t.Context(), b, sumOf(content), int64(len(content)), "application/octet-stream", refusingReader{}, nil)
	var tooLarge *store.BlobTooLargeError
	require.ErrorAs(t, err, &tooLarge)
	assert.ErrorIs(t, err, store.ErrBlobTooLarge)
	assert.EqualValues(t, 1<<20+1, tooLarge.Size)
	assert.EqualValues(t, 1<<20, tooLarge.Max)
	assert.Contains(t, err.Error(), "1048577 bytes, and the bound is 1048576")
	sizes, err := s.CountBlobs(t.Context())
	require.NoError(t, err)
	assert.Zero(t, sizes, "nothing of it was written")

	// At the bound, to the byte.
	at := blobBytes(1 << 20)
	putBlob(t, s, b, at, "application/octet-stream", nil)
	_, back := getBlob(t, s, b, sumOf(at))
	assert.True(t, bytes.Equal(at, back))

	_, err = s.PutBlob(t.Context(), b, sumOf(content), -1, "application/octet-stream", refusingReader{}, nil)
	assert.ErrorIs(t, err, store.ErrBlobInvalid, "a size under zero is not a size")
	_, err = s.PutBlob(t.Context(), b, sumOf(content), 1, "not a media type", refusingReader{}, nil)
	assert.ErrorIs(t, err, store.ErrBlobInvalid)
}

// Bytes that are not the ones their hash names, and a stream that ends before its size, are refused whole: no
// row, no audit row.
func TestABlobWhoseBytesAreNotTheirHashIsRefusedWhole(t *testing.T) {
	s, _ := opened(t)
	b := baseOf(t, s, "files")
	audit := &store.AuditRow{Actor: "cli:test", Action: blobPut}
	named, given := blobBytes(1<<20+5), blobBytes(1<<20+5)
	given[len(given)-1] ^= 0xff

	_, err := s.PutBlob(t.Context(), b, sumOf(named), int64(len(named)), "application/octet-stream", bytes.NewReader(given), audit)
	assert.ErrorIs(t, err, store.ErrBlobHash)

	_, err = s.PutBlob(t.Context(), b, sumOf(given), int64(len(given))+1, "application/octet-stream", bytes.NewReader(given), audit)
	assert.ErrorIs(t, err, store.ErrBlobHash)

	// The stream's own failure is answered as it was.
	_, err = s.PutBlob(t.Context(), b, sumOf(given), int64(len(given)), "application/octet-stream",
		io.MultiReader(bytes.NewReader(given[:100]), failingReader{}), audit)
	assert.ErrorContains(t, err, "the disk is gone")

	sizes, err := s.CountBlobs(t.Context())
	require.NoError(t, err)
	assert.Zero(t, sizes)
	rows, err := s.RecentAudit(t.Context(), 10)
	require.NoError(t, err)
	for _, r := range rows {
		assert.NotEqual(t, blobPut, r.Action, "a refused write writes no row")
	}

	// What was refused is stored when it comes as it is named.
	putBlob(t, s, b, named, "application/octet-stream", audit)
}

// failingReader answers an error of its own.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("the disk is gone") }

// A stream closed before its end ends cleanly, and takes its connection back: a read after the end answers the
// pipe's error, the store goes on serving, and a blob read whole ends with EOF and nothing after it.
func TestABlobStreamClosedEarlyTakesItsConnectionBack(t *testing.T) {
	s, db := opened(t)
	b := baseOf(t, s, "files")
	content := blobBytes(1 << 20)
	sum := sumOf(content)
	putBlob(t, s, b, content, "application/octet-stream", nil)

	_, rc, err := s.GetBlob(t.Context(), b, sum)
	require.NoError(t, err)
	head := make([]byte, 1024)
	n, err := io.ReadFull(rc, head)
	require.NoError(t, err)
	require.Equal(t, len(head), n)
	assert.True(t, bytes.Equal(content[:n], head))
	require.NoError(t, rc.Close())
	_, err = rc.Read(head)
	assert.Error(t, err, "a closed stream reads nothing")

	// The store still serves: a connection is had, and the whole blob again.
	_, back := getBlob(t, s, b, sum)
	assert.True(t, bytes.Equal(content, back))
	var one int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT 1`).Scan(&one))
	assert.Equal(t, 1, one)
}

// heldStep is how much of a blob goes by between two checkpoints of heldLive.
const heldStep = 1 << 20

// heldLive is the most the heap held above where it stood before an operation began, read at checkpoints of that
// operation: the operation is paused inside its own loop, the collector runs there, and what stands after it is
// what that moment holds — the bytes that are reachable, and none of the garbage.
//
// No sampler can answer this question. A goroutine that reads HeapAlloc while the operation runs finds in it the
// garbage of the moment as much as what is held, and what is garbage is the collector's to say, in its own time: a
// sampler races the collector. On two loaded cores one read thirteen megabytes of garbage in a loop that holds a
// fraction of one.
type heldLive struct {
	base uint64
	most uint64
	n    int64
}

// newHeldLive takes the baseline: the heap after a collection, before the operation begins.
func newHeldLive(t *testing.T) *heldLive {
	t.Helper()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return &heldLive{base: m.HeapAlloc}
}

// at is a checkpoint: the operation is paused. The heap is read after a collection, so that nothing that is no
// longer held is counted.
func (h *heldLive) at() {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	h.most = max(h.most, m.HeapAlloc-min(m.HeapAlloc, h.base))
}

// reader wraps r with the seam of the measure: every heldStep bytes asked through it, the operation that asks is
// paused at its own loop and a checkpoint is taken before the bytes move. The seam is the test's alone.
func (h *heldLive) reader(r io.Reader) io.Reader {
	return &pausedReader{r: r, h: h}
}

type pausedReader struct {
	r io.Reader
	h *heldLive
}

func (p *pausedReader) Read(b []byte) (int, error) {
	if p.h.n >= heldStep {
		p.h.at()
		p.h.n = 0
	}
	n, err := p.r.Read(b)
	p.h.n += int64(n)
	return n, err
}

// A blob of the default bound's size is carried both ways a chunk at a time: neither the write nor the read holds
// a fraction of the blob. The most the heap held above its baseline at the checkpoints is in the log of the test,
// and the bound it is held to is a quarter of the blob. The read is compared as it comes and held by nothing: the
// test holds no copy of it.
func TestABlobIsNeverHeldWhole(t *testing.T) {
	s, _ := opened(t)
	b := baseOf(t, s, "files")
	content := blobBytes(50 << 20)
	sum, media := sumOf(content), "application/octet-stream"

	writing := newHeldLive(t)
	m, err := s.PutBlob(t.Context(), b, sum, int64(len(content)), media, writing.reader(bytes.NewReader(content)), nil)
	require.NoError(t, err)
	t.Logf("a write of %d bytes: the heap held at its most %d more, read at every %d bytes", len(content), writing.most, heldStep)
	assert.Less(t, writing.most, uint64(len(content))/4, "a write holds a fraction of the blob")
	assert.EqualValues(t, len(content), m.Size)

	reading := newHeldLive(t)
	_, rc, err := s.GetBlob(t.Context(), b, sum)
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()
	stream := reading.reader(rc)
	buf := make([]byte, 64<<10)
	var at int64
	for {
		n, err := stream.Read(buf)
		require.NoError(t, err)
		require.LessOrEqual(t, at+int64(n), int64(len(content)))
		require.True(t, bytes.Equal(content[at:at+int64(n)], buf[:n]), "the bytes as they were written, in their order")
		at += int64(n)
		if at == int64(len(content)) {
			break
		}
	}
	_, err = stream.Read(buf)
	require.ErrorIs(t, err, io.EOF, "at the end, and nothing after it")
	t.Logf("a read of %d bytes: the heap held at its most %d more, read at every %d bytes", len(content), reading.most, heldStep)
	assert.Less(t, reading.most, uint64(len(content))/4, "a read holds a fraction of the blob")
}

// A blob survives a backup and a restore into an empty database byte for byte, and the archive's manifest
// carries its table with its row.
func TestABlobSurvivesABackupAndARestore(t *testing.T) {
	from, _, s, b := seeded(t)
	content := blobBytes(2<<20 + 3)
	m := putBlob(t, s, b, content, "image/png", nil)

	path, manifest := backupOf(t, Source{Name: HomeName, URL: from.URL})
	var carried *TableCount
	for i, tb := range manifest.Databases[0].Tables {
		if tb.Name == "blobs" {
			carried = &manifest.Databases[0].Tables[i]
		}
	}
	require.NotNil(t, carried, "the archive carries the table")
	assert.EqualValues(t, 1, carried.Rows)

	to := emptyWithExtensions(t)
	_, err := restoreOf(t, path, home(to))
	require.NoError(t, err)
	restored, err := New(t.Context(), to.DB(t))
	require.NoError(t, err)
	t.Cleanup(func() { _ = restored.Close() })

	got, back := getBlob(t, restored, b, m.SHA256)
	assert.Equal(t, m, got)
	assert.True(t, bytes.Equal(content, back))
	sizes, err := restored.CountBlobs(t.Context())
	require.NoError(t, err)
	assert.Equal(t, store.BlobSizes{Count: 1, Bytes: int64(len(content))}, sizes)
}

// A base's move into a database of its own carries its blobs — byte for byte, under their hash — and the home
// holds none of them after it.
func TestAMoveCarriesTheBaseBlobs(t *testing.T) {
	s, homeDB, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	b := &store.Bundle{ID: "b1", Slug: "one"}
	content := blobBytes(3<<20 + 7)
	m := putBlob(t, s, b, content, "image/png", &store.AuditRow{Actor: "cli:test", Action: blobPut})

	moved, err := s.MigrateBase(ctx, b, dsn, open, store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"})
	require.NoError(t, err)
	assert.Equal(t, name, moved.Database)
	assert.Positive(t, moved.Rows["blobs"], "the move counts the blob among the rows it carried")

	_, _, err = s.GetBlob(ctx, b, m.SHA256)
	require.ErrorIs(t, err, store.ErrNotFound, "the home holds the blob no more")
	var left int
	require.NoError(t, homeDB.QueryRowContext(ctx, `SELECT count(*) FROM blobs`).Scan(&left))
	assert.Zero(t, left)

	base, err := open(ctx, name)
	require.NoError(t, err)
	got, back := getBlob(t, base.(*Store), b, m.SHA256)
	assert.Equal(t, m, got, "the row as it stood")
	assert.True(t, bytes.Equal(content, back), "the bytes as they were written")
}

// A blob's lock is taken on its row of lockKeys and meets no other row's: with every row's lock held by another
// session, a blob's lock is taken at once, whatever the first four bytes of the hash — every row's low word and
// high word among them. A lock that waited would end here by lock_timeout, and not hang.
func TestABlobsLockMeetsNoRowOfTheTable(t *testing.T) {
	_, db := opened(t)
	ctx := t.Context()
	holder, err := db.Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, row := range lockKeys {
			var freed bool
			assert.NoError(t, holder.QueryRowContext(context.Background(), `SELECT pg_advisory_unlock($1)`, row.key).Scan(&freed))
		}
		assert.NoError(t, holder.Close())
	})
	for _, row := range lockKeys {
		_, err := holder.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, row.key)
		require.NoError(t, err, "%s is held by another session", row.name)
	}
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }() // before any assertion can end the test with the transaction open
	_, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout = '2s'`)
	require.NoError(t, err)

	words := make([]uint32, 0, 2+2*len(lockKeys))
	for _, row := range lockKeys {
		words = append(words, uint32(row.key), uint32(row.key>>32))
	}
	for _, word := range words {
		sum := hex.EncodeToString(binary.BigEndian.AppendUint32(nil, word)) + strings.Repeat("0", 56)
		require.NoError(t, lockBlob(ctx, tx, blobLock, sum), "the lock of the hash %s… waited for a row's", sum[:8])
	}
}

// A file and its concept land together or not at all: a concept its options refuse takes the file back with it —
// no blob, no row of either — and bytes that stand already are not read again while the concept is written.
func TestAFileAndItsConceptLandTogether(t *testing.T) {
	s, db := opened(t)
	b := baseOf(t, s, "documents")
	content := blobBytes(1<<10 + 5)
	sum := sumOf(content)
	blobAudit := &store.AuditRow{Actor: "api:agent", Action: blobPut}
	rows := auditRows(t, db)
	stored := func(t *testing.T) (store.BlobSizes, int) {
		t.Helper()
		n, err := s.CountBlobs(t.Context())
		require.NoError(t, err)
		return n, auditRows(t, db)
	}
	doc := func(path string) *store.Concept {
		return &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable", Content: "a document's text", ContentHash: sum + path}
	}

	// A concept refused by its options: the file goes back with it, and neither writes a row.
	_, _, err := s.PutBlobConcept(t.Context(), b, sum, int64(len(content)), "text/plain", bytes.NewReader(content), blobAudit,
		store.ConceptWrite{Concept: doc("spec.md"), Options: store.WriteOptions{ExpectedVersion: 3}}, "api:agent")
	var conflict *store.VersionConflictError
	require.ErrorAs(t, err, &conflict)
	_, err = s.BlobMeta(t.Context(), b, sum)
	assert.ErrorIs(t, err, store.ErrNotFound, "the file is not stored without its concept")
	sizes, got := stored(t)
	assert.Equal(t, store.BlobSizes{}, sizes)
	assert.Equal(t, rows, got, "a refused write writes no row of either")

	// The write that lands: the file, the concept and the two rows, in one request.
	res, write, err := s.PutBlobConcept(t.Context(), b, sum, int64(len(content)), "text/plain", bytes.NewReader(content), blobAudit,
		store.ConceptWrite{Concept: doc("spec.md"), Options: store.WriteOptions{Audit: &store.AuditRow{Actor: "api:agent", Action: "concept.put",
			Extra: map[string]any{"sha256": sum}}}}, "api:agent")
	require.NoError(t, err)
	assert.Equal(t, int64(len(content)), res.Size)
	assert.Equal(t, 1, write.Version, "a new concept's first version")
	assert.NotZero(t, write.ID)
	c, err := s.GetConcept(t.Context(), b.ID, "spec.md")
	require.NoError(t, err)
	assert.Equal(t, 1, c.Version)
	sizes, got = stored(t)
	assert.Equal(t, store.BlobSizes{Count: 1, Bytes: int64(len(content))}, sizes)
	assert.Equal(t, rows+2, got, "blob.put and concept.put")

	// The same bytes again under another path: nothing of the stream is read, and the concept is written alone.
	_, write, err = s.PutBlobConcept(t.Context(), b, sum, int64(len(content)), "text/plain", refusingReader{}, blobAudit,
		store.ConceptWrite{Concept: doc("guide.md")}, "api:agent")
	require.NoError(t, err)
	assert.Equal(t, 1, write.Version)
	sizes, got = stored(t)
	assert.Equal(t, store.BlobSizes{Count: 1, Bytes: int64(len(content))}, sizes)
	assert.Equal(t, rows+2, got, "a blob that stands writes no row again, and a write without an audit row writes none")
}

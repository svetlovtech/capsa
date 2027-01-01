package postgres

// Blobs: a file of a base as it was written — content-addressed, and carried both ways by the driver's binary COPY,
// a chunk at a time, so no blob is held whole whatever its size.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/stdlib"

	"github.com/svetlovtech/capsa/internal/store"
)

// DefaultFileMax is the bound of a blob's write when no setting names one: CAPSA_FILE_MAX_MB's default, 50 MB.
const defaultFileMax = 50 << 20

// blobPiece is how much of a stored blob one tuple of its copy carries: the driver holds one message of a copy
// whole, so this — not the blob — is what a read holds at the most.
const blobPiece = 256 << 10

// blobChunk is how much of a blob one read of the client's stream takes. The pipe it goes through hands a write
// over when the driver has taken it, so no more than this of a blob stands in the server's memory on a write.
const blobChunk = 64 << 10

// The driver's binary COPY of a table: the signature of its file (then four bytes of flags and four of the length
// of the header's extension), and the two bytes that end it after the last tuple.
var (
	copySignature = []byte("PGCOPY\n\xff\r\n\x00")
	copyEnd       = []byte{0xff, 0xff}
)

// A blob's row takes a name and a type of one form, here and in the table's own constraints.
var (
	blobHashForm  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	blobMediaForm = regexp.MustCompile(`^[!#$%&'*+\-.^_` + "`" + `|~0-9A-Za-z]+/[!#$%&'*+\-.^_` + "`" + `|~0-9A-Za-z]+$`)
)

// putBlobSQL writes one tuple into blobs, its fields in the order of the list.
const putBlobSQL = `COPY blobs (bundle_id, sha256, size, media_type, content) FROM STDIN (FORMAT BINARY)`

// putBlobRowSQL writes a blob's row whose bytes stand in the file store: content is NULL, and the file is found by
// the sum.
const putBlobRowSQL = `INSERT INTO blobs (bundle_id, sha256, size, media_type, content) VALUES ($1, $2, $3, $4, NULL)`

// blobPut is the audit action of a blob's write. Its row carries the hash, the size and the type: identifiers and
// counts, never a byte of the file.
const blobPut = "blob.put"

var (
	errBlobFrame  = errors.New("the blob's stream is not the driver's binary form")
	errBlobClosed = errors.New("the blob's stream was closed")
	errBlobNoFile = errors.New("the blob's bytes stand in the file store, and none is set")
)

// SetFileStore is the file store of the installation: with one set, a blob's bytes go there by their sum — as an
// asset's do — and its row is written with content NULL; a read of a row so written answers the file. Without one
// a blob's bytes stay in the column, as they always did, and a row written so by another process is read from
// the column still. Called before the first write.
func (s *Store) SetFileStore(fs store.BlobFileStore) { s.files = fs }

// fileStoreOf answers the file store when one is set.
func (s *Store) fileStoreOf() store.BlobFileStore { return s.files }

// SetFileMax is the bound of a blob's write, in bytes. Zero or below is the store's default.
func (s *Store) SetFileMax(n int64) {
	if n <= 0 {
		n = defaultFileMax
	}
	s.fileMax.Store(n)
}

// fileMaxOf is the bound as it stands: the default until a setting names one.
func (s *Store) fileMaxOf() int64 {
	if n := s.fileMax.Load(); n > 0 {
		return n
	}
	return defaultFileMax
}

// lockBlob takes the transaction's advisory lock of a blob's write on its row of lockKeys: two words, the row's
// key's low word and the hash's first four bytes. Two writes of one content into one base take one lock, and the
// second reads the row the first made; two of other contents take none of each other's. Every other row takes its
// lock by one number, and a lock of two words never meets a lock of one number (PostgreSQL 17, the functions of
// advisory locks, read 2026-12-13); the low word — a word is 32 bits and a key of the family 33 — tells a class
// of locks by hash from another, when one comes. TestABlobsLockMeetsNoRowOfTheTable holds it on the server.
func lockBlob(ctx context.Context, tx *sql.Tx, key int64, sum string) error {
	var first [4]byte
	_, _ = hex.Decode(first[:], []byte(sum[:8]))
	class, word := int32(key), int32(binary.BigEndian.Uint32(first[:])) //nolint:gosec // G115: the low word of a key and four bytes of a hash, as they stand
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, class, word); err != nil {
		return fmt.Errorf("put blob: %w", mapErr(err))
	}
	return nil
}

// PutBlob is Store.PutBlob.
func (s *Store) PutBlob(ctx context.Context, b *store.Bundle, sum string, size int64, mediaType string, r io.Reader, audit *store.AuditRow) (*store.BlobMeta, error) {
	m, _, err := s.putBlobWith(ctx, b, sum, size, mediaType, r, audit, nil, "")
	return m, err
}

// PutBlobConcept is Store.PutBlobConcept.
//
//nolint:gocritic // hugeParam: a ConceptWrite travels by value, as WriteOptions does
func (s *Store) PutBlobConcept(ctx context.Context, b *store.Bundle, sum string, size int64, mediaType string, r io.Reader, audit *store.AuditRow, w store.ConceptWrite, actor string) (*store.BlobMeta, store.UpsertConceptResult, error) {
	return s.putBlobWith(ctx, b, sum, size, mediaType, r, audit, &w, actor)
}

// putBlobWith is one blob's write, and — when w is set — one concept's write after it in the same transaction:
// the file, the concept with what hangs under it and its own audit row land together, or nothing of them does.
// The blob is stored first, so a concept its options refuse takes the file back with it; a blob whose bytes
// stand already is not read again, and the concept is written all the same. The concept is one round: the
// stream is read once and cannot be sent again here, so a concept that moved on under an unchecked write
// answers the conflict a write answers when every round moved on, and the caller reads again and sends the
// whole write again. Everything else is as alone: the blob as PutBlob stores it, the concept as
// UpsertConceptIn writes it.
func (s *Store) putBlobWith(ctx context.Context, b *store.Bundle, sum string, size int64, mediaType string, r io.Reader, audit *store.AuditRow, w *store.ConceptWrite, actor string) (*store.BlobMeta, store.UpsertConceptResult, error) {
	var res store.UpsertConceptResult
	if !blobHashForm.MatchString(sum) || !blobMediaForm.MatchString(mediaType) || size < 0 {
		return nil, res, store.ErrBlobInvalid
	}
	var handoff string
	if w != nil {
		// The write's own refusals are asked before anything is opened or read.
		text, err := handoffOf(&w.Options, w.Concept, b)
		if err != nil {
			return nil, res, err
		}
		handoff = text
	}
	// The bound is asked of the size before anything is opened or read.
	if bound := s.fileMaxOf(); size > bound {
		return nil, res, &store.BlobTooLargeError{Size: size, Max: bound}
	}
	// With a file store set the bytes go there first, by their sum: the store asks the bound and the hash of the
	// stream as it flows and refuses the file whole, nothing of it staying. A sum it holds is no write, and the
	// stream is not read. The row follows in the transaction below with content NULL; a transaction that fails
	// after this leaves the file, as a refused write can leave a blob's row — the row is never pruned, and the
	// worker's sweep of the file store takes the file once no row cites it (the service's, docs/files.md §2).
	fs := s.fileStoreOf()
	if fs != nil {
		if err := fs.Put(ctx, sum, size, r); err != nil {
			return nil, res, fmt.Errorf("put blob: the file store: %w", err)
		}
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, res, fmt.Errorf("put blob: %w", mapErr(err))
	}
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, res, fmt.Errorf("put blob: %w", mapErr(err))
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	// The first statement holds the base's row, as every write of a base's rows does: a move waits for this
	// write, and a write that comes after a move answers ErrMoved.
	if err := holdBase(ctx, tx, b.ID); err != nil {
		return nil, res, err
	}
	if err := lockBlob(ctx, tx, blobLock, sum); err != nil {
		return nil, res, err
	}
	// The same bytes again: the row that stands answers, and nothing of the stream is read.
	standing, err := blobMetaIn(ctx, tx, b.ID, sum)
	if err != nil {
		return nil, res, err
	}
	made, audited := standing, audit != nil
	switch {
	case standing == nil && fs != nil:
		if _, err := tx.ExecContext(ctx, putBlobRowSQL, b.ID, sum, size, mediaType); err != nil {
			return nil, res, fmt.Errorf("put blob: %w", mapErr(err))
		}
		if made, err = blobMetaIn(ctx, tx, b.ID, sum); err != nil {
			return nil, res, err
		}
	case standing == nil:
		pr, pw := io.Pipe()
		sent := make(chan error, 1)
		go func() { sent <- sendBlob(pw, b.ID, sum, size, mediaType, r) }()
		copyErr := conn.Raw(func(dc any) error {
			c, ok := dc.(*stdlib.Conn)
			if !ok {
				return errors.New("the driver's connection is not pgx's")
			}
			if _, err := c.Conn().PgConn().CopyFrom(ctx, pr, putBlobSQL); err != nil {
				return mapErr(err)
			}
			return nil
		})
		if copyErr != nil {
			// The server's side failed: the pipe is closed to the sender, so it ends now and not at the stream's
			// next bytes.
			_ = pr.CloseWithError(copyErr)
		}
		if err := <-sent; err != nil {
			return nil, res, err
		}
		if copyErr != nil {
			return nil, res, fmt.Errorf("put blob: %w", copyErr)
		}
		made, err = blobMetaIn(ctx, tx, b.ID, sum)
		if err != nil {
			return nil, res, err
		}
	default:
		if w == nil {
			return made, res, nil
		}
	}
	// The audit row is the write's, wherever the bytes went: a row made now — its bytes into the file store or into
	// the column — carries it, and a row that stood already does not, for this write made nothing. A concept written
	// after it adds its own row, when it carries one, after this one.
	if standing == nil && audit != nil {
		if err := auditRow(ctx, tx, *audit, b, sum, map[string]any{"size": made.Size, "media_type": made.MediaType}); err != nil {
			return nil, res, err
		}
	}
	var revived bool
	if w != nil {
		// The bundle is the transaction's to make when it is a draft: a copy of the pointer keeps the caller's.
		target := b
		var read int
		var werr error
		res, read, revived, werr = s.writeIn(ctx, tx, w.Concept, &target, b.CreatedAt.IsZero(), actor, w.Options, handoff)
		if errors.Is(werr, errWriteAgain) {
			werr = &store.VersionConflictError{Path: w.Concept.Path, Stored: read, Expected: w.Options.ExpectedVersion}
		}
		if werr != nil {
			return nil, res, werr
		}
		audited = audited || w.Options.Audit != nil
	}
	committed = true
	if err := tx.Commit(); err != nil {
		return nil, res, fmt.Errorf("put blob: %w", mapErr(err))
	}
	if audited {
		s.wakeFeed()
	}
	if revived {
		s.broughtBack()
	}
	return made, res, nil
}

// BlobMeta is Store.BlobMeta.
func (s *Store) BlobMeta(ctx context.Context, b *store.Bundle, sum string) (*store.BlobMeta, error) {
	if !blobHashForm.MatchString(sum) {
		return nil, store.ErrBlobInvalid
	}
	m, err := blobMetaIn(ctx, s.db, b.ID, sum)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, store.ErrNotFound
	}
	return m, nil
}

// blobMetaIn reads a blob's row, and no byte of it. A blob that does not stand answers nil.
func blobMetaIn(ctx context.Context, q querier, bundleID, sum string) (*store.BlobMeta, error) {
	row, err := blobRowIn(ctx, q, bundleID, sum)
	if err != nil || row == nil {
		return nil, err
	}
	return &row.BlobMeta, nil
}

// blobRow is a blob's row and no byte of it, beside the place its bytes stand: the column, or — moved — the file
// store, by the sum.
type blobRow struct {
	store.BlobMeta
	moved bool
}

// blobRowIn reads a blob's row, and no byte of it. A blob that does not stand answers nil.
func blobRowIn(ctx context.Context, q querier, bundleID, sum string) (*blobRow, error) {
	var (
		size      int64
		mediaType string
		createdAt time.Time
		moved     bool
	)
	err := q.QueryRowContext(ctx, `SELECT size, media_type, created_at, content IS NULL FROM blobs WHERE bundle_id = $1 AND sha256 = $2`, bundleID, sum).
		Scan(&size, &mediaType, &createdAt, &moved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the blob's row: %w", mapErr(err))
	}
	return &blobRow{store.BlobMeta{SHA256: sum, Size: size, MediaType: mediaType, CreatedAt: utc(createdAt)}, moved}, nil
}

// GetBlob is Store.GetBlob. The copy runs on a connection of its own until the stream is closed: the goroutine
// gives the connection back when the copy ends, however it ends.
func (s *Store) GetBlob(ctx context.Context, b *store.Bundle, sum string) (*store.BlobMeta, io.ReadCloser, error) {
	if !blobHashForm.MatchString(sum) {
		return nil, nil, store.ErrBlobInvalid
	}
	row, err := blobRowIn(ctx, s.db, b.ID, sum)
	if err != nil {
		return nil, nil, err
	}
	if row == nil {
		return nil, nil, store.ErrNotFound
	}
	m := &row.BlobMeta
	// A row that was moved: its bytes are the file store's, by the sum — the same bytes from the other place.
	if row.moved {
		rc, err := s.openStored(ctx, sum)
		if err != nil {
			return nil, nil, err
		}
		return m, rc, nil
	}
	rc, err := s.copyColumn(ctx, b.ID, sum, m.Size)
	if err != nil {
		return nil, nil, err
	}
	return m, rc, nil
}

// copyColumn answers a blob's bytes from the column: a stream over the driver's binary COPY of the row, piece by
// piece — never the bytes held whole. The copy runs on a connection of its own until the stream is closed: the
// goroutine gives the connection back when the copy ends, however it ends.
func (s *Store) copyColumn(ctx context.Context, bundleID, sum string, size int64) (io.ReadCloser, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("get blob: %w", mapErr(err))
	}
	pr, pw := io.Pipe()
	go func() {
		err := conn.Raw(func(dc any) error {
			c, ok := dc.(*stdlib.Conn)
			if !ok {
				return errors.New("the driver's connection is not pgx's")
			}
			if _, err := c.Conn().PgConn().CopyTo(ctx, pw, getBlobSQL(bundleID, sum, size)); err != nil {
				return mapErr(err)
			}
			return nil
		})
		if err != nil {
			_ = pw.CloseWithError(err)
		} else {
			_ = pw.Close()
		}
		_ = conn.Close()
	}()
	return &blobStream{pr: pr, left: size}, nil
}

// openStored answers a blob's bytes from the file store, by the sum, for a row whose column is NULL. A store that
// is not set, or a file it lacks, is an error and never a quiet end: the row promises the bytes. The caller closes
// the stream.
func (s *Store) openStored(ctx context.Context, sum string) (io.ReadCloser, error) {
	fs := s.fileStoreOf()
	if fs == nil {
		return nil, fmt.Errorf("get blob %s: %w", sum, errBlobNoFile)
	}
	rc, err := fs.Open(ctx, sum)
	if err != nil {
		return nil, fmt.Errorf("get blob %s: the file store: %w", sum, err)
	}
	return rc, nil
}

// blobLiteral is a value written into a statement that takes no parameter: between quotes, every quote doubled.
func blobLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// getBlobSQL reads a blob's content in the driver's binary COPY, a tuple a piece: the driver holds one message
// of a copy whole, so a blob read as one row would be held whole by it. A piece is cut out of the stored value
// where it lies — an external value is read by its chunks, never whole for the sake of a piece. A copy takes no
// parameter on its way out: the values are written as literals, each quoted with every quote doubled; the hash is
// hex and an id is capsa's own.
func getBlobSQL(bundleID, sum string, size int64) string {
	const piece = blobPiece
	pieces := (size + piece - 1) / piece
	return `COPY (SELECT substring(b.content from g * ` + strconv.FormatInt(piece, 10) + ` + 1 for ` + strconv.FormatInt(piece, 10) + `)
		FROM blobs b, generate_series(0, ` + strconv.FormatInt(pieces-1, 10) + `) g
		WHERE b.bundle_id = ` + blobLiteral(bundleID) + ` AND b.sha256 = ` + blobLiteral(sum) + `) TO STDOUT (FORMAT BINARY)`
}

// CountBlobs is Store.CountBlobs.
func (s *Store) CountBlobs(ctx context.Context) (store.BlobSizes, error) {
	var out store.BlobSizes
	if err := s.db.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(size), 0) FROM blobs`).Scan(&out.Count, &out.Bytes); err != nil {
		return store.BlobSizes{}, fmt.Errorf("count blobs: %w", mapErr(err))
	}
	return out, nil
}

// sendBlob writes one tuple of blobs in the driver's binary COPY form into the pipe — the file's header, the tuple
// with its content from r, the end of the file — and answers the error when the bytes are not the ones their hash
// names, or the stream ended before its size. The content goes through a chunk at a time: nothing of it is held
// whole. The pipe is closed at the end, with the error when there is one, so the copy that reads it knows why.
func sendBlob(pw *io.PipeWriter, bundleID, sum string, size int64, mediaType string, r io.Reader) (err error) {
	defer func() { _ = pw.CloseWithError(err) }()
	h := sha256.New()
	if _, err := pw.Write(blobRowHead(bundleID, sum, size, mediaType)); err != nil {
		return fmt.Errorf("the blob's copy: the row's head: %w", err)
	}
	if err := pipeBody(pw, r, size, h); err != nil {
		return err
	}
	if _, err := pw.Write(copyEnd); err != nil {
		return fmt.Errorf("the blob's copy: the file's end: %w", err)
	}
	if hex.EncodeToString(h.Sum(nil)) != sum {
		return store.ErrBlobHash
	}
	return nil
}

// pipeBody carries size bytes of r into the pipe, a chunk at a time, and hashes them on the way.
func pipeBody(pw *io.PipeWriter, r io.Reader, size int64, h hash.Hash) error {
	buf := make([]byte, blobChunk)
	for size > 0 {
		want := min(int64(len(buf)), size)
		n, err := r.Read(buf[:want])
		if n > 0 {
			_, _ = h.Write(buf[:n]) // sha256.Write never answers an error
			if _, werr := pw.Write(buf[:n]); werr != nil {
				return fmt.Errorf("the blob's copy: %w", werr)
			}
			size -= int64(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("%w: the stream ended with %d bytes still to come", store.ErrBlobHash, size)
			}
			return fmt.Errorf("the blob's stream: %w", err)
		}
	}
	return nil
}

// blobRowHead is the start of the row's binary form: the file's header, the count of the tuple's fields, the four
// short fields, and the length of the content's field. The content's bytes follow, then the file's end.
func blobRowHead(bundleID, sum string, size int64, mediaType string) []byte {
	out := make([]byte, 0, 19+2+64+len(bundleID)+len(mediaType)+24)
	out = append(out, copySignature...)
	out = binary.BigEndian.AppendUint32(out, 0) // no flags
	out = binary.BigEndian.AppendUint32(out, 0) // no header extension
	out = binary.BigEndian.AppendUint16(out, 5)
	for _, f := range []string{bundleID, sum} {
		out = binary.BigEndian.AppendUint32(out, uint32(len(f))) //nolint:gosec // G115: the length of a hash or of an id, a few dozen bytes
		out = append(out, f...)
	}
	out = binary.BigEndian.AppendUint32(out, 8)
	out = binary.BigEndian.AppendUint64(out, uint64(size))           //nolint:gosec // G115: a size checked to be nonegative and under the bound
	out = binary.BigEndian.AppendUint32(out, uint32(len(mediaType))) //nolint:gosec // G115: the length of a media type, a few dozen bytes
	out = append(out, mediaType...)
	out = binary.BigEndian.AppendUint32(out, uint32(size)) //nolint:gosec // G115: a size checked to be nonegative and under the bound
	return out
}

// blobStream is a blob's content as the driver's binary COPY gives it: the file's frame and every tuple's is read
// here, and the caller reads the content alone, piece after piece, to its last byte and no further. At the end
// the stream answers EOF; a frame that is not what the row promised, or a file that ends before the last byte, is
// an error and never a quiet end.
type blobStream struct {
	pr *io.PipeReader
	// left is how much of the content is still to come, and piece how much of the tuple being read.
	left, piece int64
	// stage is 0 while the file's header is read, 1 at a tuple's own, 2 over a piece, and 3 at the end.
	stage int
	head  [len("PGCOPY\n\xff\r\n\x00") + 4 + 4]byte
	tuple [2 + 4]byte
}

// Read answers the content's bytes; at the end io.EOF. The pipe is read through, so the copy on the other side
// goes on only as the caller reads.
func (b *blobStream) Read(p []byte) (int, error) {
	for {
		switch b.stage {
		case 0:
			if err := b.fill(b.head[:]); err != nil {
				return 0, err
			}
			if !bytes.Equal(b.head[:len(copySignature)], copySignature) || binary.BigEndian.Uint32(b.head[11:15]) != 0 ||
				binary.BigEndian.Uint32(b.head[15:19]) != 0 {
				return 0, errBlobFrame
			}
			b.stage = 1
		case 1:
			// A tuple begins with the count of its fields; the file ends with the count −1.
			if err := b.fill(b.tuple[:2]); err != nil {
				return 0, err
			}
			// The count stands as its sixteen bits: −1 is the file's end, written as every bit set.
			switch fields := binary.BigEndian.Uint16(b.tuple[:2]); {
			case fields == 0xffff:
				// The file's end. A blob the row promised more of was cut short.
				if b.left > 0 {
					return 0, fmt.Errorf("%w: %d bytes of the content did not come", errBlobFrame, b.left)
				}
				b.stage = 3
				return 0, io.EOF
			case fields != 1:
				return 0, fmt.Errorf("%w: a tuple of %d fields", errBlobFrame, fields)
			}
			if err := b.fill(b.tuple[2:]); err != nil {
				return 0, err
			}
			b.piece = int64(binary.BigEndian.Uint32(b.tuple[2:]))
			if b.piece > b.left {
				return 0, fmt.Errorf("%w: more content came than the row promises", errBlobFrame)
			}
			if b.piece == 0 {
				continue
			}
			b.stage = 2
		case 2:
			if len(p) == 0 {
				return 0, nil
			}
			if int64(len(p)) > b.piece {
				p = p[:b.piece]
			}
			n, err := b.pr.Read(p)
			b.piece -= int64(n)
			b.left -= int64(n)
			if err != nil {
				return n, frameErr(err)
			}
			if b.piece == 0 {
				b.stage = 1
			}
			return n, nil
		default:
			return 0, io.EOF
		}
	}
}

// fill reads buf from the pipe to its end.
func (b *blobStream) fill(buf []byte) error {
	if _, err := io.ReadFull(b.pr, buf); err != nil {
		return frameErr(err)
	}
	return nil
}

// Close ends the stream: the copy on the other side is cut and its connection goes back to the pool. A second
// Close answers nothing: the stream is closed.
func (b *blobStream) Close() error {
	if err := b.pr.CloseWithError(errBlobClosed); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		return fmt.Errorf("close the blob's stream: %w", err)
	}
	return nil
}

// frameErr answers what the end of the pipe means: a stream cut before its frame is complete is not the file's
// end, and a quiet end before the last byte is refused as loudly.
func frameErr(err error) error {
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: the stream ended before its end", errBlobFrame)
	}
	return err
}

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/filetext"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// What the answer's reader says of a PDF no reader is set for; what a Document's body says of a picture or
// a scan.
const (
	pdfNoReaderNote = "no text was read: no PDF reader is set — CAPSA_TEXT_PDF_COMMAND"

	noOCRNote = filetext.NoTextNote + ": a picture, or a scan with no text layer — capsa's readers read none of it. " +
		"An OCR of the operator's makes a Markdown file of the text; stored here under this path, it becomes this concept's text."

	// octetStream is a file's media type when the client named none that parses.
	octetStream = "application/octet-stream"

	// NoReader is what a Document's frontmatter names as its source's reader when none read the text — a PDF
	// with no reader set.
	NoReader = "none"
)

// ErrUnsupportedFile marks a file of a format no reader takes: refused whole, nothing stored. The error names
// the format.
var ErrUnsupportedFile = errors.New("capsa: no reader takes the file's format")

// ErrFileReader marks a file refused whole — nothing stored — because its reader failed or answered past its
// bound: the error names the reader and the bound.
var ErrFileReader = errors.New("capsa: the file's reader failed")

// FileText is what was read of a stored file's text: how many characters, by which reader, in how long. With no
// text read the characters are 0 and the reader says why.
type FileText struct {
	Characters int    `json:"characters"`
	Reader     string `json:"reader"`
	Ms         int64  `json:"ms"`
}

// File is what a stored file answers: the concept its text became, the bytes as written, the text and the chunks.
type File struct {
	Path    string   `json:"path"`
	Version int      `json:"version"`
	SHA256  string   `json:"sha256"`
	Bytes   int64    `json:"bytes"`
	Text    FileText `json:"text"`
	Chunks  int      `json:"chunks"`
}

// PutFile stores a file of a bundle as written, reads its text without a model and stores the text as a
// Document: the file and the concept land in one request, or nothing does. name is the file's path under the
// bundle — the concept's is it with .md in the place of its extension —, title the client's (empty: the file's
// name), mediaType what the client says of the bytes, and the bytes decide. size is the length the client
// declared, −1 when none was: the stream's is counted then. The rights are asked before a byte is read: the
// write scope, the token's bundles and the bundle's policy. The bytes are read once into a private file, under
// their hash on the way — never held whole by the door —; the text is read from it and the store sends it.
// The same file over the Document it made is no change while the store holds the source, and a change the
// feed names when it does not (writtenAgainAt).
func (s *Service) PutFile(ctx context.Context, tok *store.Token, slug, name, title, mediaType string, size int64, r io.Reader) (*File, error) {
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	p, err := fileConceptPath(name)
	if err != nil {
		return nil, err
	}
	// A file goes into a bundle that stands: an unknown one is refused, as the door refuses it, and one the token
	// may not write into answers as unknown — before a byte is read.
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := bundlePolicy(tok, b); err != nil {
		return nil, err
	}
	if err := writable(b); err != nil {
		return nil, err
	}
	src, err := spool(r, size, mediaTypeOf(mediaType))
	if err != nil {
		return nil, err
	}
	defer src.close()
	text, body, by, err := s.readText(ctx, name, src)
	if err != nil {
		return nil, err
	}
	at := s.now()
	if stored := s.storedAt(ctx, b, p); stored != nil {
		var err error
		if at, err = s.writtenAgainAt(ctx, b, stored, src.sum, at); err != nil {
			return nil, err
		}
	}
	c := okf.WrapSource(p, path.Dir(p), title, body, src.sum, by, at)
	return s.writeFile(ctx, tok, b, p, c, src, text)
}

// storedAt reads what stands under a concept's path when a read answers: nil for a free path, and for a base
// whose store cannot be asked — the write decides again what it meets.
func (s *Service) storedAt(ctx context.Context, b *store.Bundle, p string) *store.Concept {
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil
	}
	stored, err := s.metConcept(ctx, repo, b, p, nil, false)
	if err != nil {
		return nil
	}
	return stored
}

// sameSourceAt is the stamp of a Document written again from the same source — the one it has: the file is the
// same, the text is the same, and the write is no change, never a version. Another source, a concept with no
// stamp of its own, is now.
func sameSourceAt(stored *store.Concept, sum string, now time.Time) time.Time {
	c, err := okf.ParseConcept(stored.Path, path.Dir(stored.Path), []byte(stored.Content))
	// A concept that is no Document of a file has no stamp of a source: whatever stands under the path, the
	// write is a change and its stamp is now.
	if err != nil {
		return now
	}
	src, has := DocumentSource(c)
	if c.Generated == nil || !c.Generated.HasAt || !has || src.SHA256 != sum {
		return now
	}
	return c.Generated.At
}

// writtenAgainAt is the stamp of a Document the door writes again over a concept that stands under its path.
// The same source that the store holds keeps the stamp it has: the file written is the stored one, and the
// write is no change, never a version. Another source, and a concept that is no Document of the file, take
// now. So does the same source that the store does not hold: the Document stands without its original, the
// write gives it the original, and it is a change — the concept takes a version, the feed names its write and
// an export since the cursor carries the file and the source to a mirror. The store is asked by the hash,
// once. A clock that has not moved past the stored stamp gives the write the second after it: the file
// written is never the stored one.
func (s *Service) writtenAgainAt(ctx context.Context, b *store.Bundle, stored *store.Concept, sum string, now time.Time) (time.Time, error) {
	// sameSourceAt asked with the zero time for now answers the zero time for every source but the stored
	// Document's own.
	stamp := sameSourceAt(stored, sum, time.Time{})
	if stamp.IsZero() {
		return now, nil
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return time.Time{}, err
	}
	_, err = repo.BlobMeta(ctx, b, sum)
	switch {
	case err == nil:
		return stamp, nil
	case errors.Is(err, store.ErrNotFound):
		// The stamp is written to the second: the clock has moved past the stored one when its whole
		// second has.
		if now.Truncate(time.Second).After(stamp) {
			return now, nil
		}
		return stamp.Add(time.Second), nil
	default:
		return time.Time{}, fmt.Errorf("put file: the source %s: %w", sum, err)
	}
}

// fileConceptPath is the concept's path of a file's name under the bundle — a concept's path is its file's
// without .md: the name with its extension taken off, as an import's plain file is a Document under its own
// (okf.WrapDocument), and a Markdown file's is its name as it is. A name that is not a plain relative path, or
// whose base has nothing before its extension, is refused.
func fileConceptPath(name string) (string, error) {
	stem := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if stem == "" || stem == "." || stem == ".." {
		return "", fmt.Errorf("%w: the file's name %q", ErrInvalidPath, name)
	}
	p := path.Join(path.Dir(name), stem)
	if err := validatePath(p); err != nil {
		return "", err
	}
	return NormalizePath(p), nil
}

// mediaTypeOf is the media type a blob's row takes: the client's when it parses, octet-stream otherwise.
func mediaTypeOf(mediaType string) string {
	if mt, _, err := mime.ParseMediaType(mediaType); err == nil && mt != "" {
		return mt
	}
	return octetStream
}

// spooled is a file's bytes as they came: a private file, their count, their hash and their media type.
type spooled struct {
	f         *os.File
	size      int64
	sum       string
	mediaType string
}

func (s *spooled) close() {
	_ = s.f.Close()
	_ = os.Remove(s.f.Name()) //nolint:gosec // G703: the name is the private file spool made (os.CreateTemp), never a caller's
}

// rewind puts the private file at its first byte, for a reader or the store.
func (s *spooled) rewind() error {
	if _, err := s.f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("put file: rewind the file: %w", err)
	}
	return nil
}

// spool reads a body once into a private file, hashing it on the way. A stream that ends before the length
// its client declared is refused whole (store.ErrBlobHash), as is one that fails: nothing is stored.
func spool(r io.Reader, declared int64, mediaType string) (*spooled, error) {
	f, err := os.CreateTemp("", "capsa-file-")
	if err != nil {
		return nil, fmt.Errorf("put file: make the temporary file: %w", err)
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), r)
	if copyErr == nil && declared >= 0 && n != declared {
		copyErr = fmt.Errorf("%w: the stream gave %d bytes and declared %d", store.ErrBlobHash, n, declared)
	}
	if copyErr != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, fmt.Errorf("put file: read the body: %w", copyErr)
	}
	return &spooled{f: f, size: n, sum: hex.EncodeToString(h.Sum(nil)), mediaType: mediaType}, nil
}

// readText reads a spooled file's text without a model: the body of the Document, the reader the Document's
// frontmatter names and what the answer says of the text. A PDF with no reader set is no text read — the
// answer says so in its reader, never an error, and the Document names none — and so are a picture and a scan.
// A format no reader takes is refused with its format named; a reader that fails, or answers past its bound,
// is an error. Nothing is stored on either.
func (s *Service) readText(ctx context.Context, name string, src *spooled) (text FileText, body, by string, err error) {
	if err := src.rewind(); err != nil {
		return text, "", "", err
	}
	started := time.Now()
	res, rerr := s.fileReader().Read(ctx, name, src.mediaType, src.f, src.size)
	ms := time.Since(started).Milliseconds()
	switch {
	case rerr == nil:
		body = res.Body()
		if res.NoText && src.size > 0 {
			body = noOCRNote
		}
		return FileText{Characters: res.Chars, Reader: res.Reader, Ms: ms}, body, res.Reader, nil
	case errors.Is(rerr, filetext.ErrNoPDFReader):
		return FileText{Reader: pdfNoReaderNote, Ms: ms}, pdfNoReaderNote, NoReader, nil
	case errors.Is(rerr, filetext.ErrUnsupported):
		return text, "", "", fmt.Errorf("%w: %w", ErrUnsupportedFile, rerr)
	default:
		return text, "", "", fmt.Errorf("%w: the reader of %q failed or answered past its bound: %w", ErrFileReader, path.Ext(name), rerr)
	}
}

// fileReader is the door's reader: a PDF by the command the setting names, and by nothing when it names none —
// whatever stands on the path.
func (s *Service) fileReader() *filetext.Reader {
	if s.files != nil {
		return s.files
	}
	return filetext.New(filetext.Options{PDFCommand: s.cfg.TextPDFCommand, NoPDFReader: len(s.cfg.TextPDFCommand) == 0, PDFTimeout: s.cfg.PDFTimeout})
}

// writeFile is the one request of a file: the blob and the Document, together or not at all. What the write
// meets is decided as a concept write's is (writeConcept): an unchecked write — create-only over a free path,
// over the version read — sent again when it met another, and sent into the base's database when the base moved.
// The concept's audit row carries the source's hash; the blob's row is the audit log's alone.
func (s *Service) writeFile(ctx context.Context, tok *store.Token, b *store.Bundle, p string, c *okf.Concept, src *spooled, text FileText) (*File, error) {
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	o := writeOpts(nil)
	moved := false
	var row, stored *store.Concept
	for attempts := 0; attempts < writeAttempts; {
		attempts++
		next, met, stored, err := s.decideConcept(ctx, tok, repo, b, p, c, nil, false, false)
		row = met
		if err == nil {
			so := storeWrite(tok, &o, next, stored, bundleManifest(b))
			if so.Audit.Extra == nil {
				so.Audit.Extra = map[string]any{}
			}
			so.Audit.Extra["sha256"] = src.sum
			var file *File
			file, werr := s.sendFile(ctx, repo, tok, b, src, row, &so, text)
			switch {
			case werr == nil:
				return file, nil
			case errors.Is(werr, store.ErrMoved) && !moved:
				// The base was moved while the write waited at its row: nothing landed here. Once more, there.
				current, other, merr := s.movedTo(ctx, b)
				if merr != nil {
					return nil, merr
				}
				b, repo, moved, attempts = current, other, true, 0
				continue
			case !errors.Is(werr, store.ErrVersionConflict):
				return nil, s.writeAnswer(ctx, repo, tok, stored, werr)
			}
			continue // an unchecked write that met another: read again, decide again
		}
		current, other, merr := s.askMoved(ctx, b, moved)
		if merr != nil {
			return nil, merr
		}
		if other == nil {
			return nil, err
		}
		b, repo, moved, attempts = current, other, true, 0
	}
	return nil, s.writeAnswer(ctx, repo, tok, stored, store.ErrVersionConflict)
}

// sendFile sends the one request of a file — the blob and the concept under the options of its write — and
// answers what came of it: the concept's path and version, the file's row and the text's figures.
func (s *Service) sendFile(ctx context.Context, repo store.Files, tok *store.Token, b *store.Bundle, src *spooled, row *store.Concept, so *store.WriteOptions, text FileText) (*File, error) {
	if err := src.rewind(); err != nil {
		return nil, err
	}
	m, res, err := repo.PutBlobConcept(ctx, b, src.sum, src.size, src.mediaType, src.f,
		&store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: store.ActionBlobPut},
		store.ConceptWrite{Concept: row, Options: *so}, tok.Name)
	if err != nil {
		return nil, fmt.Errorf("put file: %w", err)
	}
	if _, _, err := s.written(ctx, b, row, res, false); err != nil {
		return nil, err
	}
	return &File{Path: row.Path, Version: res.Version, SHA256: m.SHA256, Bytes: m.Size, Text: text, Chunks: len(so.Chunks)}, nil
}

// DefaultFileMaxBytes is the bound of a file's write when the configuration names none: CAPSA_FILE_MAX_MB's
// default, 50 MB.
const defaultFileMaxBytes = 50 << 20

// FileMaxBytes is the bound of a file's write in bytes, CAPSA_FILE_MAX_MB as the configuration read it: the
// door refuses a longer one by its declared length before a byte is read, and counts a stream that declared
// none. Zero in the configuration is the default.
func (s *Service) FileMaxBytes() int64 {
	if s.cfg.FileMaxBytes > 0 {
		return s.cfg.FileMaxBytes
	}
	return defaultFileMaxBytes
}

// GetFile answers a stored file of a bundle by its hash — 64 lower-case hex characters: its row and a stream of
// its bytes as they were written, which the caller closes. The token's bundles are asked as on every read: a
// bundle it may not read answers as an unknown one.
func (s *Service) GetFile(ctx context.Context, tok *store.Token, slug, sum string) (*store.BlobMeta, io.ReadCloser, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, err
	}
	meta, rc, err := repo.GetBlob(ctx, b, sum)
	if err != nil {
		return nil, nil, fmt.Errorf("get file: %w", err)
	}
	return meta, rc, nil
}

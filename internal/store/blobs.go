package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// Blobs: a file of a base as it was written, found by its content — a base and the SHA-256 of its bytes.

// BlobMeta is what a blob's row says of itself, and no byte of it: the size, the type the client gave it with and
// the time the row was made.
type BlobMeta struct {
	SHA256    string    `json:"sha256"`
	Size      int64     `json:"size"`
	MediaType string    `json:"media_type"`
	CreatedAt time.Time `json:"created_at"`
}

// BlobSizes is what a database holds of blobs: how many, and their bytes.
type BlobSizes struct {
	Count int64 `json:"count"`
	Bytes int64 `json:"bytes"`
}

// BlobCursor is where a page of the pass that moves blobs' bytes to the file store begins: after a base's id
// and a sum. The zero value is the first row.
type BlobCursor struct {
	BundleID string `json:"bundle_id"`
	SHA256   string `json:"sha256"`
}

// BlobRef names a blob's row: its base and its sum. Identifiers alone — the pass names by it a row it could not move.
type BlobRef struct {
	BundleID string `json:"bundle_id"`
	SHA256   string `json:"sha256"`
}

// BlobMove is what one page of the pass answers. Moved is the rows this page moved to the file store; Failed the
// rows it could not — each stands as it was, its bytes in the column — and Complete is false when there is one;
// Waiting is how many rows of the database still carry their bytes, counted at the end of the pass alone (a page
// that is not the last answers zero); Last is the cursor of the next page, and More says whether one stands.
type BlobMove struct {
	Moved    int        `json:"moved"`
	Waiting  int        `json:"waiting"`
	Failed   []BlobRef  `json:"failed,omitempty"`
	Complete bool       `json:"complete"`
	Last     BlobCursor `json:"last"`
	More     bool       `json:"more"`
}

// ErrBlobTooLarge marks a blob refused whole — nothing of it was written — because it is over the bound the
// setting names (CAPSA_FILE_MAX_MB). The error says the size and the bound.
var ErrBlobTooLarge = errors.New("capsa: the file is over the bound")

// ErrBlobHash marks a write refused whole: the bytes the stream gave are not the ones their hash names, or the
// stream ended before its size. Nothing of the blob is stored.
var ErrBlobHash = errors.New("capsa: the bytes are not the ones their hash names")

// ErrBlobInvalid marks a name or a type no row takes: a hash that is not 64 lower-case hex characters, a media
// type not written as one is. Nothing is read of the stream.
var ErrBlobInvalid = errors.New("capsa: the file's hash or media type is not well-formed")

// BlobTooLargeError says how large the blob was and what the bound is: bytes both.
type BlobTooLargeError struct {
	Size int64
	Max  int64
}

func (e *BlobTooLargeError) Error() string {
	return fmt.Sprintf("%v: %d bytes, and the bound is %d", ErrBlobTooLarge, e.Size, e.Max)
}

func (e *BlobTooLargeError) Unwrap() error { return ErrBlobTooLarge }

// BlobFileStore is a file store as the store of a base's blobs takes it: the bytes of a file under the SHA-256 of
// what it holds — filestore.Store's four methods, declared here because the file store's errors are this
// package's own and it imports this package. Its bound is the caller's, and a stream is refused whole — nothing
// of it stays — that ends before its size or whose bytes are not what their hash names.
type BlobFileStore interface {
	Put(ctx context.Context, sha256 string, size int64, r io.Reader) error
	Open(ctx context.Context, sha256 string) (io.ReadCloser, error)
	Stat(ctx context.Context, sha256 string) (int64, error)
	Delete(ctx context.Context, sha256 string) error
}

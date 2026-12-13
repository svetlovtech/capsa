package store

import (
	"errors"
	"fmt"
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

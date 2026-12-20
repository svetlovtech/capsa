// Package filestore keeps a file's bytes outside the database, by their content: a blob is found by the
// SHA-256 of what it holds. A Document's source stays in the database (store.PutBlob); an asset's bytes go
// here (docs/files.md).
package filestore

import (
	"context"
	"errors"
	"io"
)

// Store is a file store: the bytes of a blob under their hash, and nothing else of it. The bound of a write
// is the caller's — CAPSA_FILE_MAX_MB, the one bound — and a stream is counted as it flows: one that ends
// before its size, or whose bytes are not what their hash names, is refused whole and nothing of it stays.
// The errors are the store contract's own (store.ErrBlobInvalid, store.ErrBlobHash, store.ErrBlobTooLarge,
// store.ErrNotFound), so a door words them as it words a Document's source. Nothing of a request reaches a
// path: the name is the hash. The store's protection is the host's (docs/hardening.md).
type Store interface {
	// Put stores the next size bytes of r under sha256 — 64 lower-case hex characters. A hash the store
	// holds is no write: the stream is not read.
	Put(ctx context.Context, sha256 string, size int64, r io.Reader) error
	// Open answers a blob's bytes as they were stored; the caller closes them. An unknown blob is
	// store.ErrNotFound.
	Open(ctx context.Context, sha256 string) (io.ReadCloser, error)
	// Stat answers the size the store knows. An unknown blob is store.ErrNotFound.
	Stat(ctx context.Context, sha256 string) (int64, error)
	// Delete takes a blob nothing cites: the service asks, never the store.
	Delete(ctx context.Context, sha256 string) error
}

// ErrNoStore marks an upload refused because no store is set: CAPSA_FILES_DIR names no directory. Nothing
// else changes — the reads, the searches and the Documents' sources stand as they were.
var ErrNoStore = errors.New("capsa: no file store is set: CAPSA_FILES_DIR")

// DefaultMax is the bound of a write when none is given: CAPSA_FILE_MAX_MB's default, 50 MB.
const DefaultMax = 50 << 20

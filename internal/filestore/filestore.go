// Package filestore keeps a file's bytes outside the database, by their content: a blob is found by the
// SHA-256 of what it holds. An asset's bytes and a Document's source both go here (docs/files.md); with no store
// set, a Document's source stays in the database (store.PutBlob).
package filestore

import (
	"context"
	"errors"
	"io"
	"time"
)

// Store is a file store: the bytes of a blob under their hash, and nothing else of it. The bound of a write
// is the caller's — CAPSA_FILE_MAX_MB, the one bound — and a stream is counted as it flows: one that ends
// before its size, or whose bytes are not what their hash names, is refused whole and nothing of it stays.
// The errors are the store contract's own (store.ErrBlobInvalid, store.ErrBlobHash, store.ErrBlobTooLarge,
// store.ErrNotFound), so a door words them as it words a Document's source. Nothing of a request reaches a
// path: the name is the hash. The store's protection is the host's (docs/hardening.md).
// Blob is one a store holds: its hash, its size and when it was put.
type Blob struct {
	SHA256  string
	Size    int64
	ModTime time.Time
}

type Store interface {
	// Put stores the next size bytes of r under sha256 — 64 lower-case hex characters. A hash the store
	// holds is no write: the stream is not read, and the blob's time moves to now (ModTime).
	Put(ctx context.Context, sha256 string, size int64, r io.Reader) error
	// Open answers a blob's bytes as they were stored; the caller closes them. An unknown blob is
	// store.ErrNotFound.
	Open(ctx context.Context, sha256 string) (io.ReadCloser, error)
	// Stat answers the size the store knows. An unknown blob is store.ErrNotFound.
	Stat(ctx context.Context, sha256 string) (int64, error)
	// ModTime answers when the blob was last put: by a write, or by a Put of a hash the store held. The
	// service takes no blob put a moment ago — a write stands between its Put and its row, and for that
	// time nothing cites the hash. An unknown blob is store.ErrNotFound.
	ModTime(ctx context.Context, sha256 string) (time.Time, error)
	// List visits every blob the store holds, in the order of its names, and what is not a blob of the
	// store's own is left out. A visit that answers an error ends the list with it.
	List(ctx context.Context, visit func(Blob) error) error
	// Delete takes a blob nothing cites: the service asks, never the store. A blob the store holds not is
	// store.ErrNotFound.
	Delete(ctx context.Context, sha256 string) error
}

// ErrNoStore marks an upload refused because no store is set: CAPSA_S3_BUCKET names no bucket and
// CAPSA_FILES_DIR no directory. Nothing else changes — the reads, the searches and the Documents' sources
// stand as they were.
var ErrNoStore = errors.New("capsa: no file store is set: CAPSA_S3_BUCKET or CAPSA_FILES_DIR")

// ErrTwoStores marks a configuration that names both stores: one serves an installation, and an operator
// chooses one. Nothing is opened.
var ErrTwoStores = errors.New("capsa: CAPSA_S3_BUCKET and CAPSA_FILES_DIR are both set: one file store serves an installation — name one")

// Options names the store an installation serves, by its settings: the bucket's five, the directory's one,
// and the bound of a write in bytes (zero or below: defaultMax).
type Options struct {
	S3Options
	// Dir is CAPSA_FILES_DIR: the directory of the local store.
	Dir string
	// Max is CAPSA_FILE_MAX_MB in bytes.
	Max int64
}

// Check is the rule of the choice, asked before anything is opened: both named is refused, a bucket is
// asked for its region and both credentials, and an endpoint is an address. Neither named is no store —
// not an error here: Open answers none.
func Check(o *Options) error {
	if o.Bucket != "" && o.Dir != "" {
		return ErrTwoStores
	}
	if o.Bucket != "" {
		return o.validate()
	}
	return nil
}

// Open answers the one store an installation serves: a bucket when one is named, else a directory when one
// is named, else none (a nil store and no error — an upload is then refused with ErrNoStore). Both named
// is refused before anything is opened.
func Open(o *Options) (Store, error) {
	if err := Check(o); err != nil {
		return nil, err
	}
	switch {
	case o.Bucket != "":
		return NewS3(&o.S3Options, o.Max)
	case o.Dir != "":
		return NewLocal(o.Dir, o.Max)
	}
	return nil, nil
}

// DefaultMax is the bound of a write when none is given: CAPSA_FILE_MAX_MB's default, 50 MB.
const defaultMax = 50 << 20

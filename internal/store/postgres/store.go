package postgres

import (
	"context"
	"database/sql"
	"sync/atomic"
	"time"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
)

// Store is the store on PostgreSQL: one database, brought to the schema this binary carries.
type Store struct {
	db *sql.DB
	// dim is the width a vector is stored at: the configured model's. Zero is no width — no embeddings provider —
	// and no vector is stored.
	dim int
	// wake is the change feed's signal. A write pings it once it has committed. nil is nobody's.
	wake *feedsignal.Signal
	// norm is the word search's normalisation (CAPSA_FTS_NORM), turned on by SetNormalisedWords: a write then
	// carries a chunk's text_norm and the word search reads that column — once no chunk of the database waits for
	// it (fts_norm.go). normErr is the build of its index the server refused: answered by the first search that needs
	// it, since the setter answers nothing.
	norm    bool
	normErr error
	// normRule is the rule this store makes the normalised words by (NormRule): a write's text_norm, the pass's and
	// the query's words come from it. It is the normaliser's own rule, set at the open; nothing changes it.
	normRule NormRule
	// normWaiting says whether a chunk may still wait for its text_norm — made by no rule or by another: while one
	// does, the word search reads a
	// chunk's text, as with the setting off, and a chunk the pass has not reached is found as it was. True until a
	// statement says none does. normChecked is when that statement last answered; a search asks again once
	// normRefresh has passed, so a chunk written meanwhile by a process with the setting off is found again. The three
	// are read and written while requests run.
	normWaiting atomic.Bool
	normChecked atomic.Int64
	normRefresh time.Duration
	// buildMem is the memory the build of the vector index takes for itself alone (Options.IndexBuildMem): a size
	// with its unit spelled. Empty: the server's own value stands.
	buildMem string
	// fileMax is the bound of a blob's write in bytes (SetFileMax, CAPSA_FILE_MAX_MB). Zero stands for the store's
	// default, DefaultFileMax: read by every write of a blob, so it is an atomic.
	fileMax atomic.Int64
}

// Options is what a store is opened with, beyond its width. The zero value is the store as it was.
type Options struct {
	// IndexBuildMem is the memory the build of the vector index takes for itself alone (CAPSA_INDEX_BUILD_MEM): a
	// size with its unit spelled — 64MB, 512MB, 1GB — as the configuration refuses any other. Empty: the server's
	// own value stands.
	IndexBuildMem string
}

// A *Store is a store.Store. A method added to the interface is given its port or its stub with it.
var _ store.Store = (*Store)(nil)

// New brings a database to the schema this binary carries (the ledger) and answers the store on it, its vectors
// store.VectorDim wide. The extensions the schema needs are the administrator's: capsa verifies them and installs
// nothing.
func New(ctx context.Context, db *sql.DB) (*Store, error) {
	return NewDim(ctx, db, store.VectorDim)
}

// NewDim is New with the vectors dim wide: the configured model's. The column takes any width — the index that
// casts to this one is the search's, built here — and a vector of another width is refused before anything is sent.
func NewDim(ctx context.Context, db *sql.DB, dim uint) (*Store, error) {
	return NewDimWith(ctx, db, dim, Options{})
}

// NewDimWith is NewDim under the options given: the memory of the vector index's build, for the rest as NewDim.
func NewDimWith(ctx context.Context, db *sql.DB, dim uint, opts Options) (*Store, error) {
	fsys, err := Schema()
	if err != nil {
		return nil, err
	}
	if err := Apply(ctx, db, fsys); err != nil {
		return nil, err
	}
	s := &Store{db: db, dim: int(dim), normRefresh: normRefreshEvery, normRule: NormRuleStem, buildMem: opts.IndexBuildMem}
	// The index of the vector search is built at the width of the model in use: every process that opens the store
	// passes here, and a second start changes nothing.
	if err := s.ensureVectorIndex(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// SetWake gives the store the change feed's signal: a write pings it after it has committed.
func (s *Store) SetWake(sig *feedsignal.Signal) { s.wake = sig }

// wakeFeed wakes the change feed's reader after a write.
func (s *Store) wakeFeed() {
	if s.wake != nil {
		s.wake.Ping()
	}
}

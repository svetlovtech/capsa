package postgres

import (
	"context"
	"database/sql"
	"slices"
	"sync/atomic"
	"time"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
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
	// normRule is the rule this store makes the normalised words by (normRule): a write's text_norm, the pass's and
	// the query's words come from it. It is the normaliser's own rule, set at the open; nothing changes it.
	normRule normRule
	// currentStatuses and neverCurrent are the store's two lists from the table of the types' rules (store.TypeRules),
	// built once at the open by listsOf: the statuses that are current knowledge, and the types whose concepts never
	// are. Every read asks them through currentLists — a Store built by hand, in a test, holds none and is answered
	// the table's.
	currentStatuses []string
	neverCurrent    []string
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
	// half says the index of the vector search is over halfvec at this store's width (Options.VectorHalf,
	// CAPSA_VECTOR_HALF): the column stays `vector`, and the option is the index's alone. Above 2,000 dimensions the
	// form is halfvec whatever it says (kind).
	half bool
	// k1 and b are BM25's two parameters the word indexes are brought to (Options.WordK1, Options.WordB, CAPSA_FTS_K1
	// and CAPSA_FTS_B): the engine's own pair until the options name one, and kbNamed says whether they did — a store
	// opened without a pair never touches a word index (fts_params.go).
	k1, b   float64
	kbNamed bool
	// fileMax is the bound of a blob's write in bytes (SetFileMax, CAPSA_FILE_MAX_MB). Zero stands for the store's
	// default, defaultFileMax: read by every write of a blob, so it is an atomic.
	fileMax atomic.Int64
	// files is the file store of the installation — where a blob's bytes go by their hash, as an asset's do, its row
	// written with content NULL (SetFileStore, Options.FileStore). nil: no store is set, and a blob's bytes stay in
	// the column as they always did. Set before the first write.
	files store.BlobFileStore
	// blobPass counts what the pass in progress moved and failed, from its first page to its last (MoveBlobs).
	blobPass blobPass
}

// Options is what a store is opened with, beyond its width. The zero value is the store as it was.
type Options struct {
	// IndexBuildMem is the memory the build of the vector index takes for itself alone (CAPSA_INDEX_BUILD_MEM): a
	// size with its unit spelled — 64MB, 512MB, 1GB — as the configuration refuses any other. Empty: the server's
	// own value stands.
	IndexBuildMem string
	// VectorHalf says the index of the vector search is built over halfvec at the store's width (CAPSA_VECTOR_HALF),
	// off by default: half the bytes a vector in the index, and the search's page is ordered again by the full
	// vectors. The stored vectors are not touched. Above 2,000 dimensions the index is halfvec's whatever this says.
	VectorHalf bool
	// FileStore is the file store of the installation, where a blob's bytes go by their hash (SetFileStore). Nil:
	// none is set, and a blob's bytes stay in the column.
	FileStore store.BlobFileStore
	// WordK1 and WordB are BM25's two parameters for the word search (CAPSA_FTS_K1, CAPSA_FTS_B): k1, the saturation
	// of a term's count in a chunk, and b, the weight of the chunk's length. They are the two word indexes' own. Nil:
	// the pair is the engine's — 1.2 and 0.75, left unspoken in an index's definition — and a word index that stands
	// is never touched. Given: an index at another pair is built again at this one, as the vector index is at its
	// width (fts_params.go).
	WordK1, WordB *float64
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

// NewDimWith is NewDim under the options given: the memory of the vector index's build and the form of its index,
// for the rest as NewDim.
func NewDimWith(ctx context.Context, db *sql.DB, dim uint, opts Options) (*Store, error) {
	fsys, err := Schema()
	if err != nil {
		return nil, err
	}
	if err := Apply(ctx, db, fsys); err != nil {
		return nil, err
	}
	s := &Store{db: db, dim: int(dim), normRefresh: normRefreshEvery, normRule: normRuleFirstTitle, buildMem: opts.IndexBuildMem,
		half: opts.VectorHalf, files: opts.FileStore, k1: engineK1, b: engineB, kbNamed: opts.WordK1 != nil || opts.WordB != nil}
	if opts.WordK1 != nil {
		s.k1 = *opts.WordK1
	}
	if opts.WordB != nil {
		s.b = *opts.WordB
	}
	s.currentStatuses, s.neverCurrent = listsOf(store.TypeRules())
	// The index of the vector search is built at the width of the model in use: every process that opens the store
	// passes here, and a second start changes nothing.
	if err := s.ensureVectorIndex(ctx); err != nil {
		return nil, err
	}
	// The plain index of the word search stands at the pair the options name, where they name one: an index at another
	// pair is built again, and a second open changes nothing. The index of the normalised words is asked the same at
	// SetNormalisedWords, which builds it.
	if err := s.ensureWordIndex(ctx, wordsIndex, `text`); err != nil {
		return nil, err
	}
	return s, nil
}

// listsOf is the store's two lists from the table of the types' rules: the statuses that are current knowledge, and
// the types whose concepts never are. Draft and stable are current knowledge whoever brings a type; a rule whose
// concepts are current joins its statuses to theirs, and a rule whose are not names its type in the other list. Both
// answers stand as arrays — never nil — so no NULL crosses to a parameter that takes a list. A pure function of the
// table it is given.
func listsOf(rules []sdk.TypeRule) (current, neverCurrent []string) {
	current = []string{okf.StatusDraft, okf.StatusStable}
	neverCurrent = []string{}
	for _, r := range rules {
		if r.Current {
			for _, status := range r.Statuses {
				if !slices.Contains(current, status) {
					current = append(current, status)
				}
			}
			continue
		}
		if !slices.Contains(neverCurrent, r.Type) {
			neverCurrent = append(neverCurrent, r.Type)
		}
	}
	return current, neverCurrent
}

// currentLists answers the store's two lists — the statuses that are current knowledge and the types whose concepts
// never are — as parameters of a statement take them. A Store that holds none, built by hand, is answered the
// table's own: the same lists an open builds, never empty ones.
func (s *Store) currentLists() (current, neverCurrent []string) {
	if s.currentStatuses == nil || s.neverCurrent == nil {
		return listsOf(store.TypeRules())
	}
	return s.currentStatuses, s.neverCurrent
}

// SetWake gives the store the change feed's signal: a write pings it after it has committed.
func (s *Store) SetWake(sig *feedsignal.Signal) { s.wake = sig }

// wakeFeed wakes the change feed's reader after a write.
func (s *Store) wakeFeed() {
	if s.wake != nil {
		s.wake.Ping()
	}
}

package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sync/atomic"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/helixdb"
)

// Repo is capsa's store on one HelixDB server: one client, and the policy
// that sends a conflicting write again. It holds no state of a request —
// every request is a whole transaction — and is safe from several goroutines.
// What it keeps is its own count of the sends (Resends): per process, never
// per request. The width of its vectors is fixed when it is built (NewDim).
type Repo struct {
	client  *helixdb.Client
	retry   helixdb.RetryPolicy
	norm    bool // the word search's opt-in normalisation: SetNormalisedWords
	resends resendCounters
	// dim is the width of every vector the repository stores, searches and
	// ranks: the configured model's, the one the server's vector indexes
	// are built at (Config.NewRepo). 0: no provider, and no vector.
	dim int
	// sent numbers the requests the repository has sent: a seed's other
	// half (Send).
	sent atomic.Uint64
	// claimRetry is how a claim of this repository is sent again while the
	// server answers a transaction conflict (tasks.go, claimRetry): by time.
	claimRetry helixdb.RetryPolicy
	// wake is the reader of the change feed: a write whose request carried
	// audit rows pings it once the server answered (Send). nil: nothing reads
	// the feed in this process, a command of the CLI's, and nothing is pinged.
	wake *feedsignal.Signal
}

// writeRetry is how often a write is sent again while the server answers a
// transaction conflict, and how the sends wait for each other. The audit
// counter is a serialization point, so under several writers most sends
// conflict. Thirty-two sends with a pause of 1 ms doubling to 25 ms is about
// 0.9 s in the worst case. Repo.Resends counts the sends.
var writeRetry = helixdb.RetryPolicy{Attempts: 32, Base: time.Millisecond, Max: 25 * time.Millisecond}

// New returns a repository over the server's client whose vectors are
// VectorDim wide — the shipped width, what the provider is asked for when
// CAPSA_EMBEDDINGS_DIM is unset.
func New(c *helixdb.Client) *Repo {
	return NewDim(c, VectorDim)
}

// NewDim is New with the vectors dim wide: the configured model's width,
// which the server's two vector indexes are built at. A vector of another
// width is refused before anything is sent, and never ranked. dim 0 is no
// width — an installation without an embeddings provider, where no vector is
// stored or searched.
func NewDim(c *helixdb.Client, dim uint) *Repo {
	return &Repo{client: c, retry: writeRetry, claimRetry: claimRetry, dim: int(dim)}
}

// ErrNotFound is returned for a missing row.
var ErrNotFound = errors.New("capsa: not found")

// ErrVersionConflict marks a write refused because the concept is not at the
// version the caller had read.
var ErrVersionConflict = errors.New("capsa: version conflict")

// VersionConflictError says which version the concept is at instead of the
// one the caller expected. For a concept that does not exist, Stored is 0
// and the error is also ErrNotFound: a transport may answer either. For a
// concept created while the write was on its way, Stored is 1 and the text
// says so.
type VersionConflictError struct {
	Path     string
	Stored   int
	Expected int
	// MustNotExist says the write was a creation only: the text says the
	// concept exists rather than that the version is another one.
	MustNotExist bool
	// meanwhile says the write was unconditional and the row appeared
	// under it: the text asks the caller to read the concept and decide.
	meanwhile bool
}

func (e *VersionConflictError) Error() string {
	switch {
	case e.Stored == 0:
		return fmt.Sprintf("%v: %s does not exist; expected version %d", ErrVersionConflict, e.Path, e.Expected)
	case e.MustNotExist:
		return fmt.Sprintf("%v: %s exists, at version %d; it was to be created new", ErrVersionConflict, e.Path, e.Stored)
	case e.meanwhile:
		return fmt.Sprintf("%v: %s was created meanwhile, at version %d; read it and decide", ErrVersionConflict, e.Path, e.Stored)
	}
	return fmt.Sprintf("%v: %s is at version %d, not %d", ErrVersionConflict, e.Path, e.Stored, e.Expected)
}

func (e *VersionConflictError) Unwrap() error { return ErrVersionConflict }

// Is makes a conflict on a missing concept answer to ErrNotFound too.
func (e *VersionConflictError) Is(target error) bool {
	return e.Stored == 0 && target == ErrNotFound
}

// ErrLeaseHeld marks a task write refused because another token held the
// lease when the write ran.
var ErrLeaseHeld = errors.New("capsa: the task is held by another token")

// ErrConflict marks a write that was sent again, the bounded number of times,
// and kept answering a transaction conflict. Nothing of it committed.
var ErrConflict = errors.New("capsa: the write kept conflicting")

// ConflictError is ErrConflict with what happened: the request was sent
// Attempts times, for Span from its first send to the last answer, and the
// server answered a conflict each time. Nothing of it committed, so the same
// request can be sent again — a retryable answer, and its text says so: it
// is what an agent reads.
type ConflictError struct {
	// Attempts is the sends in all, the first included: one more than the
	// conflicts the engine answered.
	Attempts int
	// Span is from the first send to the last answer — the rounded time,
	// in the text.
	Span time.Duration
	// Object names what the request was about, as the sender's caller
	// words it — an identifier, never content: "the claim of `tasks/x`".
	// Empty: the text is the write's alone.
	Object string
	Err    error
}

func (e *ConflictError) Error() string {
	span := ""
	if e.Span > 0 {
		span = fmt.Sprintf(" in %s", e.Span.Round(time.Millisecond))
	}
	if e.Object != "" {
		return fmt.Sprintf("%v: the engine answered a transaction conflict to each of %d sends%s, %s — nothing written, it can be sent again; the last answering %v",
			ErrConflict, e.Attempts, span, e.Object, e.Err)
	}
	return fmt.Sprintf("%v: %d sends%s, nothing written — it can be sent again; the last answering %v", ErrConflict, e.Attempts, span, e.Err)
}

func (e *ConflictError) Unwrap() error {
	// Both: the service tells the kind, a log line keeps the server's text.
	return errors.Join(ErrConflict, e.Err)
}

// ErrRequestTooLarge marks a write whose request body is above what the
// sender sends (15 MiB of the server's 16): nothing was sent.
var ErrRequestTooLarge = errors.New("capsa: the write is too large for one request")

// maxRequestBytes is the largest body the write sender sends. The server
// takes 16 MiB; the SDK's JSON encoder writes a control character and `<`,
// `>`, `&` as six bytes, so a body is measured marshalled, never estimated.
const maxRequestBytes = 15 << 20

// UniqueViolationError: a unique index refused a value. Nothing committed,
// and the same request fails again: an unguarded create, a bug in the
// caller. Index is capsa's name of the index (internal/helixdb/schema.go).
type UniqueViolationError struct {
	Index string
	Err   error
}

func (e *UniqueViolationError) Error() string {
	return fmt.Sprintf("capsa: the index %s refused a value that is already there: %v", e.Index, e.Err)
}

func (e *UniqueViolationError) Unwrap() error { return e.Err }

// mapErr translates the server's errors at the repository boundary: a
// unique violation becomes the typed one, naming its index; the client's
// other errors pass as they are. nil stays nil.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if label, property, ok := helixdb.ConstraintOf(err); ok {
		name := label + "." + property
		if ix, known := helixdb.IndexOf(label, property); known {
			name = ix.Name
		}
		return &UniqueViolationError{Index: name, Err: err}
	}
	return err
}

// opErr is the repository's one convention for a failed request: it carries
// the name of its operation, once — the method's, never also an inner one's.
// A typed answer is never prefixed: it is worded completely, and the
// service says which lookup gave it.
func opErr(op string, err error) error {
	err = mapErr(err)
	if err == nil || isAnswer(err) {
		return err
	}
	return fmt.Errorf("%s: %w", op, err)
}

// isAnswer reports whether err is one of the repository's typed answers — a
// version conflict, a lease held by another token, a row that is not there.
// These are worded completely and are never prefixed with an operation.
func isAnswer(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrVersionConflict) || errors.Is(err, ErrLeaseHeld)
}

// SendOption changes how one request is sent. The default is one awaited
// write: the request returns once its write is durable.
type SendOption func(*sendConfig)

type sendConfig struct {
	await bool
	// retry replaces the repository's policy for this one request: a write
	// that is sent again within a budget of time (RetryWithin).
	retry *helixdb.RetryPolicy
}

// RetryWithin sends the request again under p — a policy with a Budget:
// while the server answers a transaction conflict, the context allows and
// the budget has not run out since the first send; the repository's count
// of sends does not bound it. seed is what the jitter of the pauses derives
// from: a token's id, so two clients do not meet again at one instant
// (helixdb.Pause). For a write whose conflicts last as long as a load does,
// not as long as a count of sends does: a claim (tasks.go, claimRetry).
func RetryWithin(p helixdb.RetryPolicy, seed string) SendOption {
	h := fnv.New64a()
	_, _ = h.Write([]byte(seed))
	p.Seed = h.Sum64()
	return func(c *sendConfig) { c.retry = &p }
}

// Unawaited sends the request without waiting for the write-ahead log: about
// a millisecond against one flush interval (100 ms at the server's default).
// For a sequence of requests — an import, a relink pass, an indexer's pass —
// and the sequence's LAST request is awaited, without this option: one
// awaited write makes the earlier unawaited ones durable with it. A request
// sent alone is never unawaited — a write that records use is the exception:
// the query log's row and a token's touch (doc.go, "A sequence of requests").
func Unawaited() SendOption {
	return func(c *sendConfig) { c.await = false }
}

// Send sends the write batch as one request: one transaction, everything in
// it or nothing. Before anything is sent the request is measured marshalled,
// and above 15 MiB it answers ErrRequestTooLarge. While the server answers a
// transaction conflict — which committed nothing — the whole request is sent
// again, a bounded number of times — by count, and for a request sent with
// RetryWithin by time; a conflict that outlives either answers a
// ConflictError (ErrConflict). A unique violation is a UniqueViolationError,
// naming its index. The answer says, per lane, whether it wrote. Every send
// is counted on the repository (Resends): the request once, each resend once,
// and a write that ends in ErrConflict once more.
func (r *Repo) Send(ctx context.Context, w *writeBatch, opts ...SendOption) (*Answer, error) {
	req, err := w.request()
	if err != nil {
		return nil, err // never a request: what failed is named already
	}
	cfg := sendConfig{await: true}
	for _, opt := range opts {
		opt(&cfg)
	}
	body, err := helix.MarshalRequest(req)
	if err != nil {
		return nil, fmt.Errorf("the request's JSON: %w", err)
	}
	if len(body) > maxRequestBytes {
		return nil, fmt.Errorf("%w: %.1f MiB of at most %d", ErrRequestTooLarge, float64(len(body))/(1<<20), maxRequestBytes>>20)
	}
	var raw map[string]json.RawMessage
	// The write is counted before its first send: a snapshot never shows a
	// resend without the write it belongs to.
	r.resends.writes.Add(1)
	// Two sends of one repository never share a jitter: the request's number
	// in the process is in the seed.
	policy := r.retry
	if cfg.retry != nil {
		policy = *cfg.retry
	}
	policy.Seed ^= r.sent.Add(1)
	sends := 0 // this request's: the closure runs on this goroutine only
	start := time.Now()
	err = r.client.Retry(ctx, policy, func() error {
		if sends > 0 {
			r.resends.resends.Add(1) // a send that followed a conflict
		}
		sends++
		return r.client.Exec(ctx, req, &raw, helix.AwaitDurability(cfg.await))
	})
	if err != nil {
		if helixdb.IsConflict(err) {
			r.resends.exhausted.Add(1)
			return nil, &ConflictError{Attempts: sends, Span: time.Since(start), Err: err}
		}
		return nil, mapErr(err)
	}
	// The change feed's reader is woken after the write, never before: the
	// rows are read from the feed, as the token behind each stream may see
	// them. The ping says that something may have changed and never what: a
	// write the server refused pings too, and the reader finds nothing.
	if len(w.audits) > 0 {
		r.wake.Ping()
	}
	return &Answer{raw: raw}, nil
}

// Answer is what a write answered: per variable of the request, the rows it
// ended with. A lane that wrote has rows; a lane that was refused — its
// condition did not hold — has none. A variable bound inside a for_each body
// is not here: it is the last row's alone, and the lane is what says whether
// anything was written.
type Answer struct {
	raw map[string]json.RawMessage
}

// Has reports whether the variable ended with a row: the lane wrote.
func (a *Answer) Has(name string) bool { return a.Len(name) > 0 }

// Len is how many rows the variable ended with. For a node stream it is the
// nodes a lane matched or wrote.
func (a *Answer) Len(name string) int {
	rows, _ := Rows(a.raw[name])
	return len(rows)
}

// ID is the `$id` of the variable's first row; ok is false when there is none.
func (a *Answer) ID(name string) (id int64, ok bool) {
	rows, _ := Rows(a.raw[name])
	if len(rows) == 0 {
		return 0, false
	}
	return rows[0].ID(), true
}

// Rows are a variable's rows, decoded: what a projection entry answered.
func (a *Answer) Rows(name string) ([]Row, error) {
	return Rows(a.raw[name])
}

// Row is a variable's first row; found is false when there is none.
func (a *Answer) Row(name string) (row *Row, found bool, err error) {
	rows, err := Rows(a.raw[name])
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	return &rows[0], true, nil
}

// read sends one read request and decodes its answer into out: for a read of
// more than one entry (a page and a counter in one snapshot), built with the
// SDK by the family that needs it.
func (r *Repo) read(ctx context.Context, req helix.Request, out any) error {
	return mapErr(r.client.Exec(ctx, req, out))
}

// newUUID is an id for what keeps a uuid string — a bundle, a token: version
// 4, lower-case, 8-4-4-4-12 — the form every API hands out.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand: since Go 1.24 it never fails; it crashes the program if it would
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8], out[13], out[18], out[23] = '-', '-', '-', '-'
	hex.Encode(out[9:13], b[4:6])
	hex.Encode(out[14:18], b[6:8])
	hex.Encode(out[19:23], b[8:10])
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}

// bundleSlug is the slug of the bundle named by its id: what a node's `key`
// and `bundle` are written with. One lookup, by the bundle's indexed id.
func (r *Repo) bundleSlug(ctx context.Context, bundleID string) (string, error) {
	row, found, err := r.One(ctx, helixdb.LabelBundle, "id", bundleID, "slug")
	if err != nil {
		return "", opErr("bundle slug", err)
	}
	if !found {
		return "", ErrNotFound
	}
	return row.Str("slug"), row.Err()
}

// SetNormalisedWords turns the word search's opt-in normalisation
// (CAPSA_FTS_NORM=1) on or off (fts_norm.go). It is called when the
// repository is built, before the first request: a repository is safe from
// several goroutines, this is not. The index the search reads is built by
// Config.NewRepo beside the others (helixdb.NormalisedIndex).
func (r *Repo) SetNormalisedWords(on bool) { r.norm = on }

// SetWake gives the repository the change feed's reader: from then, a write
// whose request carried audit rows pings it once the server answered, and the event streams
// read the feed without waiting for their tick. It is called when the
// repository is built, before the first write, as SetNormalisedWords is. The
// ping never blocks a write: a stream that cannot take a frame is closed by
// its own deadline.
func (r *Repo) SetWake(s *feedsignal.Signal) { r.wake = s }

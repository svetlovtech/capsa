// Package store is capsa's PostgreSQL repository: OKF bundles
// and concepts with their chunks and edges, search (vector and full-text),
// agent tokens, and the audit and query logs.
//
// Every statement is explicit parameterized SQL; output columns carry the
// `AS name` alias RowToStructByName needs. The pool is the service's own
// database (pgvector extension, migrations/memory).
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// VectorDim is the stored embedding size: memory_chunks.embedding is
// halfvec(1024). A provider with another dimension needs a migration first.
const VectorDim = 1024

// validVector reports whether v can be stored and compared: the stored width,
// finite components, not all zero (a zero vector has no cosine).
func validVector(v []float32) bool {
	if len(v) != VectorDim {
		return false
	}
	var norm float64
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
		norm += float64(x) * float64(x)
	}
	return norm > 0
}

// ErrNotFound is returned for a missing row.
var ErrNotFound = errors.New("capsa: not found")

// Repo is the PostgreSQL repository. It stores plaintext. A repository may
// hold the key that opens the sealed values of a 0.1.0 database (crypt.go) —
// `capsa decrypt` gives it one — and opens them on the way out; the service
// layer only ever sees plaintext.
type Repo struct {
	db  *pgxpool.Pool
	tx  pgx.Tx // set inside InTx: the statements run in the caller's transaction
	box *Box
	// rewriteWait bounds how long the mass rewrite waits for a row another
	// connection holds (rewriteContent); zero is rewriteDefaultWait. A test
	// shortens it to reach the branch where the wait runs out.
	rewriteWait time.Duration
	// ftsConfig is the text-search configuration the three legs of a
	// full-text vector are built with (SetFTSConfig; fts.go); empty is simple.
	ftsConfig string
}

// conn is what the statements run on: the pool, or the transaction of the
// InTx the repository is in.
type conn interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

func (r *Repo) conn() conn {
	if r.tx != nil {
		return r.tx
	}
	return r.db
}

// InTx runs fn with a repository whose statements run in one transaction:
// everything fn stores commits together or not at all, with the audit row
// it records among them — the change feed reads that log, so a write and
// its row land or fail as one. Inside another InTx the caller's transaction
// is used. The pool stays reachable as r.db for what must not join in.
func (r *Repo) InTx(ctx context.Context, fn func(tx *Repo) error) error {
	if r.tx != nil {
		return fn(r)
	}
	// fn's own errors are worded by fn: they pass through as they are, and
	// only a failure to begin or to commit is prefixed here.
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// A committed transaction's rollback is a no-op: this only undoes an
	// abandoned one.
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(&Repo{db: r.db, tx: tx, box: r.box, rewriteWait: r.rewriteWait, ftsConfig: r.ftsConfig}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// withTx is the transaction of a write: the one the repository is in, or a
// new one for this write. The closure's own errors pass as they are — a
// conflict, a lease, a missing row is worded already — and only a failure
// to begin or to commit is prefixed here (pgx.BeginFunc could not tell the
// three apart, and a typed answer came out as "begin: …").
func (r *Repo) withTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	if r.tx != nil {
		return fn(r.tx)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// A committed transaction's rollback is a no-op: this only undoes an
	// abandoned one.
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// LockTimeout bounds, inside the repository's transaction, how long its
// statements wait for a lock another connection holds: past it a statement
// fails with SQLSTATE 55P03 and the transaction goes back. The mass rewrite
// sets it so that a terminal never hangs; a test sets it to prove that a
// write waits — the wait becomes an outcome and not a timing.
func (r *Repo) LockTimeout(ctx context.Context, wait time.Duration) error {
	if _, err := r.conn().Exec(ctx, lockTimeout(wait)); err != nil {
		return mapErr(err)
	}
	return nil
}

// lockTimeout is the statement that bounds a transaction's wait for a lock
// (SET takes no parameters, so the value is formatted in).
func lockTimeout(wait time.Duration) string {
	return fmt.Sprintf(`SET LOCAL lock_timeout = %d`, wait.Milliseconds())
}

// rewriteDefaultWait is how long `capsa decrypt` waits for a row another
// connection holds before it fails with a message: an agent writing, a
// transaction left open. A rewrite that waits for ever is a rewrite that
// hangs an operator's terminal.
const rewriteDefaultWait = 30 * time.Second

// New returns a repository over the service's pool.
func New(db *pgxpool.Pool) *Repo {
	return &Repo{db: db, rewriteWait: rewriteDefaultWait, ftsConfig: noDictionary}
}

// SetBox gives the repository the key that opens the sealed values of a 0.1.0
// database (crypt.go). nil — what every process has, the server and the CLI
// alike — opens none: `capsa decrypt` is the one command that sets a key, and
// it is the way out of such a database.
func (r *Repo) SetBox(b *Box) { r.box = b }

// Enabled reports whether the repository holds such a key.
func (r *Repo) Enabled() bool { return r.box != nil }

// KeyID is the fingerprint of that key, "" when there is none.
func (r *Repo) KeyID() string { return r.box.KeyID() }

// open reads a content column: a value 0.1.0 sealed is opened with the
// repository's key (an error without one), anything else is returned as it
// is — which is every value written since.
func (r *Repo) open(sealed, aad string) (string, error) { return r.box.Open(sealed, aad) }

// aad names the row and column a sealed value belongs to, so a ciphertext
// cannot be moved to another row or column.
func aad(parts ...any) string {
	var b strings.Builder
	b.WriteString("memory:")
	for _, p := range parts {
		fmt.Fprint(&b, p)
		b.WriteByte(':')
	}
	return b.String()
}

// The row part of the associated data (AAD) of every column 0.1.0 sealed, in
// one place: every read path, the rewrite of `capsa decrypt` and its key
// check all go through these, so none of them drifts from the form that
// version wrote (a wrong suffix opens nothing). The caller appends the column
// name. Episodes and query-log rows have a single content column and are
// bound to their bundle / table rather than to the row: the database assigns
// their ids at insert.
func conceptAAD(bundleID, path string) string        { return aad("concept", bundleID, path) }
func chunkAAD(conceptID int64, ord int) string       { return aad("chunk", conceptID, ord) }
func versionAAD(conceptID int64, version int) string { return aad("version", conceptID, version) }
func episodeAAD(bundleID string) string              { return aad("episode", bundleID) }
func queryAAD() string                               { return aad("query_log") }
func skillFileAAD(conceptID int64, filePath string) string {
	return aad("skill_file", conceptID, filePath)
}

// Bundle is a knowledge base: one OKF bundle.
type Bundle struct {
	ID          string `db:"id" json:"id"`
	Slug        string `db:"slug" json:"slug"`
	Title       string `db:"title" json:"title"`
	Description string `db:"description" json:"description"`
	OKFVersion  string `db:"okf_version" json:"okf_version"`
	// Settings records how the bundle is indexed (embedding provider, model).
	Settings  json.RawMessage `db:"settings" json:"settings"`
	CreatedAt time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt time.Time       `db:"updated_at" json:"updated_at"`
}

const bundleColumns = `id AS id, slug AS slug, title AS title, description AS description,
	okf_version AS okf_version, settings AS settings, created_at AS created_at, updated_at AS updated_at`

// UpsertBundle creates the bundle or refreshes its metadata; settings are
// replaced as a whole.
func (r *Repo) UpsertBundle(ctx context.Context, slug, title, description, version string, settings json.RawMessage) (*Bundle, error) {
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	rows, err := r.conn().Query(ctx, `INSERT INTO memory_bundles (slug, title, description, okf_version, settings)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (slug) DO UPDATE SET title = EXCLUDED.title, description = EXCLUDED.description,
			okf_version = EXCLUDED.okf_version, settings = EXCLUDED.settings, updated_at = now()
		RETURNING `+bundleColumns, slug, title, description, version, settings)
	if err != nil {
		return nil, opErr("upsert bundle", err)
	}
	b, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Bundle])
	if err != nil {
		return nil, opErr("upsert bundle", err)
	}
	return &b, nil
}

// CreateBundle stores a new bundle and records its row in the same
// transaction. A slug that is taken is refused by the unique index (the
// error is the database's).
func (r *Repo) CreateBundle(ctx context.Context, slug, title, description, version string, settings json.RawMessage, audit *AuditRow) (*Bundle, error) {
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	var b Bundle
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `INSERT INTO memory_bundles (slug, title, description, okf_version, settings)
			VALUES ($1, $2, $3, $4, $5) RETURNING `+bundleColumns, slug, title, description, version, settings)
		if err != nil {
			return fmt.Errorf("create bundle: %w", mapErr(err))
		}
		b, err = pgx.CollectOneRow(rows, pgx.RowToStructByName[Bundle])
		if err != nil {
			return opErr("create bundle", err)
		}
		if audit != nil {
			return insertAudit(ctx, tx, *audit, b.ID, slug, detailOfExtra(audit.Extra))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// detailOfExtra is the detail of a row without a concept's: what the caller put in Extra.
func detailOfExtra(extra map[string]any) map[string]any {
	if extra == nil {
		return map[string]any{}
	}
	return extra
}

// DeleteBundle removes a bundle and, through the foreign keys, everything in
// it, and records its row in the same transaction: on the database's own
// cascade a failure takes the deletion back too.
func (r *Repo) DeleteBundle(ctx context.Context, slug string, audit *AuditRow) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `DELETE FROM memory_bundles WHERE slug = $1 RETURNING id AS id`, slug).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("delete bundle: %w", mapErr(err))
		}
		if audit != nil {
			return insertAudit(ctx, tx, *audit, id, slug, detailOfExtra(audit.Extra))
		}
		return nil
	})
}

// GetBundle returns the bundle by slug.
func (r *Repo) GetBundle(ctx context.Context, slug string) (*Bundle, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+bundleColumns+` FROM memory_bundles WHERE slug = $1`, slug)
	if err != nil {
		return nil, opErr("get bundle", err)
	}
	b, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Bundle])
	if err != nil {
		return nil, opErr("get bundle", err)
	}
	return &b, nil
}

// BundleWithCount is a bundle with its number of concepts.
type BundleWithCount struct {
	Bundle
	Concepts int64 `db:"concepts" json:"concepts"`
}

// ListBundles returns every bundle with its concept count.
func (r *Repo) ListBundles(ctx context.Context) ([]BundleWithCount, error) {
	// The columns are bundleColumns, unqualified: memory_bundles is the one
	// table of the FROM, so the names resolve (the subquery's are its own).
	rows, err := r.conn().Query(ctx, `SELECT `+bundleColumns+`,
		(SELECT count(*) FROM memory_concepts c WHERE c.bundle_id = b.id) AS concepts
		FROM memory_bundles b ORDER BY b.slug`)
	if err != nil {
		return nil, fmt.Errorf("list bundles: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[BundleWithCount])
	return out, opErr("list bundles", err)
}

// Concept is one stored OKF concept.
type Concept struct {
	ID             int64      `db:"id"`
	BundleID       string     `db:"bundle_id"`
	Path           string     `db:"path"`
	Type           string     `db:"type"`
	Title          string     `db:"title"`
	Description    string     `db:"description"`
	Tags           []string   `db:"tags"`
	Status         string     `db:"status"`
	StaleAfter     *time.Time `db:"stale_after"`
	StaleMalformed bool       `db:"stale_malformed"`
	SupersededBy   string     `db:"superseded_by"`
	TrustTier      string     `db:"trust_tier"`
	Frontmatter    []byte     `db:"frontmatter"`
	Body           string     `db:"body"`
	Content        string     `db:"content"`
	ContentHash    string     `db:"content_hash"`
	Version        int        `db:"version"`
	CreatedBy      string     `db:"created_by"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
}

const conceptColumns = `id AS id, bundle_id AS bundle_id, path AS path, type AS type, title AS title,
	description AS description, tags AS tags, status AS status, stale_after AS stale_after,
	stale_malformed AS stale_malformed, superseded_by AS superseded_by, trust_tier AS trust_tier,
	frontmatter AS frontmatter, body AS body, content AS content, content_hash AS content_hash,
	version AS version, created_by AS created_by, created_at AS created_at, updated_at AS updated_at`

// UpsertConceptResult tells what UpsertConcept did.
type UpsertConceptResult struct {
	ID      int64 `json:"id"`
	Changed bool  `json:"changed"`
	Version int   `json:"version"`
	// Created is true when the concept did not exist before the write.
	Created bool `json:"created"`
}

// WriteOptions is what a concept write is made conditional on, and what it
// records with itself. The zero value is an unconditional write that records
// nothing here (the import's way): every condition is checked in the
// transaction of the write itself, under the row lock, so two writers that
// read the same version cannot both pass.
type WriteOptions struct {
	// ExpectedVersion, when positive, must be the stored version of the
	// concept — the version the caller had read. A concept at another
	// version is a VersionConflictError; so is one that does not exist yet.
	ExpectedVersion int
	// MustNotExist makes the write a creation only: a concept that is
	// already there refuses it with a VersionConflictError whose Stored is
	// the version it is at, whatever the content. Checked under the row
	// lock, like the version.
	MustNotExist bool
	// ExceptLeaseOf is the token a task transition belongs to. While a lease
	// row of another token sits on the concept, the write is refused with
	// ErrLeaseHeld: the transition's claim was taken over after its holder
	// last looked. Only a write that changes content is refused: an
	// unchanged one writes nothing.
	ExceptLeaseOf string
	// AnyLeaseRefuses refuses the write while a live lease sits on the
	// concept, whoever holds it: the janitor's rule, and the rule the service
	// gives a writer that carries no token of its own — such a writer holds
	// no lease, so no lease is its own. A lease that ran out does not refuse
	// it: the task is free, as it is to a claim. ExceptLeaseOf counts rows
	// instead (leaseGuard).
	AnyLeaseRefuses bool
	// Audit, when set, is the row the write records with itself, in the same
	// transaction: a change the feed shows is never without its row, and a
	// row that cannot be written takes the write back with it.
	Audit *AuditRow
}

// AuditRow is the row a write records with itself, in the write's
// transaction — the change feed reads the audit log, so a write and its row
// commit together or not at all. The detail holds identifiers only. A
// concept write adds created, changed, version (the version after the
// write) and the content hash; Extra adds what the caller knows — which
// section an edit touched, never its text.
type AuditRow struct {
	// TokenID is the calling token's id, "" for none.
	TokenID string
	// Actor is who the row names.
	Actor string
	// Action is the row's action: "concept.put", "task.claim", "bundle.delete", …
	Action string
	// Extra holds identifiers to add to the detail.
	Extra map[string]any
}

// auditLock is taken by every write of an audit row, in the write's
// transaction and immediately before the insert. The lock is held until
// commit, so ids are handed out in commit order: a row with a higher id is
// never committed while one with a lower id is still in flight, and a
// reader's `id > since` is exact — a change is never committed under an id
// a client has moved past already. The row is written as the last
// statement of its write (a concept write writes the chunks and the edges
// first), so what the lock serializes is an insert and a commit.
const auditLock = `SELECT pg_advisory_xact_lock(hashtext('capsa:audit'))`

// lockAudit takes the audit lock in the transaction.
func lockAudit(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, auditLock); err != nil {
		return mapErr(err)
	}
	return nil
}

// insertAudit writes an audit row in the transaction of the write it
// records — under the audit lock, taken here, right before the insert.
func insertAudit(ctx context.Context, tx pgx.Tx, a AuditRow, bundleID, conceptPath string, detail map[string]any) error {
	raw, err := json.Marshal(detail) //nolint:errchkjson // identifiers, counts and time values
	if err != nil {
		return fmt.Errorf("audit detail: %w", err) // not a statement: what failed is named
	}
	if err := lockAudit(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO memory_audit_log (token_id, actor, action, bundle_id, path, detail)
		VALUES ($1::uuid, $2, $3, $4::uuid, $5, $6::jsonb)`,
		nullIfEmpty(a.TokenID), a.Actor, a.Action, nullIfEmpty(bundleID), conceptPath, raw); err != nil {
		return mapErr(err)
	}
	return nil
}

// ErrVersionConflict marks a write refused because the concept is not at the
// version the caller had read.
var ErrVersionConflict = errors.New("capsa: version conflict")

// VersionConflictError says which version the concept is at instead of the
// one the caller expected. For a concept that does not exist, Stored is 0
// and the error is also ErrNotFound: it says the concept is missing and
// that the expected version was wrong, and a transport may answer either.
// For a concept that was created while the write was on its way, Stored is
// 1 and the text says so.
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

// UpsertConcept inserts the concept, or — when its content hash changed —
// stores a new version of it; unchanged content is left alone. The actor is
// recorded on the version row. It is UpsertConceptIf with no condition.
func (r *Repo) UpsertConcept(ctx context.Context, c *Concept, actor string) (UpsertConceptResult, error) {
	return r.UpsertConceptIf(ctx, c, actor, WriteOptions{})
}

// UpsertConceptIfVersion is UpsertConcept for a caller that has read the
// concept: a positive expectedVersion must be the stored one, and zero
// means the concept must not exist yet — each is a VersionConflictError
// otherwise.
func (r *Repo) UpsertConceptIfVersion(ctx context.Context, c *Concept, actor string, expectedVersion int) (UpsertConceptResult, error) {
	return r.UpsertConceptIf(ctx, c, actor, WriteOptions{ExpectedVersion: expectedVersion, MustNotExist: expectedVersion == 0})
}

// UpsertConceptIf is UpsertConcept under WriteOptions. A write of unchanged
// content at or past the version the caller read is a no-op: the content it
// sent is what is stored — its own write, landed, whose answer was lost —
// and it is answered as a success that changed nothing. Unchanged content
// below the expected version is a conflict, as is changed content at any
// other version: the version is compared under the row lock.
func (r *Repo) UpsertConceptIf(ctx context.Context, c *Concept, actor string, o WriteOptions) (UpsertConceptResult, error) {
	var res UpsertConceptResult
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		if res, err = r.conceptWrite(ctx, tx, c, actor, o); err != nil {
			return err
		}
		if o.Audit != nil {
			return r.conceptAudit(ctx, tx, *o.Audit, c, res)
		}
		return nil
	})
	if err != nil {
		if isAnswer(err) {
			return UpsertConceptResult{}, err // a conflict, a lease, a missing row: worded already
		}
		return UpsertConceptResult{}, fmt.Errorf("upsert concept: %w", err)
	}
	return res, nil
}

// conceptWrite is the concept write itself, in the transaction given: the
// row read under its lock, the conditions checked, the version row stored.
// Not the audit row — that is the write's last statement and the caller's
// to write: UpsertConceptIf writes it right here; a write with more to
// store after the concept (a skill's files) stores that first and the row
// last.
func (r *Repo) conceptWrite(ctx context.Context, tx pgx.Tx, c *Concept, actor string, o WriteOptions) (UpsertConceptResult, error) {
	var (
		id      int64
		hash    string
		version int
	)
	err := tx.QueryRow(ctx, `SELECT id AS id, content_hash AS content_hash, version AS version
		FROM memory_concepts WHERE bundle_id = $1::uuid AND path = $2 FOR UPDATE`, c.BundleID, c.Path).
		Scan(&id, &hash, &version)
	created := errors.Is(err, pgx.ErrNoRows)
	switch {
	case created:
		if o.ExpectedVersion > 0 {
			return UpsertConceptResult{}, &VersionConflictError{Path: c.Path, Expected: o.ExpectedVersion}
		}
		rows, qerr := tx.Query(ctx, `INSERT INTO memory_concepts (bundle_id, path, type, title, description, tags,
			status, stale_after, stale_malformed, superseded_by, trust_tier, frontmatter, body, content,
			content_hash, created_by)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			RETURNING id AS id, version AS version`,
			c.BundleID, c.Path, c.Type, c.Title, c.Description, toArray(c.Tags), c.Status, c.StaleAfter,
			c.StaleMalformed, c.SupersededBy, c.TrustTier, string(c.Frontmatter), c.Body, c.Content, c.ContentHash, actor)
		if qerr != nil {
			if isDuplicateKey(qerr) {
				return UpsertConceptResult{}, createdMeanwhile(c, o)
			}
			return UpsertConceptResult{}, mapErr(qerr)
		}
		inserted, cerr := pgx.CollectOneRow(rows, pgx.RowToStructByName[struct {
			ID      int64 `db:"id"`
			Version int   `db:"version"`
		}])
		if cerr != nil {
			return UpsertConceptResult{}, mapErr(cerr)
		}
		id, version = inserted.ID, inserted.Version
	case err != nil:
		return UpsertConceptResult{}, mapErr(err)
	case o.MustNotExist:
		return UpsertConceptResult{}, &VersionConflictError{Path: c.Path, Stored: version, MustNotExist: true}
	case hash == c.ContentHash && atOrPast(version, o.ExpectedVersion):
		// Unchanged, at or past the version read: nothing to write,
		// whatever the lease.
	case o.ExpectedVersion > 0 && version != o.ExpectedVersion:
		return UpsertConceptResult{}, &VersionConflictError{Path: c.Path, Stored: version, Expected: o.ExpectedVersion}
	default:
		stored := version
		version++
		// The guard's clause and its two parameters exist only under a guard.
		stmt := `UPDATE memory_concepts SET type = $3, title = $4, description = $5, tags = $6,
			status = $7, stale_after = $8, stale_malformed = $9, superseded_by = $10, trust_tier = $11,
			frontmatter = $12, body = $13, content = $14, content_hash = $15, version = $16, updated_at = now()
			WHERE id = $1 AND $2::uuid = bundle_id AND version = $17`
		args := []any{id, c.BundleID, c.Type, c.Title, c.Description, toArray(c.Tags), c.Status, c.StaleAfter,
			c.StaleMalformed, c.SupersededBy, c.TrustTier, string(c.Frontmatter), c.Body, c.Content, c.ContentHash, version, stored}
		if o.ExceptLeaseOf != "" || o.AnyLeaseRefuses {
			stmt += leaseGuard
			args = append(args, nullIfEmpty(o.ExceptLeaseOf), o.AnyLeaseRefuses)
		}
		ct, uerr := tx.Exec(ctx, stmt, args...)
		if uerr != nil {
			return UpsertConceptResult{}, mapErr(uerr)
		}
		if ct.RowsAffected() == 0 {
			return UpsertConceptResult{}, ErrLeaseHeld // the version was compared under the lock: only the lease can refuse
		}
	}
	res := UpsertConceptResult{ID: id, Changed: created || hash != c.ContentHash, Version: version, Created: created}
	if res.Changed {
		if _, ierr := tx.Exec(ctx, `INSERT INTO memory_concept_versions (concept_id, version, content, content_hash, actor)
			VALUES ($1, $2, $3, $4, $5)`, id, version, c.Content, c.ContentHash, actor); ierr != nil {
			return UpsertConceptResult{}, mapErr(ierr)
		}
	}
	return res, nil
}

// createdMeanwhile is the answer to a first write whose insert met the
// row of another first write of the path, committed between this one's
// read and its insert (the unique key said so): a conflict the caller can
// act on, not a database error. A create-only write gets the wording it
// would have had seeing the row; an unconditional one is asked to read the
// concept and decide.
func createdMeanwhile(c *Concept, o WriteOptions) error {
	return &VersionConflictError{Path: c.Path, Stored: 1, Expected: o.ExpectedVersion, MustNotExist: o.MustNotExist, meanwhile: !o.MustNotExist}
}

// atOrPast says whether a stored version is at or past the one the caller
// read — the version it expected, when it expected one: then a write of
// unchanged content is the caller's own, landed.
func atOrPast(stored, expected int) bool {
	return expected <= 0 || stored >= expected
}

// leaseGuard closes the UPDATE of a guarded concept write ($18: the token
// whose transition it is, $19: the rule without a token, any live lease).
// The two rules count different things on purpose. A token's rule counts
// lease rows: one that ran out still names its holder until someone takes
// the task over or the janitor releases it, and another token's put waits
// for that rather than stepping over the holder's late work — a token that
// wants the task claims it. The rule without a token counts live leases:
// the janitor writes only after it removed the rows that ran out, and a
// writer that cannot claim — the import, the CLI's lint fix — writes a task
// whose lease ran out as the free task it is. The database's clock decides
// when a lease has run out, as it does for a claim. Journal 021 is the record.
const leaseGuard = ` AND NOT EXISTS (SELECT 1 FROM memory_task_leases l WHERE l.concept_id = memory_concepts.id
	AND (CASE WHEN $19::boolean THEN l.lease_until > now() ELSE l.token_id IS DISTINCT FROM $18::uuid END))`

// conceptAudit records a concept write in the audit log, inside the write's
// transaction. The detail is identifiers only: created, changed, the version
// after the write and the content hash, plus what the caller adds.
func (r *Repo) conceptAudit(ctx context.Context, tx pgx.Tx, a AuditRow, c *Concept, res UpsertConceptResult) error {
	detail := make(map[string]any, len(a.Extra)+4)
	maps.Copy(detail, a.Extra)
	detail["created"] = res.Created
	detail["changed"] = res.Changed
	detail["version"] = res.Version
	detail["hash"] = c.ContentHash
	return insertAudit(ctx, tx, a, c.BundleID, c.Path, detail)
}

// WriteAudit is conceptAudit for a write that has more to do after the
// concept: PutConcept stores the concept with no audit option, then the
// chunks and the edges, and calls this as its last statement — so the audit
// lock, taken here, is held for an insert and a commit and nothing else.
// It runs in the repository's transaction (the one an InTx opened).
func (r *Repo) WriteAudit(ctx context.Context, a AuditRow, c *Concept, res UpsertConceptResult) error {
	return r.withTx(ctx, func(tx pgx.Tx) error { return r.conceptAudit(ctx, tx, a, c, res) })
}

// openConcept reads a concept row's text columns: a value 0.1.0 sealed is
// opened with the concept's AAD, a plaintext one is read as it is.
func (r *Repo) openConcept(c *Concept) error {
	row := conceptAAD(c.BundleID, c.Path)
	var err error
	if c.Title, err = r.open(c.Title, row+"title"); err != nil {
		return err
	}
	if c.Description, err = r.open(c.Description, row+"description"); err != nil {
		return err
	}
	if c.Frontmatter, err = r.box.OpenJSON(c.Frontmatter, row+"frontmatter"); err != nil {
		return err
	}
	if c.Body, err = r.open(c.Body, row+"body"); err != nil {
		return err
	}
	c.Content, err = r.open(c.Content, row+"content")
	return err
}

// GetConcept returns the concept by bundle and path.
func (r *Repo) GetConcept(ctx context.Context, bundleID, path string) (*Concept, error) {
	return r.readConcept(ctx, `SELECT `+conceptColumns+` FROM memory_concepts
		WHERE bundle_id = $1::uuid AND path = $2`, bundleID, path)
}

// ConceptForUpdate is GetConcept under the row lock, in the repository's
// transaction: what a write reads about the concept it is about to store,
// so that what it decides on — the type it overwrites, the lease that sits
// on it, the verification events it keeps — is what the write meets.
// ErrNotFound for a concept that is not there yet.
func (r *Repo) ConceptForUpdate(ctx context.Context, bundleID, path string) (*Concept, error) {
	return r.readConcept(ctx, `SELECT `+conceptColumns+` FROM memory_concepts
		WHERE bundle_id = $1::uuid AND path = $2 FOR UPDATE`, bundleID, path)
}

// readConcept runs a concept listing statement and opens the row it
// returns.
func (r *Repo) readConcept(ctx context.Context, stmt string, args ...any) (*Concept, error) {
	rows, err := r.conn().Query(ctx, stmt, args...)
	if err != nil {
		return nil, opErr("get concept", err)
	}
	c, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Concept])
	if err != nil {
		return nil, opErr("get concept", err)
	}
	if err := r.openConcept(&c); err != nil {
		return nil, err
	}
	return &c, nil
}

// ConceptSummary is a listing entry.
type ConceptSummary struct {
	BundleID    string    `db:"bundle_id" json:"bundle_id"`
	Path        string    `db:"path" json:"path"`
	Type        string    `db:"type" json:"type"`
	Title       string    `db:"title" json:"title"`
	Description string    `db:"description" json:"description"`
	Status      string    `db:"status" json:"status"`
	Version     int       `db:"version" json:"version"`
	UpdatedAt   time.Time `db:"updated_at" json:"updated_at"`
}

// ListConcepts lists the concepts of a bundle under a path prefix, in path
// order. Not-current concepts (deprecated, unknown status) are listed only
// on request.
func (r *Repo) ListConcepts(ctx context.Context, bundleID, prefix string, includeNotCurrent bool) ([]ConceptSummary, error) {
	return r.ListConceptsPage(ctx, bundleID, prefix, "", 0, includeNotCurrent)
}

// ListConceptsPage lists up to limit concepts of a bundle whose path is under
// prefix and comes after after, in path order; a limit of 0 means no limit.
// Not-current concepts are listed only on request.
func (r *Repo) ListConceptsPage(ctx context.Context, bundleID, prefix, after string, limit int, includeNotCurrent bool) ([]ConceptSummary, error) {
	// LIMIT NULL is no limit; LIMIT 0 would select nothing.
	rows, err := r.conn().Query(ctx, `SELECT bundle_id AS bundle_id, path AS path, type AS type, title AS title,
		description AS description, status AS status, version AS version, updated_at AS updated_at
		FROM memory_concepts
		WHERE bundle_id = $1::uuid AND path LIKE $2 AND path > $3 AND ($4 OR status IN ('draft', 'stable'))
		ORDER BY path LIMIT $5`, bundleID, escapeLike(prefix)+"%", after, includeNotCurrent, nullIfZero(limit))
	if err != nil {
		return nil, fmt.Errorf("list concepts: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[ConceptSummary])
	if err != nil {
		return nil, fmt.Errorf("list concepts: %w", mapErr(err))
	}
	if err := r.openSummaries(out); err != nil {
		return nil, err
	}
	return out, nil
}

// nullIfZero is a limit for a LIMIT clause: NULL (no limit) when zero.
func nullIfZero(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// openSummaries reads the concept columns of a listing: a value 0.1.0 sealed
// is opened with the concept's AAD, a plaintext one is read as it is.
func (r *Repo) openSummaries(out []ConceptSummary) error {
	for i := range out {
		row := conceptAAD(out[i].BundleID, out[i].Path)
		var err error
		if out[i].Title, err = r.open(out[i].Title, row+"title"); err != nil {
			return err
		}
		if out[i].Description, err = r.open(out[i].Description, row+"description"); err != nil {
			return err
		}
	}
	return nil
}

// DeleteConceptsNotIn removes the concepts of the bundle whose path is not
// in paths (an import of a bundle that lost files), except a task a live
// lease sits on: a claimed task is its holder's, and an import does not
// delete it (docs/tasks-skills.md §3). Returns how many went and how many
// were kept for a lease. With an audit row, each deleted concept gets one
// (action, bundle, path and the version it had) in the same statement: a
// client of the change feed can drop what it cached, and a deleted concept
// is never without its row. Only the named bundle's concepts are touched,
// whatever their path. The lease is looked at in the statement that
// deletes, on its own snapshot: a claim the import read before is seen, and
// a claim that lands while the statement holds the row finds the row gone.
func (r *Repo) DeleteConceptsNotIn(ctx context.Context, bundleID string, paths []string, audit *AuditRow) (gone, kept int64, err error) {
	// candidates: the concepts the directory no longer names. gone: those of
	// them no live lease holds, deleted. kept: those a live lease holds — the
	// set the delete left behind, read on the statement's one snapshot (the
	// delete's own rows stay visible to it, so the survivors are not counted
	// from the table).
	const candidates = `candidates AS (
		SELECT c.id AS id FROM memory_concepts c
		WHERE c.bundle_id = $1::uuid AND NOT (c.path = ANY($2::text[]))
	)`
	const goneCTE = `gone AS (
		DELETE FROM memory_concepts WHERE id IN (SELECT id FROM candidates)
			AND NOT EXISTS (SELECT 1 FROM memory_task_leases l WHERE l.concept_id = memory_concepts.id AND l.lease_until > now())
		RETURNING path, version
	)`
	const counts = `SELECT (SELECT count(*) FROM gone) AS gone,
		(SELECT count(*) FROM candidates c WHERE EXISTS (
			SELECT 1 FROM memory_task_leases l WHERE l.concept_id = c.id AND l.lease_until > now())) AS kept`
	stmt := `WITH ` + candidates + `, ` + goneCTE + counts
	args := []any{bundleID, toArray(paths)}
	if audit != nil {
		stmt = `WITH ` + candidates + `, ` + goneCTE + `, logged AS (
			INSERT INTO memory_audit_log (token_id, actor, action, bundle_id, path, detail)
			SELECT $3::uuid, $4, $5, $1::uuid, gone.path,
				json_build_object('deleted', true, 'version', gone.version, 'changed', true)
			FROM gone RETURNING 1
		) ` + counts
		args = append(args, nullIfEmpty(audit.TokenID), audit.Actor, audit.Action)
	}
	// In a transaction, so that the lock the audit insert takes is held
	// until commit: the delete and its rows are one statement.
	err = r.withTx(ctx, func(tx pgx.Tx) error {
		if audit != nil {
			if err := lockAudit(ctx, tx); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, stmt, args...)
		if err != nil {
			return mapErr(err)
		}
		n, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[struct {
			Gone int64 `db:"gone"`
			Kept int64 `db:"kept"`
		}])
		if err != nil {
			return mapErr(err)
		}
		gone, kept = n.Gone, n.Kept
		return nil
	})
	if err != nil {
		return 0, 0, fmt.Errorf("delete missing concepts: %w", err)
	}
	return gone, kept, nil
}

// Version is one stored version of a concept.
type Version struct {
	Version     int       `db:"version" json:"version"`
	Content     string    `db:"content" json:"content"`
	ContentHash string    `db:"content_hash" json:"content_hash"`
	Actor       string    `db:"actor" json:"actor"`
	CreatedAt   time.Time `db:"created_at" json:"created_at"`
}

// ListVersions lists the versions of a concept, newest first.
func (r *Repo) ListVersions(ctx context.Context, conceptID int64) ([]Version, error) {
	rows, err := r.conn().Query(ctx, `SELECT version AS version, content AS content, content_hash AS content_hash,
		actor AS actor, created_at AS created_at FROM memory_concept_versions
		WHERE concept_id = $1 ORDER BY version DESC`, conceptID)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Version])
	if err != nil {
		return nil, opErr("list versions", err)
	}
	for i := range out {
		if out[i].Content, err = r.open(out[i].Content, versionAAD(conceptID, out[i].Version)+"content"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ChunkInput is a chunk to store; its embedding comes later.
type ChunkInput struct {
	Ord     int
	Heading string
	Text    string
}

// ReplaceChunks makes chunks the concept's chunks, keeping what did not
// change. A stored chunk whose (heading, text) is one of the new ones keeps
// its row — and its embedding — at its new place when the place moved; the
// rows no longer matched are deleted, and the new chunks are inserted
// pending. So an edit of one section re-embeds that section's chunks and
// not the whole concept, and an unchanged chunk is never without its
// vector while the provider answers. The match is on content: a chunk's
// place (ord) shifts when a section before it grows or shrinks.
func (r *Repo) ReplaceChunks(ctx context.Context, conceptID int64, chunks []ChunkInput) error {
	stored, err := r.storedChunks(ctx, conceptID)
	if err != nil {
		return err
	}
	// kept[i] is the stored row of new chunk i, -1 when it is new. A row is
	// taken once; the same place wins over a row with a vector, which wins
	// over any other.
	kept := make([]int, len(chunks))
	used := make([]bool, len(stored))
	for i, c := range chunks {
		kept[i] = -1
		best, bestScore := -1, -1
		for j, s := range stored {
			if used[j] || s.Heading != c.Heading || s.Text != c.Text {
				continue
			}
			score := 0
			switch {
			case s.Ord == c.Ord:
				score = 2 // the same place
			case s.HasVec:
				score = 1 // another place, a vector to keep
			}
			if score > bestScore {
				best, bestScore = j, score
			}
		}
		if best >= 0 {
			kept[i], used[best] = best, true
		}
	}
	err = r.withTx(ctx, func(tx pgx.Tx) error {
		// A kept row that moves goes to a temporary negative place first:
		// its new place may be held, until the delete, by a row that goes.
		moved := &pgx.Batch{}
		for i, c := range chunks {
			j := kept[i]
			if j < 0 || stored[j].Ord == c.Ord {
				continue
			}
			moved.Queue(`UPDATE memory_chunks SET ord = $2, heading = $3, text = $4, tsv = `+r.chunkTSVAt(5)+`, tsv_version = $8, tsv_config = $9 WHERE id = $1`,
				stored[j].ID, -c.Ord-1, c.Heading, c.Text, c.Heading, c.Text, bigramVector(c.Heading, c.Text), tsvShape, r.ftsConfig)
		}
		if err := tx.SendBatch(ctx, moved).Close(); err != nil {
			return mapErr(err)
		}
		var gone []int64
		for j, s := range stored {
			if !used[j] {
				gone = append(gone, s.ID)
			}
		}
		if len(gone) > 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM memory_chunks WHERE id = ANY($1::bigint[])`, gone); err != nil {
				return mapErr(err)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE memory_chunks SET ord = -ord - 1 WHERE concept_id = $1 AND ord < 0`, conceptID); err != nil {
			return mapErr(err)
		}
		fresh := &pgx.Batch{}
		for i, c := range chunks {
			if kept[i] >= 0 {
				continue
			}
			fresh.Queue(`INSERT INTO memory_chunks (concept_id, ord, heading, text, tsv, tsv_version, tsv_config) VALUES ($1, $2, $3, $4, `+r.chunkTSVAt(5)+`, $8, $9)`,
				conceptID, c.Ord, c.Heading, c.Text, c.Heading, c.Text, bigramVector(c.Heading, c.Text), tsvShape, r.ftsConfig)
		}
		if err := tx.SendBatch(ctx, fresh).Close(); err != nil {
			return mapErr(err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("replace chunks: %w", err)
	}
	return nil
}

// storedChunk is a chunk row as the diff reads it: opened, and whether it
// has a vector.
type storedChunk struct {
	ID      int64  `db:"id"`
	Ord     int    `db:"ord"`
	HasVec  bool   `db:"has_vec"`
	Heading string `db:"heading"`
	Text    string `db:"text"`
}

// storedChunks reads a concept's chunk rows in place order, opened.
func (r *Repo) storedChunks(ctx context.Context, conceptID int64) ([]storedChunk, error) {
	rows, err := r.conn().Query(ctx, `SELECT id AS id, ord AS ord, heading AS heading, text AS text,
		embedding IS NOT NULL AS has_vec FROM memory_chunks WHERE concept_id = $1 ORDER BY ord`, conceptID)
	if err != nil {
		return nil, fmt.Errorf("replace chunks: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[storedChunk])
	if err != nil {
		return nil, opErr("replace chunks", err)
	}
	for i := range out {
		aad := chunkAAD(conceptID, out[i].Ord)
		if out[i].Heading, err = r.open(out[i].Heading, aad+"heading"); err != nil {
			return nil, err
		}
		if out[i].Text, err = r.open(out[i].Text, aad+"text"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SetChunkEmbeddings stores the embedding of each (ord) of a concept,
// version being the one the chunks were cut from (PendingChunk.Version) and
// model the provider's name — the vector's identity, recorded with it
// (memory_chunks.embedding_model) — and returns how many it stored. A
// vector lands only on a chunk of the concept's current version that is
// pending for this model: one with no vector, or one another model made
// (which is how a stale vector is made again). A write that moved the
// concept on makes a late answer a no-op, and a vector this model already
// made is never written over, so one text's vector is never stored under
// another text. Every vector is checked before anything is written:
// pgvector refuses NaN, and one bad vector would fail the whole batch —
// the failure would then look like "nothing found" on every later search.
func (r *Repo) SetChunkEmbeddings(ctx context.Context, conceptID int64, version int, model string, ords []int, vecs [][]float32) (int, error) {
	if len(ords) != len(vecs) {
		return 0, fmt.Errorf("store embeddings: %d ords for %d vectors", len(ords), len(vecs))
	}
	for i, ord := range ords {
		if !validVector(vecs[i]) {
			return 0, fmt.Errorf("store embeddings: chunk %d has an unusable vector (length %d, NaN, Inf or all zero)", ord, len(vecs[i]))
		}
	}
	batch := &pgx.Batch{}
	for i, ord := range ords {
		batch.Queue(`UPDATE memory_chunks k SET embedding = $3::halfvec, embedding_model = $5 FROM memory_concepts c
			WHERE c.id = k.concept_id AND k.concept_id = $1 AND k.ord = $2 AND c.version = $4 AND `+pendingOfSQL,
			conceptID, ord, vectorLiteral(vecs[i]), version, model, model)
	}
	results := r.conn().SendBatch(ctx, batch)
	stored := 0
	for range ords {
		tag, err := results.Exec()
		if err != nil {
			_ = results.Close()
			return stored, fmt.Errorf("store embeddings: %w", mapErr(err))
		}
		stored += int(tag.RowsAffected())
	}
	if err := results.Close(); err != nil {
		return stored, fmt.Errorf("store embeddings: %w", mapErr(err))
	}
	return stored, nil
}

// PendingChunk is a stored chunk without an embedding.
type PendingChunk struct {
	ConceptID int64 `db:"concept_id"`
	Ord       int   `db:"ord"`
	// Path is the concept's: what a log line may name when a chunk stays
	// pending — the chunk's text never reaches one.
	Path    string `db:"path"`
	Heading string `db:"heading"`
	Text    string `db:"text"`
	// Version is the concept's version the chunk was cut from: the vector
	// is stored under it (SetChunkEmbeddings), and only while it is still
	// the concept's.
	Version int `db:"version"`
}

// pendingChunkColumns is the listing of the pending chunks, with the
// version of the concept each belongs to.
const pendingChunkColumns = `k.concept_id AS concept_id, k.ord AS ord, c.path AS path, k.heading AS heading, k.text AS text,
	c.version AS version`

// pendingOfSQL is pendingSQL with the model in $6 (the parameter the
// embedding write has free).
const pendingOfSQL = `(k.embedding IS NULL OR ($6::text <> '' AND k.embedding_model IS DISTINCT FROM $6::text))`

// pendingSQL is what makes a chunk pending for a provider named model: no
// vector, or a vector another model made — or one of no recorded model
// (NULL), which is ranked as if the configured model made it and is made
// again so that the model is recorded. With no model named — the instance
// has no provider — only a missing vector counts: every model's vector is
// as good as any other's to nobody.
const pendingSQL = `(k.embedding IS NULL OR ($1::text <> '' AND k.embedding_model IS DISTINCT FROM $1::text))`

// ListPendingChunks returns up to limit chunks that are pending for model —
// no vector, or one made by another model — oldest concept first: the
// worker's and `capsa index`'s work, which after a model switch is the
// whole corpus again.
func (r *Repo) ListPendingChunks(ctx context.Context, limit int, model string) ([]PendingChunk, error) {
	return r.ListPendingChunksAfter(ctx, limit, model, ChunkKey{})
}

// ChunkKey is a chunk's place in the listing of pending chunks: its
// concept and its ordinal there.
type ChunkKey struct {
	ConceptID int64
	Ord       int
}

// ListPendingChunksAfter is ListPendingChunks from after key on, in the
// listing's order. A pass over the chunks resumes after the last one it
// took, so a chunk the provider refused — still pending — is left behind
// the pass and tried again by the next, not all through this one. The zero
// key is the beginning.
func (r *Repo) ListPendingChunksAfter(ctx context.Context, limit int, model string, after ChunkKey) ([]PendingChunk, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+pendingChunkColumns+`
		FROM memory_chunks k JOIN memory_concepts c ON c.id = k.concept_id
		WHERE `+pendingSQL+` AND (k.concept_id, k.ord) > ($3::bigint, $4::int)
		ORDER BY k.concept_id, k.ord LIMIT $2`, model, limit, after.ConceptID, after.Ord)
	if err != nil {
		return nil, fmt.Errorf("list pending chunks: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[PendingChunk])
	if err != nil {
		return nil, opErr("list pending chunks", err)
	}
	if err := r.openPending(out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListPendingChunksOf returns the chunks of one concept that are pending for
// model — no vector, or one another model made — in order: what a write of
// that concept embeds at once. It reads that concept's rows only — the
// indexer's listing (ListPendingChunks) is the whole installation's, and a
// put that read it opened every pending chunk of every concept to find its own.
func (r *Repo) ListPendingChunksOf(ctx context.Context, conceptID int64, model string) ([]PendingChunk, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+pendingChunkColumns+`
		FROM memory_chunks k JOIN memory_concepts c ON c.id = k.concept_id
		WHERE k.concept_id = $2 AND `+pendingSQL+` ORDER BY k.ord`, model, conceptID)
	if err != nil {
		return nil, fmt.Errorf("list pending chunks: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[PendingChunk])
	if err != nil {
		return nil, opErr("list pending chunks", err)
	}
	if err := r.openPending(out); err != nil {
		return nil, err
	}
	return out, nil
}

// openPending reads the chunk texts the indexer embeds: a value 0.1.0 sealed
// is opened, and the embedding provider gets plaintext.
func (r *Repo) openPending(out []PendingChunk) error {
	for i := range out {
		row := chunkAAD(out[i].ConceptID, out[i].Ord)
		var err error
		if out[i].Heading, err = r.open(out[i].Heading, row+"heading"); err != nil {
			return err
		}
		if out[i].Text, err = r.open(out[i].Text, row+"text"); err != nil {
			return err
		}
	}
	return nil
}

// EdgeInput is a bundle-graph edge between two concepts, by path.
type EdgeInput struct {
	Src  string
	Dst  string
	Kind string
}

// LockBundle takes the bundle's row lock in the repository's transaction.
// A rebuild of a bundle's edges takes it before it reads a single concept:
// two rebuilds then run one after the other, and the second reads what the
// first committed. Without it a rebuild that read before another's commit
// and wrote after it put back the links the other had removed — the
// whole-bundle replace cannot tell a stale row from a fresh one. A put and
// a bundle's import hold this lock from their first statement (the bundle's
// upsert updates the row), so for them the call is a no-op; the paths that
// resolve the bundle outside their transaction need it.
func (r *Repo) LockBundle(ctx context.Context, bundleID string) error {
	if _, err := r.conn().Exec(ctx, `SELECT id FROM memory_bundles WHERE id = $1::uuid FOR UPDATE`, bundleID); err != nil {
		return fmt.Errorf("lock bundle: %w", mapErr(err))
	}
	return nil
}

// ReplaceEdges stores the bundle graph of a bundle, replacing the previous
// one. Edges whose ends are not both concepts of the bundle are dropped.
func (r *Repo) ReplaceEdges(ctx context.Context, bundleID string, edges []EdgeInput) error {
	if _, err := r.conn().Exec(ctx, `DELETE FROM memory_edges WHERE bundle_id = $1::uuid`, bundleID); err != nil {
		return fmt.Errorf("delete edges: %w", mapErr(err))
	}
	if len(edges) == 0 {
		return nil
	}
	srcs, dsts, kinds := make([]string, len(edges)), make([]string, len(edges)), make([]string, len(edges))
	for i, e := range edges {
		srcs[i], dsts[i], kinds[i] = e.Src, e.Dst, e.Kind
	}
	_, err := r.conn().Exec(ctx, `INSERT INTO memory_edges (bundle_id, src_id, dst_id, kind)
		SELECT $1::uuid, s.id, d.id, e.kind
		FROM unnest($2::text[], $3::text[], $4::text[]) AS e(src, dst, kind)
		JOIN memory_concepts s ON s.bundle_id = $1::uuid AND s.path = e.src
		JOIN memory_concepts d ON d.bundle_id = $1::uuid AND d.path = e.dst
		ON CONFLICT DO NOTHING`, bundleID, srcs, dsts, kinds)
	if err != nil {
		return fmt.Errorf("insert edges: %w", mapErr(err))
	}
	return nil
}

// Neighbor is a concept one edge away.
type Neighbor struct {
	Path string `db:"path" json:"path"`
	Kind string `db:"kind" json:"kind"`
	Out  bool   `db:"out" json:"out"`
}

// ListNeighbors returns the concepts linked to and from a concept.
func (r *Repo) ListNeighbors(ctx context.Context, conceptID int64) ([]Neighbor, error) {
	rows, err := r.conn().Query(ctx, `SELECT c.path AS path, e.kind AS kind, true AS out
		FROM memory_edges e JOIN memory_concepts c ON c.id = e.dst_id WHERE e.src_id = $1
		UNION
		SELECT c.path AS path, e.kind AS kind, false AS out
		FROM memory_edges e JOIN memory_concepts c ON c.id = e.src_id WHERE e.dst_id = $1
		ORDER BY path`, conceptID)
	if err != nil {
		return nil, fmt.Errorf("list neighbors: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Neighbor])
	return out, opErr("list neighbors", err)
}

// InsertEpisode stores a raw memory and, when audit is given, records its
// row in the same transaction.
func (r *Repo) InsertEpisode(ctx context.Context, bundleID, content, actor string, audit *AuditRow) (int64, error) {
	var id int64
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO memory_episodes (bundle_id, content, actor) VALUES ($1::uuid, $2, $3)
			RETURNING id AS id`, bundleID, content, actor).Scan(&id); err != nil {
			return fmt.Errorf("insert episode: %w", mapErr(err))
		}
		if audit != nil {
			return insertAudit(ctx, tx, *audit, bundleID, "", detailOfExtra(audit.Extra))
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Episode is a stored raw memory.
type Episode struct {
	ID         int64     `db:"id" json:"id"`
	Content    string    `db:"content" json:"content"`
	Actor      string    `db:"actor" json:"actor"`
	HappenedAt time.Time `db:"happened_at" json:"happened_at"`
}

// ListEpisodes returns the newest episodes of a bundle.
func (r *Repo) ListEpisodes(ctx context.Context, bundleID string, limit int) ([]Episode, error) {
	rows, err := r.conn().Query(ctx, `SELECT id AS id, content AS content, actor AS actor, happened_at AS happened_at
		FROM memory_episodes WHERE bundle_id = $1::uuid ORDER BY id DESC LIMIT $2`, bundleID, limit)
	if err != nil {
		return nil, fmt.Errorf("list episodes: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Episode])
	if err != nil {
		return nil, opErr("list episodes", err)
	}
	for i := range out {
		if out[i].Content, err = r.open(out[i].Content, episodeAAD(bundleID)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// vectorLiteral renders a vector for a `::halfvec` / `::vector` cast: the
// shortest float32 spelling of every component, no separator space.
func vectorLiteral(v []float32) string {
	buf := make([]byte, 0, len(v)*13+2) // the shortest float32 spelling is about a dozen characters
	buf = append(buf, '[')
	for i, x := range v {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = strconv.AppendFloat(buf, float64(x), 'g', -1, 32)
	}
	buf = append(buf, ']')
	return string(buf)
}

// toArray turns nil into an empty array for NOT NULL text[] columns.
func toArray(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// likeEscaper makes a prefix safe inside a LIKE pattern.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLike(s string) string {
	return likeEscaper.Replace(s)
}

// opErr is the repository's one convention for a failed statement: it
// carries the name of its operation, once — the method's, never also an
// inner statement's. A row that is not there is ErrNotFound itself: that is
// an answer, and the service says which lookup gave it.
func opErr(op string, err error) error {
	err = mapErr(err) // pgx's "no rows" becomes ErrNotFound here, not after the check
	if err == nil || errors.Is(err, ErrNotFound) {
		return err
	}
	return fmt.Errorf("%s: %w", op, err)
}

// isAnswer reports whether err is one of the repository's typed answers —
// a version conflict, a lease held by another token, a row that is not
// there. These are worded completely and are never prefixed with an
// operation: a client reads "capsa: version conflict: x is at version 2,
// not 1" as it is.
func isAnswer(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrVersionConflict) || errors.Is(err, ErrLeaseHeld)
}

// mapErr translates pgx errors at the repository boundary.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// isDuplicateKey reports PostgreSQL's unique violation (SQLSTATE 23505).
func isDuplicateKey(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgErrUniqueViolation
}

// pgErrUniqueViolation is SQLSTATE 23505.
const pgErrUniqueViolation = "23505"

// ConceptContent is a concept's identity plus its whole file, what the
// service needs to recompute the links of a bundle.
type ConceptContent struct {
	ID      int64  `db:"id"`
	Path    string `db:"path"`
	Content string `db:"content"`
}

// ListConceptContents returns path and content of every concept of a bundle.
func (r *Repo) ListConceptContents(ctx context.Context, bundleID string) ([]ConceptContent, error) {
	rows, err := r.conn().Query(ctx, `SELECT id AS id, path AS path, content AS content FROM memory_concepts
		WHERE bundle_id = $1::uuid ORDER BY path`, bundleID)
	if err != nil {
		return nil, fmt.Errorf("list concept contents: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[ConceptContent])
	if err != nil {
		return nil, opErr("list concept contents", err)
	}
	for i := range out {
		if out[i].Content, err = r.open(out[i].Content, conceptAAD(bundleID, out[i].Path)+"content"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// CountPendingChunks returns how many chunks of a bundle are pending for
// model — no vector, or one another model made. With no model named, only a
// missing vector counts (an instance without a provider has nobody to
// re-embed for).
func (r *Repo) CountPendingChunks(ctx context.Context, bundleID, model string) (int, error) {
	var n int
	err := r.conn().QueryRow(ctx, `SELECT count(*) AS pending FROM memory_chunks k
		JOIN memory_concepts c ON c.id = k.concept_id
		WHERE `+pendingSQL+` AND ($2::uuid IS NULL OR c.bundle_id = $2::uuid)`, model, nullIfEmpty(bundleID)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count pending chunks: %w", mapErr(err))
	}
	return n, nil
}

// CountStaleEmbeddings returns how many chunks of a bundle carry a vector
// the configured model did not make: one another model made (stored, not
// ranked) or one of no recorded model (ranked as if the configured model
// made it). Both are made again; what a model switch or an upgrade looks
// like before `capsa index` has run. Zero when no model is named.
func (r *Repo) CountStaleEmbeddings(ctx context.Context, bundleID, model string) (int, error) {
	var n int
	err := r.conn().QueryRow(ctx, `SELECT count(*) AS stale FROM memory_chunks k
		JOIN memory_concepts c ON c.id = k.concept_id
		WHERE k.embedding IS NOT NULL AND $1::text <> '' AND k.embedding_model IS DISTINCT FROM $1::text
			AND ($2::uuid IS NULL OR c.bundle_id = $2::uuid)`, model, nullIfEmpty(bundleID)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count stale embeddings: %w", mapErr(err))
	}
	return n, nil
}

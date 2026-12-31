package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// A chunk is one piece of a concept, cut from its content. Its column is what a statement filters on: the concept
// it hangs under and its ordinal, the text the word search reads, the vector with no width and the model that made
// it, the flag that says it waits for a vector, and its place in the indexer's page while it does.

// The rules that make a chunk pending for a model, or its vector stale for one — the store's one rule, on every
// read that judges a chunk by the model. alias is the chunks table's name in the statement; n is the number of the
// parameter that carries the model.
const (
	// chunkNoVector: with no model named, only a missing vector counts.
	chunkNoVector = `%[1]s.embedding IS NULL`
	// chunkPending: no vector, or one another or no recorded model made.
	chunkPending = `(%[1]s.embedding IS NULL OR %[1]s.embedding_model IS NULL OR %[1]s.embedding_model <> $%[2]d)`
	// chunkStale: a vector another or no recorded model made. Both are made again.
	chunkStale = `%[1]s.embedding IS NOT NULL AND (%[1]s.embedding_model IS NULL OR %[1]s.embedding_model <> $%[2]d)`
	// adoptedFlag is a chunk the adoption flagged for the model — the marker of meta names it: one whose vector
	// stands at another width under the model's own identity, which the rule by identity leaves out. A flag raised
	// for another model counts for none but it, and a chunk with no vector is none of it. n is the number of the
	// parameter that carries the model.
	adoptedFlag = `(k.embedding IS NOT NULL AND k.pending AND EXISTS (SELECT 1 FROM meta WHERE name = '` + embeddingModelMarker + `' AND value = $%[1]d))`
)

// CountChunks returns how many chunks the database holds, over every bundle.
func (s *Store) CountChunks(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM chunks`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count chunks: %w", mapErr(err))
	}
	return n, nil
}

// CountPendingChunks returns how many chunks of the bundle — of every bundle when bundleID is "" — are pending for
// model: no vector, or one another or no recorded model made, or one an adoption flagged. With no model named only
// a missing vector counts. A status read: the exact rule on the chunks beside the adoption's flag, and nothing is
// written.
func (s *Store) CountPendingChunks(ctx context.Context, bundleID, model string) (int, error) {
	return s.countChunksWhere(ctx, "count pending chunks", bundleID, model, false)
}

// CountStaleEmbeddings returns how many chunks of the bundle — of every bundle when bundleID is "" — carry a vector
// the model did not make: one another model made, or one of no recorded model — or one made at another width, which
// an adoption flagged. Zero when no model is named.
func (s *Store) CountStaleEmbeddings(ctx context.Context, bundleID, model string) (int, error) {
	if model == "" {
		return 0, nil
	}
	return s.countChunksWhere(ctx, "count stale embeddings", bundleID, model, true)
}

// CountVectorIdentities returns how many chunks of the bundle — of every bundle when bundleID is "" — carry a
// vector, by the identity recorded on each: the model, the recipe and the width as one string (`<model>@v3`), ""
// for a vector made before the model was recorded. The recipe every stored vector is at, read beside the
// configured one; chunks of a concept in the trash are not counted under its bundle.
func (s *Store) CountVectorIdentities(ctx context.Context, bundleID string) (map[string]int64, error) {
	var q stmt
	if bundleID == "" {
		q.add(`SELECT COALESCE(k.embedding_model, ''), count(*) FROM chunks k WHERE k.embedding IS NOT NULL GROUP BY 1`)
	} else {
		q.add(`SELECT COALESCE(k.embedding_model, ''), count(*) FROM chunks k JOIN concepts c ON c.id = k.concept_id WHERE c.bundle_id = ` + q.param(bundleID) + ` AND c.deleted_at IS NULL AND k.embedding IS NOT NULL GROUP BY 1`)
	}
	rows, err := s.db.QueryContext(ctx, q.sql, q.args...)
	if err != nil {
		return nil, fmt.Errorf("count the vectors by their identity: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]int64)
	for rows.Next() {
		var identity string
		var n int64
		if err := rows.Scan(&identity, &n); err != nil {
			return nil, fmt.Errorf("count the vectors by their identity: %w", mapErr(err))
		}
		out[identity] = n
	}
	return out, mapErr(rows.Err())
}

// countChunksWhere is the one count of the chunks under a bundle — of the whole table when bundleID is "" — that are
// pending for the model, or whose vector is stale for it.
func (s *Store) countChunksWhere(ctx context.Context, op, bundleID, model string, stale bool) (int, error) {
	var q stmt
	if bundleID == "" {
		q.add(`SELECT count(*) FROM chunks k WHERE `)
	} else {
		q.add(`SELECT count(*) FROM chunks k JOIN concepts c ON c.id = k.concept_id WHERE c.bundle_id = ` + q.param(bundleID) + ` AND c.deleted_at IS NULL AND `)
	}
	var rule string
	rule, q.args = pendingRule(model, q.args, stale)
	if model != "" {
		// A vector that carries the store's own identity at another width is pending by the adoption's flag
		// alone: the rule by identity leaves it out, and vector_dims would read every vector of the table.
		rule = `(` + rule + ` OR ` + fmt.Sprintf(adoptedFlag, len(q.args)) + `)`
	}
	var n int64
	if err := s.db.QueryRowContext(ctx, q.sql+rule, q.args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return int(n), nil
}

// pendingRule is the condition that judges a chunk k for model in the statement being built — pending for it, or
// its vector stale for it: a model named is appended to args, and its parameter is the rule's; with none only a
// missing vector counts, stale or not.
func pendingRule(model string, args []any, stale bool) (rule string, out []any) {
	if model == "" {
		return fmt.Sprintf(chunkNoVector, "k"), args
	}
	args = append(args, model)
	if stale {
		return fmt.Sprintf(chunkStale, "k", len(args)), args
	}
	return fmt.Sprintf(chunkPending, "k", len(args)), args
}

// chunksOfHead and chunksOfRange are the statement of ListChunksOf around the rule that makes a chunk pending: what
// each chunk carries, then the concept's chunks past an ordinal.
const (
	chunksOfHead  = `SELECT k.ord, COALESCE(k.data->>'heading', ''), k.text, COALESCE(k.embedding_model, ''), `
	chunksOfRange = `
		FROM chunks k WHERE k.concept_id = $1 AND k.ord > $2`
)

// ListChunksOf lists the chunks of one concept in ordinal order, after the ordinal after (−1: from the first): at
// most limit, every one when limit is 0. Each comes with its heading, the size and the hash of its text and the
// state of its vector — pending by the rule of the model, whatever the flag says. The texts cross to capsa to be
// hashed; only the size and the hash return. A concept that is not there has none.
func (s *Store) ListChunksOf(ctx context.Context, conceptID int64, after, limit int, model string) (out []store.ChunkSummary, err error) {
	args := []any{conceptID, after}
	rule, args := pendingRule(model, args, false)
	//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
	q := chunksOfHead + rule + chunksOfRange
	if limit > 0 {
		args = append(args, limit)
		q += fmt.Sprintf(` ORDER BY k.ord LIMIT $%d`, len(args))
	} else {
		q += ` ORDER BY k.ord`
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list chunks: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out = make([]store.ChunkSummary, 0)
	for rows.Next() {
		var (
			c    store.ChunkSummary
			text string
		)
		if err := rows.Scan(&c.Ord, &c.Heading, &text, &c.EmbeddingModel, &c.Pending); err != nil {
			return nil, fmt.Errorf("list chunks: %w", mapErr(err))
		}
		sum := sha256.Sum256([]byte(c.Heading + "\x00" + text))
		c.Size, c.Hash = len(text), hex.EncodeToString(sum[:])
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}

// pendingOfHead and pendingOfOrder are the statement of ListPendingChunksOf around the rule that makes a chunk
// pending: the chunk with its concept, then the ordinal order. The head ends in whether the chunk's vector stands
// at another width than the store's ($1).
const (
	pendingOfHead = `SELECT k.ord, COALESCE(k.data->>'heading', ''), k.text, c.id, c.path, c.version, COALESCE(c.data->>'title', ''),
	COALESCE(c.data->>'description', ''), (k.embedding IS NOT NULL AND vector_dims(k.embedding) <> $1)
	FROM chunks k JOIN concepts c ON c.id = k.concept_id WHERE k.concept_id = $2 AND `
	pendingOfOrder = ` ORDER BY k.ord`
)

// ListPendingChunksOf returns the chunks of one concept that are pending for model, in ordinal order: what a write
// of that concept embeds at once. Each carries its concept's path, version and title, and whether its vector stands
// at another width than the store's. The rule is read on the chunks' columns: nothing is written, and no model is
// adopted. A concept that is not there has none.
func (s *Store) ListPendingChunksOf(ctx context.Context, conceptID int64, model string) ([]store.PendingChunk, error) {
	args := []any{s.dim, conceptID}
	rule, args := pendingRule(model, args, false)
	rows, err := s.db.QueryContext(ctx, pendingOfHead+rule+pendingOfOrder, args...)
	if err != nil {
		return nil, fmt.Errorf("list pending chunks: %w", mapErr(err))
	}
	return pendingPage(rows)
}

// pendingPage reads the rows of a listing of the pending chunks — each with the concept behind it — in the
// statement's own order. Every listing of them is in this shape.
func pendingPage(rows *sql.Rows) ([]store.PendingChunk, error) {
	defer func() { _ = rows.Close() }()
	out := make([]store.PendingChunk, 0)
	for rows.Next() {
		var c store.PendingChunk
		if err := rows.Scan(&c.Ord, &c.Heading, &c.Text, &c.ConceptID, &c.Path, &c.Version, &c.Title, &c.Description, &c.OtherWidth); err != nil {
			return nil, fmt.Errorf("list pending chunks: %w", mapErr(err))
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}

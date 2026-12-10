package postgres

import (
	"context"
	"fmt"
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
// model: no vector, or one another or no recorded model made. With no model named only a missing vector counts.
// A status read: the exact rule on the chunks, and nothing is written.
func (s *Store) CountPendingChunks(ctx context.Context, bundleID, model string) (int, error) {
	return s.countChunksWhere(ctx, "count pending chunks", bundleID, model, false)
}

// CountStaleEmbeddings returns how many chunks of the bundle — of every bundle when bundleID is "" — carry a vector
// the model did not make: one another model made, or one of no recorded model. Zero when no model is named.
func (s *Store) CountStaleEmbeddings(ctx context.Context, bundleID, model string) (int, error) {
	if model == "" {
		return 0, nil
	}
	return s.countChunksWhere(ctx, "count stale embeddings", bundleID, model, true)
}

// countChunksWhere is the one count of the chunks under a bundle — of the whole table when bundleID is "" — that are
// pending for the model, or whose vector is stale for it.
func (s *Store) countChunksWhere(ctx context.Context, op, bundleID, model string, stale bool) (int, error) {
	q := `SELECT count(*) FROM chunks k`
	var args []any
	if bundleID != "" {
		q = `SELECT count(*) FROM chunks k JOIN concepts c ON c.id = k.concept_id WHERE c.bundle_id = $1`
		args = append(args, bundleID)
	}
	rule := fmt.Sprintf(chunkNoVector, "k")
	if model != "" {
		args = append(args, model)
		rule = fmt.Sprintf(chunkPending, "k", len(args))
		if stale {
			rule = fmt.Sprintf(chunkStale, "k", len(args))
		}
	}
	if len(args) == 0 || bundleID == "" {
		q += ` WHERE `
	} else {
		q += ` AND `
	}
	var n int64
	if err := s.db.QueryRowContext(ctx, q+rule, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return int(n), nil
}

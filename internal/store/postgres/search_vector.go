package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// The index of the vector search.

// vectorIndex is the index of the vector search: HNSW over a chunk's vector cast to the configured width, by
// cosine distance. The column has no width, so the expression gives the index its own, and the predicate keeps out
// every vector of another width: the cast refuses it. The search names the same expression and the same predicate.
const vectorIndex = "chunks_by_vector"

// vectorIndexDefinition is the index at the width given: built where a vector stands and is as wide.
func vectorIndexDefinition(dim int) string {
	return fmt.Sprintf(`CREATE INDEX IF NOT EXISTS %s ON chunks USING hnsw ((embedding::vector(%d)) vector_cosine_ops)
		WHERE embedding IS NOT NULL AND vector_dims(embedding) = %d`, vectorIndex, dim, dim)
}

// ensureVectorIndex builds the index of the vector search when the database has none at the store's width: every
// process that opens the store passes here, and a second start changes nothing. An index of another width is
// replaced: the model was switched, and vectors are made again at the new one. With no width — no embeddings
// provider — nothing is built.
func (s *Store) ensureVectorIndex(ctx context.Context) error {
	if s.dim <= 0 {
		return nil
	}
	built, err := s.indexedAt(ctx)
	if err != nil {
		return err
	}
	if built {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `DROP INDEX IF EXISTS chunks_by_vector`); err != nil {
		return fmt.Errorf("the index of the vector search: %w", mapErr(err))
	}
	if _, err := s.db.ExecContext(ctx, vectorIndexDefinition(s.dim)); err != nil {
		return fmt.Errorf("the index of the vector search: %w", mapErr(err))
	}
	return nil
}

// indexedAt says whether the index stands at the store's width.
func (s *Store) indexedAt(ctx context.Context) (bool, error) {
	var def sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, vectorIndex).Scan(&def)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("the index of the vector search: %w", mapErr(err))
	}
	return strings.Contains(def.String, fmt.Sprintf("vector(%d)", s.dim)), nil
}

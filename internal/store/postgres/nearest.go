package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// The paths of a bundle nearest to a path. No index is read: the candidates are the bundle's rows alone, and an
// error is rare.
//
// The floor is set in the transaction of the read alone (SET LOCAL), so no other statement of the pool sees it,
// and the % operator keeps what stands above it. Ordered by the similarity and then by the path, so the answer of
// one input is one answer.
const (
	nearestFloor = `SET LOCAL pg_trgm.similarity_threshold = 0.5`
	nearestSQL   = `SELECT c.path, similarity(c.path, $1) FROM concepts c WHERE c.bundle_id = $2 AND c.path % $1` +
		` ORDER BY similarity(c.path, $1) DESC, c.path LIMIT $3`
)

// NearestPaths answers the paths of the bundle nearest to the path asked, by pg_trgm's similarity, above the
// floor: the read is one statement in one transaction, which exists for the floor alone — the transaction's end
// takes it back. The transaction is committed, as a write's is: it writes nothing.
func (s *Store) NearestPaths(ctx context.Context, bundleID, path string, n int) ([]store.NearPath, error) {
	if n <= 0 || path == "" {
		return nil, nil
	}
	var near []store.NearPath
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, nearestFloor); err != nil {
			return fmt.Errorf("nearest paths: %w", mapErr(err))
		}
		found, err := nearestRows(ctx, tx, bundleID, path, n)
		if err != nil {
			return err
		}
		near = found
		return nil
	})
	if err != nil {
		return nil, err
	}
	return near, nil
}

// nearestRows is the read itself, under the floor the transaction has set.
func nearestRows(ctx context.Context, q querier, bundleID, path string, n int) ([]store.NearPath, error) {
	rows, err := q.QueryContext(ctx, nearestSQL, path, bundleID, n)
	if err != nil {
		return nil, fmt.Errorf("nearest paths: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var near []store.NearPath
	for rows.Next() {
		var p store.NearPath
		if err := rows.Scan(&p.Path, &p.Score); err != nil {
			return nil, fmt.Errorf("nearest paths: %w", mapErr(err))
		}
		near = append(near, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("nearest paths: %w", mapErr(err))
	}
	return slices.Clip(near), nil
}

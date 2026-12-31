package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// The paths of a bundle nearest to a path. No index is read: the candidates are the bundle's rows alone, and an
// error is rare.
//
// The floor is set in the transaction of the read alone (SET LOCAL), so no other statement of the pool sees it,
// and the % operator keeps what stands above it. Ordered by the similarity and then by the path, so the answer of
// one input is one answer. The read itself is nearest, shared with the nearest prefixes (nearest_prefix.go).
const (
	nearestFloor = `SET LOCAL pg_trgm.similarity_threshold = 0.5`
	nearestSQL   = `SELECT c.path, similarity(c.path, $1) FROM concepts c WHERE c.bundle_id = $2 AND c.deleted_at IS NULL AND c.path % $1` +
		` ORDER BY similarity(c.path, $1) DESC, c.path LIMIT $3`
)

// NearestPaths answers the paths of the bundle nearest to the path asked, by pg_trgm's similarity, above the
// floor.
func (s *Store) NearestPaths(ctx context.Context, bundleID, path string, n int) ([]store.NearPath, error) {
	if n <= 0 || path == "" {
		return nil, nil
	}
	var near []store.NearPath
	err := s.nearest(ctx, "nearest paths", nearestFloor, nearestSQL, func(rows *sql.Rows) error {
		var p store.NearPath
		if err := rows.Scan(&p.Path, &p.Score); err != nil {
			return fmt.Errorf("scan: %w", err)
		}
		near = append(near, p)
		return nil
	}, path, bundleID, n)
	if err != nil {
		return nil, err
	}
	return near, nil
}

// nearest is one read under the floor a transaction of its own sets: the floor (SET LOCAL, so no other
// statement of the pool sees it, and the transaction's end takes it back), then the statement with its
// arguments, each row through take. The read is the nearest paths' and the nearest prefixes' alike. The
// transaction is committed, as a write's is: it writes nothing.
func (s *Store) nearest(ctx context.Context, what, floor, query string, take func(*sql.Rows) error, args ...any) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, floor); err != nil {
			return fmt.Errorf("%s: %w", what, mapErr(err))
		}
		// The read itself, under the floor the transaction has set.
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("%s: %w", what, mapErr(err))
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := take(rows); err != nil {
				return fmt.Errorf("%s: %w", what, mapErr(err))
			}
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("%s: %w", what, mapErr(err))
		}
		return nil
	})
}

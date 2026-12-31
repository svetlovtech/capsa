package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// The folders of a bundle nearest to a prefix, with the number of concepts under each. The trie is read from
// the bundle's paths: every slash of a path ends one folder. No index is read: the candidates are the
// bundle's rows alone, and the read runs when a prefix matched nothing.
//
// The floor is lower than the nearest paths' (0.5): a folder is short — "op/" against "ops/" shares two
// trigrams of five — and a prefix that matched nothing is better answered by the folders least unlike it
// than by nothing. It is set in the transaction of the read alone (SET LOCAL), and the % operator keeps what
// stands above it. Ordered by the similarity, then by the count and by the folder, so the answer of one
// input is one answer. A prefix a path starts with is no wrong prefix: the statement answers nothing then.
const (
	nearestPrefixFloor = `SET LOCAL pg_trgm.similarity_threshold = 0.3`
	nearestPrefixSQL   = `WITH folders AS (` +
		`SELECT left(c.path, s.pos) AS folder FROM concepts c` +
		` CROSS JOIN LATERAL generate_series(1, length(c.path)) AS s(pos)` +
		` WHERE c.bundle_id = $2 AND c.deleted_at IS NULL AND substr(c.path, s.pos, 1) = '/')` +
		` SELECT f.folder, count(*) FROM folders f` +
		` WHERE f.folder % $1` +
		` AND NOT EXISTS (SELECT 1 FROM concepts c WHERE c.bundle_id = $2 AND c.deleted_at IS NULL AND starts_with(c.path, $1))` +
		` GROUP BY f.folder ORDER BY similarity(f.folder, $1) DESC, count(*) DESC, f.folder LIMIT $3`
)

// NearestPrefixes answers the folders of the bundle nearest to the prefix asked, by pg_trgm's similarity,
// above the floor: the read is one statement in one transaction, which exists for the floor alone — the
// transaction's end takes it back. The transaction is committed, as a write's is: it writes nothing.
func (s *Store) NearestPrefixes(ctx context.Context, bundleID, prefix string, n int) ([]store.NearPrefix, error) {
	if n <= 0 || prefix == "" {
		return nil, nil
	}
	var near []store.NearPrefix
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, nearestPrefixFloor); err != nil {
			return fmt.Errorf("nearest prefixes: %w", mapErr(err))
		}
		rows, err := tx.QueryContext(ctx, nearestPrefixSQL, prefix, bundleID, n)
		if err != nil {
			return fmt.Errorf("nearest prefixes: %w", mapErr(err))
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var p store.NearPrefix
			if err := rows.Scan(&p.Prefix, &p.Count); err != nil {
				return fmt.Errorf("nearest prefixes: %w", mapErr(err))
			}
			near = append(near, p)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("nearest prefixes: %w", mapErr(err))
		}
		near = slices.Clip(near)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return near, nil
}

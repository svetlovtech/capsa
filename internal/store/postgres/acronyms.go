package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// The pairs of an acronym and its long form. The table is written by the concept that gave the pairs — its rows
// go and the new ones land in one request — and read by the acronym, under the token's restriction by bundle as on
// every read: the filter stands in the statement from its first bound. No audit row: nothing here is a change.

// liveConcept is the concept a write of its pairs takes after the base's row, as the write reads it: live, at the
// path, and held FOR NO KEY UPDATE until the transaction ends — two writes of one concept's pairs stand one behind
// the other (under a share both passed the guard, and the second's insert met the first's row), a write of the
// concept waits for it as before, and a write that takes the row FOR KEY SHARE — a chunk's, a version's — does not.
// A concept in the trash is not found, as on every door.
const liveConcept = `SELECT version FROM concepts WHERE bundle_id = $1 AND path = $2 AND deleted_at IS NULL FOR NO KEY UPDATE`

// PutAcronyms replaces the pairs the concept at path gave by pairs, in one transaction, and answers how many stand
// for the concept — the write's, or what stood when the concept had been overtaken and the write was passed by. The
// base's row is held first, as by every write of a base's rows: a base a move took answers ErrMoved.
func (s *Store) PutAcronyms(ctx context.Context, bundleID, path string, version int, pairs []store.AcronymPair) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, mapErr(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := holdBase(ctx, tx, bundleID); err != nil {
		return 0, fmt.Errorf("the acronyms of a concept: %w", err)
	}
	var standing sql.NullInt64
	err = tx.QueryRowContext(ctx, liveConcept, bundleID, path).Scan(&standing)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, store.ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("the acronyms of a concept: %w", mapErr(err))
	}
	if standing.Int64 != int64(version) {
		// Overtaken: the pairs of the text that was read would stand over the writer's; nothing is written.
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM acronyms WHERE bundle_id = $1 AND from_path = $2`, bundleID, path).Scan(&n); err != nil {
			return 0, fmt.Errorf("the acronyms of a concept: %w", mapErr(err))
		}
		return n, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM acronyms WHERE bundle_id = $1 AND from_path = $2`, bundleID, path); err != nil {
		return 0, fmt.Errorf("the acronyms of a concept: %w", mapErr(err))
	}
	seen := make(map[store.AcronymPair]struct{}, len(pairs))
	n := 0
	for _, p := range pairs {
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		if _, err := tx.ExecContext(ctx, `INSERT INTO acronyms (bundle_id, acronym, long_form, from_path) VALUES ($1, $2, $3, $4)`,
			bundleID, p.Acronym, p.LongForm, path); err != nil {
			return 0, fmt.Errorf("the acronyms of a concept: %w", mapErr(err))
		}
		n++
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("the acronyms of a concept: %w", mapErr(err))
	}
	return n, nil
}

// LongForms answers the long forms of each acronym asked, a bundle's among bundleIDs alone, in the table's order —
// the pairs of a concept in the trash alone left out: every read stands under the one predicate of a live concept.
func (s *Store) LongForms(ctx context.Context, bundleIDs, acronyms []string) (map[string][]string, error) {
	out := make(map[string][]string, len(acronyms))
	if len(acronyms) == 0 {
		return out, nil
	}
	q := `SELECT a.acronym, a.long_form FROM acronyms a
		JOIN concepts c ON c.bundle_id = a.bundle_id AND c.path = a.from_path
		WHERE c.deleted_at IS NULL AND a.acronym = ANY($1)`
	args := []any{acronyms}
	if len(bundleIDs) > 0 {
		q += ` AND a.bundle_id = ANY($2)`
		args = append(args, bundleIDs)
	}
	q += ` ORDER BY a.from_path, a.long_form`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("the acronyms: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var a, l string
		if err := rows.Scan(&a, &l); err != nil {
			return nil, fmt.Errorf("the acronyms: %w", mapErr(err))
		}
		if !slices.Contains(out[a], l) {
			out[a] = append(out[a], l)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the acronyms: %w", mapErr(err))
	}
	return out, nil
}

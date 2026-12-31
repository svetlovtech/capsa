package postgres

import (
	"context"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// The pairs of an acronym and its long form. The table is written by the concept that gave the pairs — its rows
// go and the new ones land in one request — and read by the acronym, under the token's restriction by bundle as on
// every read: the filter stands in the statement from its first bound. No audit row: nothing here is a change.

// PutAcronyms replaces the pairs the concept at path gave by pairs, in one transaction, and answers how many stand.
func (s *Store) PutAcronyms(ctx context.Context, bundleID, path string, pairs []store.AcronymPair) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, mapErr(err)
	}
	defer func() { _ = tx.Rollback() }()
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

// LongForms answers the long forms of each acronym asked, a bundle's among bundleIDs alone, in the table's order.
func (s *Store) LongForms(ctx context.Context, bundleIDs, acronyms []string) (map[string][]string, error) {
	out := make(map[string][]string, len(acronyms))
	if len(acronyms) == 0 {
		return out, nil
	}
	q := `SELECT acronym, long_form FROM acronyms WHERE acronym = ANY($1)`
	args := []any{acronyms}
	if len(bundleIDs) > 0 {
		q += ` AND bundle_id = ANY($2)`
		args = append(args, bundleIDs)
	}
	q += ` ORDER BY from_path, long_form`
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

package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"maps"

	"github.com/svetlovtech/capsa/internal/store"
)

// The import's prune: the one door that puts a concept in the trash. One read names the candidates among the live
// concepts; then each is trashed in a transaction of its own, under the version the read saw and with its lease
// judged on the server's clock: a concept rewritten meanwhile is left alone, and so is one a live lease holds. Its
// audit row, when there is one, is written in the same transaction: a trashed concept is never without its row. The
// row, its versions, its chunks and its links stay in place; every read skips them.

// pruneOp is the operation every error of the prune carries.
const pruneOp = "delete missing concepts"

// pruneCandidate is a concept the prune may delete: the read saw it in the bundle, on a path nobody keeps, at a
// version.
type pruneCandidate struct {
	id      int64
	path    string
	version int
}

// DeleteConceptsNotIn puts in the trash the concepts of the bundle whose path is not among paths: the import's
// prune, which takes back only what an import gave. A concept a live lease sits on is kept, whoever holds it; a
// lease that ran out does not keep it. With an audit row, each trashed concept gets one: the action, the bundle,
// its path and the version it had. gone counts what this call trashed, kept what stands live: held by a live lease,
// or moved since the read; a concept already in the trash is neither. An unknown bundle has none.
func (s *Store) DeleteConceptsNotIn(ctx context.Context, bundleID string, paths []string, audit *store.AuditRow) (gone, kept int64, err error) {
	candidates, _, _, err := s.pruneCandidates(ctx, bundleID, paths)
	if err != nil {
		return 0, 0, err
	}
	// A prune that stops on an error has deleted what it deleted: the feed is told of it on every way out.
	defer func() {
		if gone > 0 {
			s.wakeFeed()
		}
	}()
	var slug string
	if audit != nil && len(candidates) > 0 {
		// A row names the bundle by its slug.
		if slug, err = s.bundleSlugByID(ctx, bundleID); err != nil {
			return 0, 0, fmt.Errorf("%s: %w", pruneOp, err)
		}
	}
	for _, c := range candidates {
		deleted, stands, err := s.pruneOne(ctx, bundleID, slug, c, audit)
		if err != nil {
			return gone, kept, err
		}
		gone, kept = gone+deleted, kept+stands
	}
	return gone, kept, nil
}

// MissingConcepts is what a prune would do, read before anything is written: missing, the paths of the bundle's
// concepts that are not among paths and that an import gave; native, the paths of the others the directory does
// not hold, which the prune leaves; and total, how many concepts of the bundle an import gave. No lease is judged
// here: the delete alone keeps a held task. A concept in the trash is of neither list and of no count. An
// unknown bundle has none.
func (s *Store) MissingConcepts(ctx context.Context, bundleID string, paths []string) (missing, native []string, total int, err error) {
	candidates, native, total, err := s.pruneCandidates(ctx, bundleID, paths)
	if err != nil {
		return nil, nil, 0, err
	}
	missing = make([]string, len(candidates))
	for i, c := range candidates {
		missing[i] = c.path
	}
	return missing, native, total, nil
}

// pruneCandidates is the read that names what the prune deletes: every concept of the bundle whose path is not among
// paths and whose newest version an import wrote, at the version the read saw; the paths of the others the directory
// does not hold; and how many concepts of the bundle an import gave, the number a prune's tenth is taken of. A
// concept in the trash is not among them. The concepts are read in the order of their creation.
func (s *Store) pruneCandidates(ctx context.Context, bundleID string, paths []string) (candidates []pruneCandidate, native []string, total int, err error) {
	keep := make(map[string]bool, len(paths))
	for _, path := range paths {
		keep[path] = true
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, path, version FROM concepts WHERE bundle_id = $1 AND deleted_at IS NULL ORDER BY id`, bundleID)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("%s: %w", pruneOp, mapErr(err))
	}
	var stored []pruneCandidate
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c pruneCandidate
		if err := rows.Scan(&c.id, &c.path, &c.version); err != nil {
			return nil, nil, 0, fmt.Errorf("%s: %w", pruneOp, mapErr(err))
		}
		stored = append(stored, c)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, 0, fmt.Errorf("%s: %w", pruneOp, mapErr(err))
	}
	ids := make([]int64, len(stored))
	for i, c := range stored {
		ids[i] = c.id
	}
	bases, err := s.ImportBases(ctx, ids)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("%s: %w", pruneOp, err)
	}
	for _, c := range stored {
		if !bases[c.id].NewestImported {
			if !keep[c.path] {
				native = append(native, c.path)
			}
			continue
		}
		total++
		if !keep[c.path] {
			candidates = append(candidates, c)
		}
	}
	return candidates, native, total, nil
}

// pruneOne puts one candidate in the trash in a transaction of its own and answers what it came to: 1 trashed by
// this call, or 1 kept: a live lease on it, or another's write moved it since the read. Neither when it is in the
// trash already. The concept's marks go with it; its row, versions, chunks and links stay.
func (s *Store) pruneOne(ctx context.Context, bundleID, slug string, c pruneCandidate, audit *store.AuditRow) (deleted, kept int64, err error) {
	err = s.transact(ctx, func(tx *sql.Tx) error {
		// The write's side of a base's move: a base moved since the candidates were read refuses the prune.
		if err := holdBase(ctx, tx, bundleID); err != nil {
			return fmt.Errorf("%s: %w", pruneOp, err)
		}
		res, err := tx.ExecContext(ctx, `UPDATE concepts SET deleted_at = now() WHERE id = $1 AND version = $2 AND deleted_at IS NULL
			AND (lease_token IS NULL OR lease_until <= now())`, c.id, c.version)
		if err != nil {
			return fmt.Errorf("%s: %w", pruneOp, mapErr(err))
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("%s: %w", pruneOp, mapErr(err))
		}
		if n == 0 {
			// Not trashed: the concept stands live — a live lease on it, or moved since the read — or it is in the
			// trash already.
			var there bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM concepts WHERE id = $1 AND deleted_at IS NULL)`, c.id).Scan(&there); err != nil {
				return fmt.Errorf("%s: %w", pruneOp, mapErr(err))
			}
			if there {
				kept = 1
			}
			return nil
		}
		// The trashed concept's marks go with it, in the same transaction: a restored concept is reviewed anew.
		if err := clearReviewMarksOf(ctx, tx, bundleID, c.path); err != nil {
			return err
		}
		if audit == nil {
			deleted = 1
			return nil
		}
		detail := maps.Clone(audit.Extra)
		if detail == nil {
			detail = map[string]any{}
		}
		detail["deleted"], detail[detailChanged], detail["version"] = true, true, c.version
		if err := auditRow(ctx, tx, *audit, &store.Bundle{ID: bundleID, Slug: slug}, c.path, detail); err != nil {
			return err
		}
		// Counted once its row stands too: a refused row takes the trash back, and the count with it.
		deleted = 1
		return nil
	})
	return deleted, kept, err
}

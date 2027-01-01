package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The trash's listing and its purge. Both stand on the trash's one predicate read the other way round: a row in the
// trash is one whose deleted_at is set. The purge is the only door that deletes a concept's row, and the database's
// own cascades take its chunks, its links, its versions and its reads with it; the audit log, the journal and the
// query log have no key to the concept and keep their rows.

// opTrashList is the operation every error of the listing carries.
const opTrashList = "list the trash"

// trashListColumns is a row of the listing: the concept's path, type, title, the version it was deleted at and the
// instant, and the two facts the restore is refused by — a live lease on it, and a live concept on its path.
const trashListColumns = `c.id, c.path, c.type, COALESCE(c.data->>'title', ''), c.version, c.deleted_at,
	c.lease_token IS NOT NULL AND c.lease_until > now(),
	EXISTS (SELECT 1 FROM concepts l WHERE l.bundle_id = c.bundle_id AND l.path = c.path AND l.id <> c.id AND l.deleted_at IS NULL)`

// ListTrash lists a base's trash in one read, the newest deletion first, after the cursor: one row more than the
// limit says whether a page stands after this one. The cursor is the pair the order is by, so a row is
// neither repeated nor skipped when a delete lands between two pages: a newer one stands on the first page of a
// listing that starts again, and on none of the pages that follow a cursor.
func (s *Store) ListTrash(ctx context.Context, bundleID string, after store.TrashCursor, limit int) (store.TrashPage, error) {
	if limit <= 0 {
		limit = store.TrashPageLimit
	}
	// One statement, cursor or none: without one the cursor's two parameters are NULL and the condition stands
	// open.
	query := `SELECT ` + trashListColumns + ` FROM concepts c WHERE c.bundle_id = $1 AND c.deleted_at IS NOT NULL
		AND ($2::timestamptz IS NULL OR (c.deleted_at, c.id) < ($2::timestamptz, $3::bigint))
		ORDER BY c.deleted_at DESC, c.id DESC LIMIT $4`
	args := []any{bundleID, nil, nil, limit + 1}
	if after.ID > 0 {
		// The cursor is a pair: the instant alone would repeat a row deleted in the same millisecond.
		args[1], args[2] = after.DeletedAt.UTC(), after.ID
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return store.TrashPage{}, fmt.Errorf("%s: %w", opTrashList, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	page := store.TrashPage{Rows: []store.TrashedConcept{}}
	var next store.TrashCursor
	var lastID int64
	for rows.Next() {
		var id int64
		var c store.TrashedConcept
		if err := rows.Scan(&id, &c.Path, &c.Type, &c.Title, &c.Version, &c.DeletedAt, &c.Held, &c.LiveAgain); err != nil {
			return store.TrashPage{}, fmt.Errorf("%s: %w", opTrashList, mapErr(err))
		}
		c.DeletedAt = utc(c.DeletedAt)
		if len(page.Rows) == limit {
			// One row more than the limit was read: the page is not the last, and its own last row is where the
			// next page continues — after it.
			next = store.TrashCursor{DeletedAt: page.Rows[limit-1].DeletedAt, ID: lastID}
			break
		}
		lastID = id
		page.Rows = append(page.Rows, c)
	}
	page.Next = next
	if err := rows.Err(); err != nil {
		return store.TrashPage{}, fmt.Errorf("%s: %w", opTrashList, mapErr(err))
	}
	return page, nil
}

// opPurge is the operation every error of the purge carries.
const opPurge = "purge the trash"

// purgeRow is a concept the purge has taken and may delete: the page's read saw it in the trash, older than the
// bound, under no live lease, with the slug its audit row names the base by.
type purgeRow struct {
	id       int64
	bundleID string
	slug     string
	path     string
	version  int
}

// PurgeTrash is one request: a page of the trash's oldest rows older than the bound is read and locked, the bases
// are held as every write holds them — a base moved to a database of its own is left to that database — and the
// rows are deleted with everything the database's cascades take with them. Each deleted concept writes its audit
// row last in the same transaction: a refused row takes the whole page back. The row is not a change of the
// knowledge — the delete's row said it already — so it carries changed false and stands in no feed. A concept a
// live lease sits on is outside the page's read and counted apart: it waits for the lease to run out. The hashes
// the gone concepts' assets cited are read before the rows go, and answered: the bytes are the service's to take
// once no database cites them.
func (s *Store) PurgeTrash(ctx context.Context, before time.Time, limit int, audit store.AuditRow) (out store.TrashPurge, err error) {
	if limit <= 0 {
		limit = store.TrashPurgePage
	}
	err = s.transact(ctx, func(tx *sql.Tx) error {
		page, err := func() (page []purgeRow, err error) {
			rows, err := tx.QueryContext(ctx, `SELECT c.id, c.bundle_id, b.slug, c.path, c.version
				FROM concepts c JOIN bundles b ON b.id = c.bundle_id
				WHERE c.deleted_at IS NOT NULL AND c.deleted_at < $1 AND (c.lease_token IS NULL OR c.lease_until <= now())
				ORDER BY c.deleted_at, c.id LIMIT $2 FOR UPDATE OF c`, before.UTC(), limit)
			if err != nil {
				return nil, mapErr(err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var c purgeRow
				if err := rows.Scan(&c.id, &c.bundleID, &c.slug, &c.path, &c.version); err != nil {
					return nil, mapErr(err)
				}
				page = append(page, c)
			}
			return page, rows.Err()
		}()
		if err != nil {
			return fmt.Errorf("%s: %w", opPurge, mapErr(err))
		}
		// The lease's side of the bound: what waits is counted, never taken.
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM concepts
			WHERE deleted_at IS NOT NULL AND deleted_at < $1 AND lease_token IS NOT NULL AND lease_until > now()`, before.UTC()).Scan(&out.Held); err != nil {
			return fmt.Errorf("%s: %w", opPurge, mapErr(err))
		}
		// Each base of the page is held once, as every write holds it: a base moved since the read — or gone — is
		// left out of this request, and its rows with it.
		baseStands := make(map[string]bool)
		live := page[:0]
		for _, c := range page {
			stands, seen := baseStands[c.bundleID]
			if !seen {
				err := holdBase(ctx, tx, c.bundleID)
				stands = err == nil
				if err != nil && !errors.Is(err, store.ErrMoved) && !errors.Is(err, store.ErrNotFound) {
					return fmt.Errorf("%s: %w", opPurge, err)
				}
				baseStands[c.bundleID] = stands
			}
			if stands {
				live = append(live, c)
			}
		}
		if len(live) == 0 {
			return nil
		}
		ids := make([]int64, len(live))
		for i, c := range live {
			ids[i] = c.id
		}
		// The hashes the page's assets cite, read under the page's locks and before the cascade takes the rows.
		freed, err := citedBy(ctx, tx, ids)
		if err != nil {
			return err
		}
		// The acronyms hang under the bundle, not the concept: their rows go with the concept here, or a concept
		// written at the path later would answer the pairs of the one purged.
		if _, err := tx.ExecContext(ctx, `DELETE FROM acronyms a USING concepts c
			WHERE c.id = ANY($1) AND c.deleted_at IS NOT NULL AND c.bundle_id = a.bundle_id AND c.path = a.from_path`, ids); err != nil {
			return fmt.Errorf("%s: %w", opPurge, mapErr(err))
		}
		deleted, err := tx.ExecContext(ctx, `DELETE FROM concepts WHERE id = ANY($1) AND deleted_at IS NOT NULL`, ids)
		if err != nil {
			return fmt.Errorf("%s: %w", opPurge, mapErr(err))
		}
		n, err := deleted.RowsAffected()
		if err != nil {
			return fmt.Errorf("%s: %w", opPurge, mapErr(err))
		}
		if n != int64(len(live)) {
			// A row of the page came back to life under the lock the read holds: nothing is written.
			return fmt.Errorf("%s: %w", opPurge, store.ErrConflict)
		}
		for _, c := range live {
			detail := map[string]any{"purged": true, detailChanged: false, "version": c.version}
			if err := auditRow(ctx, tx, audit, &store.Bundle{ID: c.bundleID, Slug: c.slug}, c.path, detail); err != nil {
				return err
			}
		}
		out.Gone, out.More, out.Freed = n, len(page) == limit, freed
		return nil
	})
	if err != nil {
		return store.TrashPurge{}, err
	}
	if out.Gone > 0 {
		s.wakeFeed()
	}
	return out, nil
}

// citedBy is the hashes the assets under the concepts cite in the file store, each once and in the order of the
// hashes: what the concepts' going frees, for the service to take once no database cites it.
func citedBy(ctx context.Context, q querier, concepts []int64) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT a.sha256 FROM assets a WHERE a.concept_id = ANY($1) AND a.sha256 IS NOT NULL ORDER BY 1`, concepts)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", opPurge, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var sum string
		if err := rows.Scan(&sum); err != nil {
			return nil, fmt.Errorf("%s: %w", opPurge, mapErr(err))
		}
		out = append(out, sum)
	}
	return out, mapErr(rows.Err())
}

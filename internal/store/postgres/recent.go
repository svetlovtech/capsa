package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The read of the recent documents is two statements over one window — the concepts first written since a
// time —, of the given bundles when any is given. A Task is not a document: the board shows its own. A concept in
// the trash is not counted. The count is one row a bundle, by the slug; the newest are cut by the statement,
// after its order.

const (
	// recentFrom is the FROM and the WHERE both statements stand on: the window's start is the first parameter, and
	// the second is the types whose concepts are never current knowledge — the store's list.
	recentFrom = ` FROM concepts c JOIN bundles b ON b.id = c.bundle_id
WHERE c.deleted_at IS NULL AND c.type <> ALL($2::text[]) AND c.created_at >= $1`
	// recentOfBundles narrows both to the bundles given: the restriction is the statement's filter, one more
	// parameter after the two.
	recentOfBundles = ` AND c.bundle_id = ANY($%d)`
	recentCount     = `SELECT b.slug, COUNT(*)`
	recentCountEnd  = ` GROUP BY b.slug ORDER BY b.slug`
	recentNewest    = `SELECT b.slug, c.path, COALESCE(c.data->>'title', ''), c.created_at`
	recentOrder     = ` ORDER BY c.created_at DESC, c.id DESC LIMIT $%d`
)

// RecentConcepts answers the documents first written at or after since — the live concepts of the given bundles,
// none given every bundle: the count by bundle, and the newest limit of them, the newest first.
func (s *Store) RecentConcepts(ctx context.Context, since time.Time, bundleIDs []string, limit int) (*store.RecentConcepts, error) {
	// The filter of the bundles stands before each statement's end: its parameter follows the window's start and
	// the store's list, and the limit's follows them all.
	_, neverCurrent := s.currentLists()
	args := []any{since, neverCurrent}
	filter := ""
	if len(bundleIDs) > 0 {
		args = append(args, bundleIDs)
		filter = fmt.Sprintf(recentOfBundles, len(args))
	}
	out := &store.RecentConcepts{ByBundle: []store.RecentCount{}, Newest: []store.RecentConcept{}}
	rows, err := s.db.QueryContext(ctx, recentCount+recentFrom+filter+recentCountEnd, args...)
	if err != nil {
		return nil, fmt.Errorf("the recent documents' count: %w", mapErr(err))
	}
	for rows.Next() {
		var c store.RecentCount
		if err := rows.Scan(&c.Bundle, &c.Concepts); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("the recent documents' count: %w", mapErr(err))
		}
		out.ByBundle = append(out.ByBundle, c)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("the recent documents' count: %w", mapErr(err))
	}
	_ = rows.Close()

	// The limit stands before the order in the statement: the database cuts the newest, never a list in memory.
	args = append(args, max(limit, 0))
	rows, err = s.db.QueryContext(ctx, recentNewest+recentFrom+filter+fmt.Sprintf(recentOrder, len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("the recent documents: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			n         store.RecentConcept
			createdAt time.Time
		)
		if err := rows.Scan(&n.Bundle, &n.Path, &n.Title, &createdAt); err != nil {
			return nil, fmt.Errorf("the recent documents: %w", mapErr(err))
		}
		n.CreatedAt = utc(createdAt)
		out.Newest = append(out.Newest, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the recent documents: %w", mapErr(err))
	}
	return out, nil
}

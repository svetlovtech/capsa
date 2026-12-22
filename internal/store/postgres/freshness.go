package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The freshness is one statement over the live documents, counted by their base. Every number is a count of rows:
// what the concept's data carries of its `stale_after` — the instant in milliseconds since the epoch, as the
// literal search reads it — and of its being malformed. A Task is not a document; the trash's one predicate
// stands under the count. The bundle restriction is the statement's filter.

const (
	// freshnessSQL counts, by base, the live documents: every one, those past their stale_after at the clock ($1),
	// and those whose stale_after is malformed — apart, and in no other count.
	freshnessSQL = `SELECT c.bundle_id, COUNT(*),
	COUNT(*) FILTER (WHERE NOT COALESCE((c.data->>'stale_malformed')::boolean, false)
		AND (c.data->>'stale_after')::bigint <= $1),
	COUNT(*) FILTER (WHERE COALESCE((c.data->>'stale_malformed')::boolean, false))
	FROM concepts c WHERE c.deleted_at IS NULL AND c.type <> ALL($2::text[])`
	// freshnessOfBundles is the bundles' restriction on the count, as the third parameter when any is given — the
	// second is the types whose concepts are never current knowledge, the store's list.
	freshnessOfBundles = ` AND c.bundle_id = ANY($3)`
	// freshnessGroup is the count's shape: a row a base, by its id.
	freshnessGroup = ` GROUP BY c.bundle_id ORDER BY c.bundle_id`
)

// freshnessStatement is the count as the store asks it: of the given bundles when any is given.
func freshnessStatement(bundleIDs []string) string {
	if len(bundleIDs) > 0 {
		return freshnessSQL + freshnessOfBundles + freshnessGroup
	}
	return freshnessSQL + freshnessGroup
}

// Freshness counts the documents of the given bundles — none given, every bundle — as they stand at now: a row a
// base that holds a document, by the base's id, the rows by that id. A concept is stale when its `stale_after` is
// at or before now, and malformed when it could not be read as an instant: the malformed ones are counted apart.
func (s *Store) Freshness(ctx context.Context, now time.Time, bundleIDs []string) ([]store.FreshnessCounts, error) {
	out := []store.FreshnessCounts{}
	_, neverCurrent := s.currentLists()
	args := []any{now.UnixMilli(), neverCurrent}
	if len(bundleIDs) > 0 {
		args = append(args, bundleIDs)
	}
	rows, err := s.db.QueryContext(ctx, freshnessStatement(bundleIDs), args...)
	if err != nil {
		return nil, fmt.Errorf("the freshness: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c store.FreshnessCounts
		if err := rows.Scan(&c.BundleID, &c.Documents, &c.Stale, &c.Malformed); err != nil {
			return nil, fmt.Errorf("the freshness: %w", mapErr(err))
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the freshness: %w", mapErr(err))
	}
	return out, nil
}

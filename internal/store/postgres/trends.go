package postgres

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// The read of the trends is one statement over two windows back to back: the events counted in each, and the
// states read at each window's end. Every number comes from a column that carries its time — the concepts' and the
// bundles' creation, the query log's — and nothing is guessed: a number whose record carries no time (a link, a
// chunk's indexing, a lease that was released) is not asked of the store. A Task is not a document — the new
// documents leave it out — and is a concept live on Home's figure. A state is read from the rows that stand: a
// document in the trash at a window's end and restored since counts as live in it, and a bundle deleted since a
// window's end is not in that window's count. The bundles' restriction is the statement's filter, on every count
// alike: the query log keeps the bundle's id as a concept does.

const (
	// trendOf is the bundles' restriction on a count — the concepts', the query log's and the bundles' own — as the
	// sixth parameter when any is given; the fifth is the types whose concepts are never current knowledge.
	trendOfConcept = ` AND c.bundle_id = ANY($6)`
	trendOfQuery   = ` AND COALESCE(data->>'bundle', '') = ANY($6)`
	trendOfBundle  = ` AND b.id = ANY($6)`
	// trendEvents counts the rows of one record inside [from, until).
	trendEvents = `(SELECT COUNT(*) FROM %s WHERE at >= $%d AND at < $%d%s%s)`
	// trendLiveConcept counts the concepts live at an instant — a Task among them, as the figure of Concepts on
	// Home counts them: the pair stands under that figure — first written by then and in no trash then: a concept
	// deleted since was live a week ago.
	trendLiveConcept = `(SELECT COUNT(*) FROM concepts c WHERE c.created_at <= $%d AND (c.deleted_at IS NULL OR c.deleted_at > $%d)%s)`
	// trendWritten counts the documents first written inside a window: the record the recent documents read. A type
	// whose concepts are never current knowledge is out by the store's list, the fifth parameter.
	trendWritten = `(SELECT COUNT(*) FROM concepts c WHERE c.type <> ALL($5::text[])
	AND c.created_at >= $%d AND c.created_at < $%d AND c.deleted_at IS NULL%s)`
	// trendLiveBundle counts the bundles standing at an instant.
	trendLiveBundle = `(SELECT COUNT(*) FROM bundles b WHERE b.created_at <= $%d%s)`
	// trendMiss keeps the searches that found nothing: the query log's own count, as the misses read it.
	trendMiss = ` AND COALESCE((data->>'results')::integer, 0) = 0`
)

// trendsStatement is the one statement — the last window's bounds (1, 2) and this one's (3, 4), the seam twice —:
// the events of the last window and of this one, then the states at the end of each — the concepts' restriction
// first, the query log's, the bundles'.
var trendsStatement = `SELECT
	` + fmt.Sprintf(trendWritten, 1, 2, "%[1]s") + `,
	` + fmt.Sprintf(trendWritten, 3, 4, "%[1]s") + `,
	` + fmt.Sprintf(trendEvents, "query_log", 1, 2, "%[2]s", trendMiss) + `,
	` + fmt.Sprintf(trendEvents, "query_log", 3, 4, "%[2]s", trendMiss) + `,
	` + fmt.Sprintf(trendLiveConcept, 2, 2, "%[1]s") + `,
	` + fmt.Sprintf(trendLiveConcept, 4, 4, "%[1]s") + `,
	` + fmt.Sprintf(trendLiveBundle, 2, "%[3]s") + `,
	` + fmt.Sprintf(trendLiveBundle, 4, "%[3]s")

// Trends counts, over the two windows, the events of each and reads the states at each window's end — the
// documents and the bundles of the given bundles, none given every bundle. One statement answers every count.
func (s *Store) Trends(ctx context.Context, w store.TrendWindow, bundleIDs []string) (*store.TrendsCounts, error) {
	_, neverCurrent := s.currentLists()
	args := []any{w.LastFrom, w.ThisFrom, w.ThisFrom, w.ThisUntil, neverCurrent}
	ofConcept, ofQuery, ofBundle := "", "", ""
	if len(bundleIDs) > 0 {
		args = append(args, bundleIDs)
		ofConcept, ofQuery, ofBundle = trendOfConcept, trendOfQuery, trendOfBundle
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(trendsStatement, ofConcept, ofQuery, ofBundle), args...)
	if err != nil {
		return nil, fmt.Errorf("the trends: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return nil, fmt.Errorf("the trends: %w", store.ErrNotFound)
	}
	var out store.TrendsCounts
	if err := rows.Scan(&out.Documents[0], &out.Documents[1], &out.Misses[0], &out.Misses[1],
		&out.Concepts[0], &out.Concepts[1], &out.Bundles[0], &out.Bundles[1]); err != nil {
		return nil, fmt.Errorf("the trends: %w", mapErr(err))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the trends: %w", mapErr(err))
	}
	return &out, nil
}

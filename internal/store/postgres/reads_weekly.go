package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A record of a week is one row of concept_reads_weekly, written by each read in the week it names and pruned by the
// worker's pass. Use, not knowledge: grown by no model, audited by no row, in no feed.

// weeklyUse is a week's figures weighed as the service's Use weighs them, in thousandths: a direct read like one
// first place and a show at the weight of its place. The growth's statements all read the same sum.
const weeklyUse = `opened * 1000 + shown_w`

// PruneReadsWeekly deletes the rows of a week before before, and answers how many went. The pass asks it in every
// database: a prune that failed is the next pass's, and one that ran prunes nothing twice.
func (s *Store) PruneReadsWeekly(ctx context.Context, before time.Time) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM concept_reads_weekly WHERE week < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("the record of the weeks: %w", mapErr(err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("the record of the weeks: %w", mapErr(err))
	}
	return int(n), nil
}

// standingSQL is the record of a database as its readiness is read: its first week — the least week of its rows,
// NULL where no row stands, which says that too. The index on the week answers it.
const standingSQL = `SELECT min(week) FROM concept_reads_weekly`

// weeksStanding is the answer of standingSQL: the record's first week, and whether a row stands.
func (s *Store) weeksStanding(ctx context.Context) (store.WeeksStanding, error) {
	var (
		out   store.WeeksStanding
		first sql.Null[time.Time]
	)
	if err := s.db.QueryRowContext(ctx, standingSQL).Scan(&first); err != nil {
		return out, fmt.Errorf("the growth: %w", mapErr(err))
	}
	out.Stands = first.Valid
	if first.Valid {
		out.First = utc(first.V)
	}
	return out, nil
}

// readsGrowthHead is the growth's statement over the weeks' rows: a document with a row of the last closed week —
// live, and no Task —, beside its own row of the week before where one stands. Only a document whose reads in the
// last closed week reach $3 (thousandths) and stand over the week before's is in the answer — a new document's always,
// with no row there —, at most $4 rows: the list is of documents read MORE, and a filter after the cut would let a
// declining document take a place. The record's first week is read beside
// them: the week before is not measured where it is earlier than that. The bundle of each row is joined for its slug
// alone, the last key of the order.
const readsGrowthHead = `WITH record AS (SELECT min(week) AS first FROM concept_reads_weekly),
	l AS (SELECT concept_id, ` + weeklyUse + ` AS use FROM concept_reads_weekly WHERE week = $1),
	b AS (SELECT concept_id, ` + weeklyUse + ` AS use FROM concept_reads_weekly WHERE week = $2)
SELECT c.bundle_id, c.path, COALESCE(c.data->>'title', ''), l.use, b.use
FROM l
	CROSS JOIN record
	JOIN concepts c ON c.id = l.concept_id AND c.deleted_at IS NULL AND c.type <> ALL($5::text[])
	JOIN bundles bu ON bu.id = c.bundle_id
	LEFT JOIN b ON b.concept_id = l.concept_id
WHERE l.use >= $3
	AND (b.use IS NULL OR l.use > b.use)`

// readsGrowthOfBundles is the token's restriction on the growth, the statement's filter — the sixth parameter: the
// fifth is the types whose concepts are never current knowledge, the store's list.
const readsGrowthOfBundles = ` AND c.bundle_id = ANY($6)`

// readsGrowthTail is the growth's order — the list's own, taken before the cut, so a document the order puts first
// is never removed by the bound: the new first, by their reads; then those with a ratio, the greatest first and by
// their reads among equals; then those whose week before is not measured, by their reads; among equals the
// bundle's slug, then the path, in bytes — the id orders nothing, being the store's own and no list's. The
// service writes the same rule in Go over the pages of several databases: a page cut here is cut there. A
// ratio is taken against a week before that stands at more than nothing: one at nothing is NULL, as
// one that does not stand. Each sort key is read by itself, apart from the CASE: a division by
// zero fails the whole answer.
const readsGrowthTail = ` ORDER BY
	CASE
		WHEN $2 < record.first THEN 2
		WHEN COALESCE(b.use, 0) = 0 THEN 0
		ELSE 1
	END,
	round(l.use::numeric / NULLIF(b.use, 0), 1) DESC NULLS LAST,
	l.use DESC,
	bu.slug COLLATE "C", c.path COLLATE "C"
LIMIT $4`

// ReadsGrowth lists the documents whose reads in the week last — its own row of that week, as Use weighs them — are
// minReads thousandths or more: at most limit, in the growth's order, each with its own row of the week before
// beside it where one stands; and the record's first week with whether a row of it stands. The bundle restriction is
// the statement's filter, never the record's: every read writes its row, in whatever bundle. A Task and a concept
// in the trash are in no row.
func (s *Store) ReadsGrowth(ctx context.Context, last, before time.Time, minReads, limit int, bundleIDs []string) ([]store.WeekReads, store.WeeksStanding, error) {
	stood, err := s.weeksStanding(ctx)
	if err != nil {
		return nil, stood, err
	}
	query := readsGrowthHead
	if len(bundleIDs) > 0 {
		query += readsGrowthOfBundles
	}
	_, neverCurrent := s.currentLists()
	args := []any{last, before, minReads, limit, neverCurrent} // $1..$4; the types never current $5; the bundles, where they stand, $6
	if len(bundleIDs) > 0 {
		args = append(args, bundleIDs)
	}
	rows, err := s.db.QueryContext(ctx, query+readsGrowthTail, args...)
	if err != nil {
		return nil, stood, fmt.Errorf("the growth: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.WeekReads{}
	for rows.Next() {
		var (
			v store.WeekReads
			b sql.Null[int64]
		)
		if err := rows.Scan(&v.BundleID, &v.Path, &v.Title, &v.Last, &b); err != nil {
			return nil, stood, fmt.Errorf("the growth: %w", mapErr(err))
		}
		v.Before.Stands, v.Before.Use = b.Valid, b.V
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, stood, fmt.Errorf("the growth: %w", mapErr(err))
	}
	return out, stood, nil
}

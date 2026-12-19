package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A record of a week is one row of concept_reads_weekly, written by the worker's pass and pruned by it. Use, not
// knowledge: grown by no read, audited by no row, in no feed.

// weeklyUse is a snapshot's figures weighed as the service's Use weighs them, in thousandths: a direct read like
// one first place and a show at the weight of its place. The growth's statements all read the same sum.
const weeklyUse = `opened * 1000 + shown_w`

// LatestReadsWeek answers the newest week of the record — its Monday — and whether one stands. The index on the
// week answers it; the pass asks it before it writes anything.
func (s *Store) LatestReadsWeek(ctx context.Context) (time.Time, bool, error) {
	var week sql.Null[time.Time]
	if err := s.db.QueryRowContext(ctx, `SELECT max(week) FROM concept_reads_weekly`).Scan(&week); err != nil {
		return time.Time{}, false, fmt.Errorf("the record of the weeks: %w", mapErr(err))
	}
	if !week.Valid {
		return time.Time{}, false, nil
	}
	return utc(week.V), true, nil
}

// readsWeeklyPageSQL is one page of the snapshot's source: the counters of the concepts read, by their id, a live
// concept alone.
const readsWeeklyPageSQL = `SELECT r.concept_id, r.shown_vector, r.shown_word, r.shown_w, r.opened FROM concept_reads r
	JOIN concepts c ON c.id = r.concept_id AND c.deleted_at IS NULL WHERE r.concept_id > $1 ORDER BY r.concept_id LIMIT $2`

// snapshotReadsSQL writes a page of the snapshot. A row that stands is left as it is: a pass that runs again
// writes nothing twice.
const snapshotReadsSQL = `INSERT INTO concept_reads_weekly (concept_id, week, shown_vector, shown_word, shown_w, opened, taken_at)
SELECT u.id, $6, u.v, u.w, u.d, u.o, $7 FROM unnest($1::bigint[], $2::bigint[], $3::bigint[], $4::bigint[], $5::bigint[]) AS u(id, v, w, d, o)
ON CONFLICT (concept_id, week) DO NOTHING`

// SnapshotReads writes the record of the week — the counters of every concept read, as they stand at now — in
// bounded pages by the concept's id, each page one request, and answers how many rows it wrote. A row that stands
// is left as it is, so a pass that runs again writes nothing twice. A concept in the trash is left out, and its
// rows of the weeks before stand. Each page takes the guard of a write of a base's rows, as the counts do: a move
// in flight refuses the page and nothing is written in the home. No audit row, no counter: the feed never shows it.
func (s *Store) SnapshotReads(ctx context.Context, week, now time.Time) (int, error) {
	total := 0
	for after := int64(0); ; {
		written, next, full, err := s.snapshotReadsPage(ctx, after, week, now)
		if err != nil {
			return total, fmt.Errorf("the record of a week: %w", err)
		}
		total += written
		if !full {
			return total, nil
		}
		after = next
	}
}

// snapshotReadsPage is one page of the snapshot after the concept's id: how many rows it wrote, the id of its last
// concept, and whether the page was full — another follows.
func (s *Store) snapshotReadsPage(ctx context.Context, after int64, week, now time.Time) (written int, next int64, full bool, err error) {
	err = s.transact(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, readsWeeklyPageSQL, after, store.ReadsWeeklyPage)
		if err != nil {
			return mapErr(err)
		}
		defer func() { _ = rows.Close() }()
		var ids, vectors, words, weights, opened []int64
		for rows.Next() {
			var id int64
			var v, w, d, o int64
			if err := rows.Scan(&id, &v, &w, &d, &o); err != nil {
				return mapErr(err)
			}
			ids, vectors, words = append(ids, id), append(vectors, v), append(words, w)
			weights, opened = append(weights, d), append(opened, o)
		}
		if err := rows.Err(); err != nil {
			return mapErr(err)
		}
		next = after
		full = len(ids) == store.ReadsWeeklyPage
		if len(ids) == 0 {
			return nil
		}
		next = ids[len(ids)-1]
		if err := holdConceptsBase(ctx, tx, ids); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, snapshotReadsSQL, ids, vectors, words, weights, opened, week, now)
		if err != nil {
			return mapErr(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("the rows written: %w", mapErr(err))
		}
		written = int(n)
		return nil
	})
	if err != nil {
		return 0, after, false, err
	}
	return written, next, full, nil
}

// PruneReadsWeekly deletes the rows of a week before before, and answers how many went.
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

// standingSQL says whether any row of each of three weeks stands.
const standingSQL = `SELECT EXISTS (SELECT 1 FROM concept_reads_weekly WHERE week = $1),
	EXISTS (SELECT 1 FROM concept_reads_weekly WHERE week = $2),
	EXISTS (SELECT 1 FROM concept_reads_weekly WHERE week = $3)`

// weeksStanding is the three answers of standingSQL for last, before and earlier.
func (s *Store) weeksStanding(ctx context.Context, last, before, earlier time.Time) (store.WeeksStanding, error) {
	var out store.WeeksStanding
	if err := s.db.QueryRowContext(ctx, standingSQL, last, before, earlier).Scan(&out.Last, &out.Before, &out.Earlier); err != nil {
		return out, fmt.Errorf("the growth: %w", mapErr(err))
	}
	return out, nil
}

// readsGrowthHead is the growth's statement over the three snapshots: a document of the last closed week — live —,
// beside its snapshot of the week before and of the one before that where one stands. Only a document whose reads
// in the last closed week — its snapshot less the one before — reach $4 (thousandths) is in the answer, the most
// read first, at most $5 rows.
const readsGrowthHead = `SELECT c.bundle_id, c.path, COALESCE(c.data->>'title', ''), l.use, b.use, e.use
FROM (SELECT concept_id, ` + weeklyUse + ` AS use FROM concept_reads_weekly WHERE week = $1) l
	JOIN concepts c ON c.id = l.concept_id AND c.deleted_at IS NULL
	LEFT JOIN (SELECT concept_id, ` + weeklyUse + ` AS use FROM concept_reads_weekly WHERE week = $2) b ON b.concept_id = l.concept_id
	LEFT JOIN (SELECT concept_id, ` + weeklyUse + ` AS use FROM concept_reads_weekly WHERE week = $3) e ON e.concept_id = l.concept_id
WHERE l.use - COALESCE(b.use, 0) >= $4`

// readsGrowthOfBundles is the token's restriction on the growth, the statement's filter.
const readsGrowthOfBundles = ` AND c.bundle_id = ANY($6)`

// readsGrowthTail orders the page: the most read first, among equals by base and path.
const readsGrowthTail = ` ORDER BY l.use - COALESCE(b.use, 0) DESC, c.bundle_id, c.path LIMIT $5`

// ReadsGrowth lists the documents whose reads in the week last — its snapshot less the one of the week before, as
// Use weighs them — are minReads thousandths or more: at most limit, the most read first, with the snapshot of the
// week before that one beside them where it stands; and whether a row of each of the three weeks stands. The
// bundle restriction is the statement's filter. A concept in the trash is in no row.
func (s *Store) ReadsGrowth(ctx context.Context, last, before, earlier time.Time, minReads, limit int, bundleIDs []string) ([]store.WeekReads, store.WeeksStanding, error) {
	stood, err := s.weeksStanding(ctx, last, before, earlier)
	if err != nil {
		return nil, stood, err
	}
	query := readsGrowthHead
	if len(bundleIDs) > 0 {
		query += readsGrowthOfBundles
	}
	args := []any{last, before, earlier, minReads, limit}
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
			v    store.WeekReads
			b, e sql.Null[int64]
		)
		if err := rows.Scan(&v.BundleID, &v.Path, &v.Title, &v.Last.Use, &b, &e); err != nil {
			return nil, stood, fmt.Errorf("the growth: %w", mapErr(err))
		}
		v.Last.Stands, v.Before.Stands, v.Earlier.Stands = true, b.Valid, e.Valid
		v.Before.Use, v.Earlier.Use = b.V, e.V
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, stood, fmt.Errorf("the growth: %w", mapErr(err))
	}
	return out, stood, nil
}

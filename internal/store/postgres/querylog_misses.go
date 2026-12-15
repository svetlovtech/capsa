package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// What the agents asked and did not find: one statement over the rows of a window of the query log.

// queryMissesSQL is that statement. asked reads of a row what the list is made of — the window bounds it on
// both ends, by the index of at, and the bundle filter stands in the statement — and never the token, a hit or
// the latency. The first page's read fixes the end: every page after is read over the same [from, until), so a
// search logged between two pages is on neither and in no count of theirs. What is left is a row whose instant
// is older than until and lands after the first page's read: one logged in the read's own millisecond, one whose
// insert committed after the read, one under a server's clock behind the process's. It is in the counts of every
// page after; it is on a page after only when its place in the order is past the first page's cursor, for one
// that lands ahead of it is on no page of that walk — a new walk holds it.
// the same words asked to one tool in one mode of one base, with what the newest ask answered. A
// line is a miss when its newest ask found nothing or found weakly, by the search's own signal. counted is
// the window whole: the searches and its oldest row — empty and weak are the searches behind the list's
// lines, how often each was asked, and words the lines themselves — and page is the misses after the
// cursor, at most a page. The first row answered is the counts, the others the page. A line carries the id of
// its newest ask too: the entry a keep of the reviewed set sends, and where the service reads the line's
// question, base, tool and mode from.
// The counts by attempt are over the asks themselves, in asked: before is what the previous ask of the same
// line's key answered in the window — by time, the row's id telling apart two of one millisecond — and is
// null when none stands before it. The window functions read the columns of a row as logged, so the rows
// are read in a CTE of their own.
const queryMissesSQL = `WITH logged AS (
	SELECT data->>'query' AS query, tool, mode, COALESCE(data->>'bundle', '') AS bundle_id, at, id,
		COALESCE((data->>'results')::integer, 0) AS results,
		(data->>'top_score')::real AS top,
		(data->>'low_confidence')::boolean AS low
	FROM query_log WHERE at >= $1 AND at < $2%s
), asked AS (
	SELECT *, lag(results) OVER previous AS before FROM logged
	WINDOW previous AS (PARTITION BY query, tool, mode, bundle_id ORDER BY at, id)
), lines AS (
	SELECT query, tool, mode, bundle_id, count(*)::integer AS times, min(at) AS first_at, max(at) AS last_at,
		(array_agg(results ORDER BY at DESC, id DESC))[1] AS results,
		(array_agg(top ORDER BY at DESC, id DESC))[1] AS top,
		(array_agg(low ORDER BY at DESC, id DESC))[1] AS low,
		(array_agg(id ORDER BY at DESC, id DESC))[1] AS entry
	FROM asked GROUP BY query, tool, mode, bundle_id
), misses AS (
	SELECT * FROM lines WHERE results = 0 OR low IS TRUE
), counted AS (
	SELECT (SELECT COALESCE(sum(times), 0) FROM lines)::integer AS searches,
		(SELECT COALESCE(sum(times), 0) FROM misses WHERE results = 0)::integer AS empty,
		(SELECT COALESCE(sum(times), 0) FROM misses WHERE results > 0)::integer AS weak,
		(SELECT count(*) FROM misses)::integer AS words,
		(SELECT min(first_at) FROM lines) AS since,
		(SELECT count(*) FROM asked)::integer AS asked_all,
		(SELECT count(*) FROM asked WHERE results = 0)::integer AS asked_empty,
		(SELECT count(*) FROM asked WHERE results > 0 AND low IS TRUE)::integer AS asked_weak,
		(SELECT count(*) FROM asked WHERE results > 0 AND before = 0)::integer AS recovered
), page AS (
	SELECT * FROM misses%s ORDER BY (results = 0) DESC, times DESC, last_at DESC, query, tool, mode, bundle_id LIMIT $%d
)
SELECT 0 AS kind, ''::text, ''::text, ''::text, ''::text, 0, 0, NULL::real, NULL::boolean, NULL::timestamptz AS no_first, NULL::timestamptz AS no_last,
	NULL::bigint AS no_entry, searches, empty, weak, words, since, asked_all, asked_empty, asked_weak, recovered FROM counted
UNION ALL
SELECT 1, query, tool, mode, bundle_id, times, results, top, low, first_at, last_at, entry, 0, 0, 0, 0, NULL::timestamptz, 0, 0, 0, 0 FROM page`

// queryMissesOfBundles keeps the rows that searched one of the given bases: a row that searched every bundle
// is nobody's here, since it may have asked a base outside the list.
const queryMissesOfBundles = ` AND data->>'bundle' = ANY($%d)`

// queryMissesAfter is where a page starts: after the cursor's place in the order — its kind, how often the
// words were asked, when last, and its key.
const queryMissesAfter = ` WHERE (results = 0) < $%d
	OR ((results = 0) = $%d AND (times < $%d OR (times = $%d AND (last_at < $%d
		OR (last_at = $%d AND (query, tool, mode, bundle_id) > ($%d, $%d, $%d, $%d))))))`

// queryMissesStatement is the statement with its parameters: the window, the bundles when any are given, the
// cursor when the page continues one, and the bound.
func queryMissesStatement(from, until time.Time, bundleIDs []string, after *store.QueryMissCursor, limit int) (statement string, args []any) {
	args = []any{from, until}
	ofBundles := ""
	if len(bundleIDs) > 0 {
		args = append(args, bundleIDs)
		ofBundles = fmt.Sprintf(queryMissesOfBundles, len(args))
	}
	afterCursor := ""
	if after != nil {
		args = append(args, after.Empty, after.Times, after.LastAt, after.Query, after.Tool, after.Mode, after.BundleID)
		kind, times, last, key := len(args)-6, len(args)-5, len(args)-4, len(args)-3
		afterCursor = fmt.Sprintf(queryMissesAfter, kind, kind, times, times, last, last, key, key+1, key+2, key+3)
	}
	args = append(args, limit)
	return fmt.Sprintf(queryMissesSQL, ofBundles, afterCursor, len(args)), args
}

// QueryMisses is the list of what the agents asked and did not find over the window [from, until): one
// statement, the empty lines first, then the most asked, the newest asked, by the query. The bundle
// restriction is the statement's filter — none given, every row — and the counts are of the same rows, of the
// window and never of the page. A limit of zero or less is no rows and no counts.
func (s *Store) QueryMisses(ctx context.Context, from, until time.Time, bundleIDs []string, after *store.QueryMissCursor, limit int) (*store.QueryMisses, error) {
	if limit <= 0 {
		return &store.QueryMisses{Rows: []store.QueryMiss{}}, nil
	}
	statement, args := queryMissesStatement(from, until, bundleIDs, after, limit+1)
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("query misses: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := &store.QueryMisses{Rows: []store.QueryMiss{}}
	for rows.Next() {
		var (
			kind                                         int
			query, tool, mode, bundle                    string
			times, results, searches, empty, weak, words int
			entry                                        sql.NullInt64
			askedAll, askedEmpty, askedWeak, recovered   int
			top                                          sql.NullFloat64
			low                                          sql.NullBool
			first, last, since                           sql.NullTime
		)
		if err := rows.Scan(&kind, &query, &tool, &mode, &bundle, &times, &results, &top, &low, &first, &last, &entry, &searches, &empty, &weak, &words, &since,
			&askedAll, &askedEmpty, &askedWeak, &recovered); err != nil {
			return nil, fmt.Errorf("query misses: %w", mapErr(err))
		}
		if kind == 0 {
			out.Searches, out.Empty, out.Weak, out.Words = searches, empty, weak, words
			out.Attempts = store.QueryAttempts{Searches: askedAll, Empty: askedEmpty, Weak: askedWeak, Recovered: recovered}
			if since.Valid {
				oldest := utc(since.Time)
				out.Since = &oldest
			}
			continue
		}
		row := store.QueryMiss{
			Query: query, BundleID: bundle, Tool: tool, Mode: mode, Times: times, Results: results, Entry: entry.Int64,
			FirstAt: utc(first.Time), LastAt: utc(last.Time),
		}
		if top.Valid {
			score := float32(top.Float64)
			row.TopScore = &score
		}
		if low.Valid {
			weakly := low.Bool
			row.LowConfidence = &weakly
		}
		out.Rows = append(out.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query misses: %w", mapErr(err))
	}
	if len(out.Rows) > limit {
		out.Rows, out.More = out.Rows[:limit], true
	}
	return out, nil
}

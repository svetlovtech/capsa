package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The pulse is what the console counts when its two listings do not hold a month of the change feed and of the
// query log. Each walk is one statement over the window — from since to the newest row — newest first, cut to
// a number of rows. Each answers identifiers and counters alone: of a logged search the walk never reads the
// text that was searched.

const (
	// pulseChangesSQL walks the change feed: the rows the feed shows, at or since the time. The kinds are a
	// parameter; the bundle restriction is one more filter of the statement.
	pulseChangesSQL = `SELECT at, action, COALESCE(data->>'actor', '') FROM audit_log
	WHERE changed AND action = ANY($1) AND at >= $2`
	pulseChangesOfBundles = ` AND bundle_id = ANY($%d)`
	pulseChangesOrder     = ` ORDER BY seq DESC LIMIT $%d`

	// pulseQueriesSQL walks the query log. Of a row it reads the time, the latency, the count of the results,
	// the bundle and the token that searched: the query's text is never named.
	pulseQueriesSQL = `SELECT at, COALESCE((data->>'latency_ms')::bigint, 0), COALESCE((data->>'results')::bigint, 0),
	COALESCE(data->>'bundle', ''), COALESCE(data->>'token_id', '') FROM query_log WHERE at >= $1`
	pulseQueriesOfBundles = ` AND data->>'bundle' = ANY($%d)`
	pulseQueriesOrder     = ` ORDER BY id DESC LIMIT $%d`
)

// pulseBound is whether a walk answered all the rows of its window: true when it was cut at the number of rows
// asked for.
func pulseBound(kept, atRows int) bool { return kept >= atRows }

// pulseChangesStatement is the walk of the change feed over its window: the rows at or since the time, of the
// given bundles when any is given, the newest first, at most atRows of them.
func pulseChangesStatement(since time.Time, bundleIDs []string, atRows int) (statement string, args []any) {
	statement = pulseChangesSQL
	args = []any{store.ChangeKinds(), since}
	if len(bundleIDs) > 0 {
		args = append(args, bundleIDs)
		statement += fmt.Sprintf(pulseChangesOfBundles, len(args))
	}
	args = append(args, max(atRows, 0))
	return statement + fmt.Sprintf(pulseChangesOrder, len(args)), args
}

// ChangeTicks walks the change feed back from its head to since: the rows the feed shows (its kinds; a write
// that changed something), of the given bundles only — none given, every bundle; given, a row of another
// bundle, or of none, never appears, as in the feed. Newest first. The walk answers at most atRows rows, the
// newest; then cut is true.
func (s *Store) ChangeTicks(ctx context.Context, since time.Time, bundleIDs []string, atRows int) ([]store.ChangeTick, bool, error) {
	out := []store.ChangeTick{}
	statement, args := pulseChangesStatement(since, bundleIDs, atRows)
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, false, fmt.Errorf("the pulse's changes: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t store.ChangeTick
		if err := rows.Scan(&t.At, &t.Kind, &t.Actor); err != nil {
			return nil, false, fmt.Errorf("the pulse's changes: %w", mapErr(err))
		}
		t.At = utc(t.At)
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("the pulse's changes: %w", mapErr(err))
	}
	return out, pulseBound(len(out), atRows), nil
}

// pulseQueriesStatement is the walk of the query log over its window, as pulseChangesStatement is the feed's.
func pulseQueriesStatement(since time.Time, bundleIDs []string, atRows int) (statement string, args []any) {
	statement = pulseQueriesSQL
	args = []any{since}
	if len(bundleIDs) > 0 {
		args = append(args, bundleIDs)
		statement += fmt.Sprintf(pulseQueriesOfBundles, len(args))
	}
	args = append(args, max(atRows, 0))
	return statement + fmt.Sprintf(pulseQueriesOrder, len(args)), args
}

// QueryTicks walks the query log back from its newest row to since, of the given bundles only: none given,
// every row; given, a row that searched one of them and never a row that searched every bundle. Newest first.
// A tick carries the row's bundle, the token that searched ("" when the row has none), the latency and the
// count of the results. The walk answers at most atRows rows, the newest — the restriction is a filter of the
// statement, so the bound is met by the rows answered — and then cut is true.
func (s *Store) QueryTicks(ctx context.Context, since time.Time, bundleIDs []string, atRows int) ([]store.QueryTick, bool, error) {
	out := []store.QueryTick{}
	statement, args := pulseQueriesStatement(since, bundleIDs, atRows)
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, false, fmt.Errorf("the pulse's queries: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t store.QueryTick
		if err := rows.Scan(&t.At, &t.LatencyMs, &t.Results, &t.BundleID, &t.TokenID); err != nil {
			return nil, false, fmt.Errorf("the pulse's queries: %w", mapErr(err))
		}
		t.At = utc(t.At)
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("the pulse's queries: %w", mapErr(err))
	}
	return out, pulseBound(len(out), atRows), nil
}

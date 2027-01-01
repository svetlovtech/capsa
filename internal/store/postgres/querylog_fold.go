package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The fold of the query log. Every search writes a row, and no read of the statistics may walk the whole log.
// The sums are kept in the counters instead: a row a tool, and a watermark — the id of the last row a fold
// took. A fold moves one page of rows into them, away from the search's path. The janitor folds a page a
// pass; the statistics read the counters and the rows after the watermark. The watermark is a row's id, which
// is unique where the time ties at a millisecond: a page the limit ends inside a millisecond loses nothing,
// because the rows after it stand after the watermark.

// foldGrace is how long a row is left unfolded after the server stamped it: a row can commit after a row
// stamped later than it, and a fold that stopped at the head would pass it by for good.
const foldGrace = time.Minute

// foldRow is what a fold's page reads of a row.
type foldRow struct {
	id               int64
	tool, mode       string
	latency, results int64
	at               time.Time
}

// watermark reads the fold's watermark: the id of the last row a fold took, and whether a fold ever landed.
func watermark(ctx context.Context, tx *sql.Tx) (id int64, value float64, folded bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT value FROM counters WHERE name = $1`, queryLogCounter).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, mapErr(err)
	}
	return int64(value), value, true, nil
}

// foldPage reads the page a fold takes: the rows after the watermark by their id, at most limit — and keeps
// what one fold may take of it, the rows up to the first younger than the grace. Every row kept is older than
// the grace; the others stand after the watermark and wait for the next page. An empty page folds nothing.
func foldPage(ctx context.Context, tx *sql.Tx, limit int, wm int64, folded bool, now time.Time) ([]foldRow, error) {
	q := `SELECT id, tool, mode, at, (data->>'latency_ms')::bigint, (data->>'results')::bigint FROM query_log`
	var args []any
	if folded {
		q += ` WHERE id > $1`
		args = append(args, wm)
	}
	args = append(args, limit)
	rows, err := tx.QueryContext(ctx, q+fmt.Sprintf(` ORDER BY id LIMIT $%d`, len(args)), args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var page []foldRow
	for rows.Next() {
		var r foldRow
		if err := rows.Scan(&r.id, &r.tool, &r.mode, &r.at, &r.latency, &r.results); err != nil {
			return nil, mapErr(err)
		}
		r.at = utc(r.at)
		page = append(page, r)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return cutFoldPage(page, now.Add(-foldGrace)), nil
}

// cutFoldPage keeps of a fold's page what one fold may take: the rows up to the first younger than the grace.
// The others stand after the watermark and wait for the next page. A page the limit ends inside a millisecond
// is taken as it is: the watermark is a row's id, so the rows after it are never passed by.
func cutFoldPage(page []foldRow, cutoff time.Time) []foldRow {
	n := 0
	for n < len(page) && !page[n].at.After(cutoff) {
		n++
	}
	return page[:n]
}

// FoldQueryLog folds at most limit rows of the query log into the counters and answers how many it took. One
// transaction: the page, the watermark moved by a compare-and-set, the counters grown. The watermark moves
// only from the value the page was read after, so a page sent again — or sent by two callers at once — lands
// once: a refused repeat answers 0 and no error, and nothing of it is written. An empty page writes nothing.
// now is the caller's clock; ahead of the server's it only delays the fold, never loses a row.
func (s *Store) FoldQueryLog(ctx context.Context, limit int, now time.Time) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	var took int
	err := s.transact(ctx, func(tx *sql.Tx) error {
		wm, expected, folded, err := watermark(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := foldPage(ctx, tx, limit, wm, folded, now)
		if err != nil || len(rows) == 0 {
			return err
		}
		last := rows[len(rows)-1]
		// A fold that never landed makes the watermark's row.
		moved, err := tx.ExecContext(ctx, `INSERT INTO counters (name, value, last_at) VALUES ($1, $2, $3)
			ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value, last_at = EXCLUDED.last_at
			WHERE counters.value = $4`, queryLogCounter, float64(last.id), last.at, expected)
		if err != nil {
			return mapErr(err)
		}
		n, err := moved.RowsAffected()
		if err != nil {
			return mapErr(err)
		}
		if n == 0 {
			return nil
		}
		if err := growCounters(ctx, tx, rows); err != nil {
			return err
		}
		took = len(rows)
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("the query log's fold: %w", err)
	}
	return took, nil
}

// growCounters adds one page up per tool into the counters, in one statement: a row is grown where it stands
// and made with the page's sums where it does not. A tool's last use is the newest row of its own in the page.
func growCounters(ctx context.Context, tx *sql.Tx, rows []foldRow) error {
	type sum struct {
		calls, vector, latency, results int64
		last                            time.Time
	}
	byTool := map[string]*sum{}
	var tools []string
	for _, r := range rows {
		s := byTool[r.tool]
		if s == nil {
			s = &sum{}
			byTool[r.tool] = s
			tools = append(tools, r.tool)
		}
		s.calls++
		switch strings.TrimSuffix(r.mode, "+rerank") {
		case "vector", "hybrid":
			s.vector++
		}
		s.latency += r.latency
		s.results += r.results
		if r.at.After(s.last) {
			s.last = r.at
		}
	}
	calls := make([]int64, len(tools))
	vector := make([]int64, len(tools))
	latency := make([]int64, len(tools))
	results := make([]int64, len(tools))
	last := make([]time.Time, len(tools))
	for i, tool := range tools {
		s := byTool[tool]
		calls[i], vector[i], latency[i], results[i], last[i] = s.calls, s.vector, s.latency, s.results, s.last
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO counters (name, calls, vector_calls, latency_sum, results_sum, last_at)
		SELECT $1 || tool, calls, vector_calls, latency_sum, results_sum, last_at
		FROM unnest($2::text[], $3::bigint[], $4::bigint[], $5::bigint[], $6::bigint[], $7::timestamptz[])
			AS page(tool, calls, vector_calls, latency_sum, results_sum, last_at)
		ON CONFLICT (name) DO UPDATE SET
			calls = counters.calls + EXCLUDED.calls,
			vector_calls = counters.vector_calls + EXCLUDED.vector_calls,
			latency_sum = counters.latency_sum + EXCLUDED.latency_sum,
			results_sum = counters.results_sum + EXCLUDED.results_sum,
			last_at = GREATEST(counters.last_at, EXCLUDED.last_at)`,
		queryLogCounter, tools, calls, vector, latency, results, last)
	if err != nil {
		return mapErr(err)
	}
	return nil
}

// prunePageSQL is the prune's page: the folded rows older than before, the oldest first, at most limit of them.
const prunePageSQL = `SELECT id FROM query_log WHERE id <= $1 AND at < $2 ORDER BY at, id LIMIT $3`

// PruneQueryLog deletes at most limit logged searches older than before — folded rows alone: the rows up to
// the watermark are the rows a fold counted, so no row is deleted before a fold has counted it, and a log
// never folded keeps every row. One statement, the oldest rows first. The statistics lose nothing: the
// counters hold what was counted. It answers how many it deleted.
func (s *Store) PruneQueryLog(ctx context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	var gone int64
	err := s.transact(ctx, func(tx *sql.Tx) error {
		wm, _, folded, err := watermark(ctx, tx)
		if err != nil || !folded {
			return err
		}
		// The watermark read here is never ahead of the rows a fold has counted: a fold that lands after the
		// read moves it on, and its rows are not under this bound.
		deleted, err := tx.ExecContext(ctx, `DELETE FROM query_log WHERE id IN (`+prunePageSQL+`)`, wm, before, limit)
		if err != nil {
			return mapErr(err)
		}
		if gone, err = deleted.RowsAffected(); err != nil {
			return mapErr(err)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("the query log's prune: %w", err)
	}
	return int(gone), nil
}

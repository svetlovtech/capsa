package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A logged search is one row of the query log. The columns are what a statement filters, orders or sums by —
// the time, the tool, the mode — and the rest is one jsonb. The query is content: it is stored as written, and
// no statement reads it but one that answers the row.

// queryLogCounter is the name of the fold's watermark among the counters; a tool's counter is named by it and
// the tool after.
const queryLogCounter = "query_log:"

// queryLogData is what a row of the query log carries in its data.
type queryLogData struct {
	TokenID   string   `json:"token_id,omitempty"`
	Query     string   `json:"query"`
	Bundle    string   `json:"bundle,omitempty"`
	LatencyMs int64    `json:"latency_ms"`
	Results   int      `json:"results"`
	TopScore  *float32 `json:"top_score,omitempty"`
	Hits      []string `json:"hits,omitempty"`
	// LowConfidence is the search's own signal; absent on a row logged without it.
	LowConfidence *bool `json:"low_confidence,omitempty"`
	// Similar says the nearest words alone answered; absent on a row that answered by its terms and on one
	// logged without marks.
	Similar *bool `json:"similar,omitempty"`
}

// queryLogColumns is what a read of one row selects, in scanQuery's order.
const queryLogColumns = `id, at, tool, mode, data`

// keptHits is what a row keeps of the keys it is given: the first store.QueryLogHits, an empty one left out.
func keptHits(hits []string) []string {
	var out []string
	for _, key := range hits {
		if key == "" {
			continue
		}
		out = append(out, key)
		if len(out) == store.QueryLogHits {
			break
		}
	}
	return out
}

// scanQuery decodes one row of queryLogColumns: the search as it is stored, its time the server's, in UTC. A
// row that does not decode is an error.
func scanQuery(scan func(dest ...any) error) (store.QueryLogEntry, error) {
	var (
		e   store.QueryLogEntry
		raw []byte
	)
	if err := scan(&e.ID, &e.CreatedAt, &e.Tool, &e.Mode, &raw); err != nil {
		return store.QueryLogEntry{}, err
	}
	var d queryLogData
	if err := json.Unmarshal(raw, &d); err != nil {
		return store.QueryLogEntry{}, fmt.Errorf("a logged search: %w", err)
	}
	e.Query, e.TokenID, e.Bundle = d.Query, d.TokenID, d.Bundle
	e.LatencyMs, e.Results, e.TopScore, e.Hits = int(d.LatencyMs), d.Results, d.TopScore, d.Hits
	e.CreatedAt = utc(e.CreatedAt)
	return e, nil
}

// queries reads the rows a FROM clause names, newest id first or as the clause orders them. An empty answer is
// an empty list.
func (s *Store) queries(ctx context.Context, from string, args ...any) ([]store.QueryLogEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+queryLogColumns+` `+from, args...) //nolint:gosec // the clause is made of this file's constants; a value is a parameter
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	out := []store.QueryLogEntry{}
	for rows.Next() {
		e, err := scanQuery(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// QueryLog records one search in a transaction of its own: the row alone, with no counter and no audit row, so
// a search never waits for the change feed's number. The send options change nothing: a transaction is always
// awaited. marks is the search's own, kept as written: nil keeps neither key, and such a row is neither
// weak nor similar to a reader of the list.
func (s *Store) QueryLog(ctx context.Context, tokenID, tool, query, bundleID, mode string, latency time.Duration, results int, topScore *float32, hits []string, marks *store.QueryLogMarks, _ ...store.SendOption) error {
	var low, similar *bool
	if marks != nil {
		low, similar = &marks.LowConfidence, &marks.Similar
	}
	raw, err := json.Marshal(queryLogData{
		TokenID: tokenID, Query: query, Bundle: bundleID, LatencyMs: latency.Milliseconds(),
		Results: results, TopScore: topScore, LowConfidence: low, Similar: similar, Hits: keptHits(hits),
	})
	if err != nil {
		return fmt.Errorf("query log: %w", err)
	}
	// The id is the row's own: unique where the time ties at a millisecond, and the newest-first listing's key.
	// The time is the server's clock at the start of its millisecond, the column's own scale. Stored as the
	// server rounds it, a record named the half-millisecond after the search: a window ending between the two
	// — the trends', at the clock of the process that asked it — left the row in neither of its weeks.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO query_log (at, tool, mode, data)
		VALUES (date_trunc('milliseconds', clock_timestamp()), $1, $2, $3::jsonb)`, tool, mode, raw); err != nil {
		return fmt.Errorf("query log: %w", mapErr(err))
	}
	return nil
}

// bestScoresSQL is the read of a base's history: the best scores of one mode's searches over a window, a row
// that answered a row and not by the nearest words. The window bounds it on the index of at; the rest is a
// filter on the rows it names. The base is read as the misses read it, an empty one for the searches of every
// base. A score that is not a number is not a row's.
const bestScoresSQL = `SELECT COALESCE(data->>'bundle', ''), (data->>'top_score')::real
FROM query_log
WHERE at >= $1 AND mode = $2 AND COALESCE((data->>'results')::integer, 0) > 0
	AND COALESCE((data->>'similar')::boolean, false) IS NOT TRUE AND data->>'top_score' IS NOT NULL`

// BestScores is, by base, the best scores of the logged searches of one mode over [since, the read): the rows
// that answered a row and not by the nearest words. Read from the rows by the index of at — never from the
// fold's counters, which keep sums and no score — so a folded row still counts as one search, and a row the
// prune took counts no more. An empty log is an empty map.
func (s *Store) BestScores(ctx context.Context, since time.Time, mode string) (map[string][]float32, error) {
	rows, err := s.db.QueryContext(ctx, bestScoresSQL, since, mode)
	if err != nil {
		return nil, fmt.Errorf("best scores: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]float32{}
	for rows.Next() {
		var (
			bundle string
			score  float32
		)
		if err := rows.Scan(&bundle, &score); err != nil {
			return nil, fmt.Errorf("best scores: %w", mapErr(err))
		}
		out[bundle] = append(out[bundle], score)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("best scores: %w", mapErr(err))
	}
	return out, nil
}

// RecentQueries returns the newest logged searches by their id. A limit of zero or less is no rows.
func (s *Store) RecentQueries(ctx context.Context, limit int) ([]store.QueryLogEntry, error) {
	if limit <= 0 {
		return []store.QueryLogEntry{}, nil
	}
	return s.queries(ctx, `FROM query_log ORDER BY id DESC LIMIT $1`, limit)
}

// QueriesBefore returns up to limit logged searches, newest first: below the id before when it is above zero,
// else from the newest, and of the tool and the mode when they are named. A limit of zero or less is no rows.
func (s *Store) QueriesBefore(ctx context.Context, before int64, tool, mode string, limit int) ([]store.QueryLogEntry, error) {
	if limit <= 0 {
		return []store.QueryLogEntry{}, nil
	}
	var (
		conds []string
		args  []any
	)
	if before > 0 {
		conds, args = append(conds, "id < $1"), append(args, before)
	}
	for _, equal := range []struct{ column, value string }{{"tool", tool}, {"mode", mode}} {
		if equal.value != "" {
			args = append(args, equal.value)
			conds = append(conds, fmt.Sprintf("%s = $%d", equal.column, len(args)))
		}
	}
	from := `FROM query_log`
	if len(conds) > 0 {
		from += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	args = append(args, limit)
	return s.queries(ctx, from+fmt.Sprintf(` ORDER BY id DESC LIMIT $%d`, len(args)), args...)
}

// QueryByID is one logged search by its id, so that a history row is read by its number and a query text
// travels in no URL. No row with the id is ErrNotFound.
func (s *Store) QueryByID(ctx context.Context, id int64) (store.QueryLogEntry, error) {
	e, err := scanQuery(s.db.QueryRowContext(ctx, `SELECT `+queryLogColumns+` FROM query_log WHERE id = $1`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return store.QueryLogEntry{}, fmt.Errorf("query by id %d: %w", id, store.ErrNotFound)
	}
	if err != nil {
		return store.QueryLogEntry{}, fmt.Errorf("query by id: %w", mapErr(err))
	}
	return e, nil
}

// queryStatsSQL adds up the folded counters and the unfolded tail in one statement, so the two are one
// snapshot: the tail is every row after the watermark, the last row a fold took, and no answer walks the folded
// log. A tool is a row from either, the two summed here.
const queryStatsSQL = `WITH folded AS (
	SELECT substr(name, $1) AS tool, calls, vector_calls, latency_sum::bigint AS latency_sum, results_sum, last_at
	FROM counters
	WHERE starts_with(name, $2) AND name <> $2
), tail AS (
	SELECT tool, count(*)::bigint AS calls,
		count(*) FILTER (WHERE split_part(mode, '+', 1) IN ('vector', 'hybrid'))::bigint AS vector_calls,
		sum((data->>'latency_ms')::bigint) AS latency_sum,
		sum((data->>'results')::bigint) AS results_sum,
		max(at) AS last_at
	FROM query_log
	WHERE id > COALESCE((SELECT value::bigint FROM counters WHERE name = $2), 0)
	GROUP BY tool
)
SELECT tool, calls, vector_calls, latency_sum, results_sum, last_at FROM folded
UNION ALL
SELECT tool, calls, vector_calls, latency_sum, results_sum, last_at FROM tail`

// QueryStats aggregates the query log per tool: the calls, how many of them asked the vectors (the modes
// whose base is `vector` or `hybrid`, a `+rerank` suffix apart), the mean latency and result count, and when
// the tool was last used. Ordered by tool. A log with no row and no counter aggregates to nothing.
func (s *Store) QueryStats(ctx context.Context) ([]store.QueryStats, error) {
	rows, err := s.db.QueryContext(ctx, queryStatsSQL, len(queryLogCounter)+1, queryLogCounter)
	if err != nil {
		return nil, fmt.Errorf("query stats: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	type sums struct {
		calls, vector, latency, results int64
		last                            sql.NullTime
	}
	byTool := map[string]*sums{}
	for rows.Next() {
		var (
			tool    string
			calls   int64
			vector  int64
			latency int64
			results int64
			last    sql.NullTime
		)
		if err := rows.Scan(&tool, &calls, &vector, &latency, &results, &last); err != nil {
			return nil, fmt.Errorf("query stats: %w", mapErr(err))
		}
		s := byTool[tool]
		if s == nil {
			s = &sums{}
			byTool[tool] = s
		}
		s.calls += calls
		s.vector += vector
		s.latency += latency
		s.results += results
		if last.Valid && (!s.last.Valid || last.Time.After(s.last.Time)) {
			s.last = last
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query stats: %w", mapErr(err))
	}
	out := make([]store.QueryStats, 0, len(byTool))
	for tool, s := range byTool {
		stat := store.QueryStats{Tool: tool, Calls: s.calls, VectorCalls: s.vector}
		if s.calls > 0 {
			stat.AvgLatencyMs = float64(s.latency) / float64(s.calls)
			stat.AvgResults = float64(s.results) / float64(s.calls)
		}
		if s.last.Valid {
			last := utc(s.last.Time)
			stat.LastUsedAt = &last
		}
		out = append(out, stat)
	}
	slices.SortFunc(out, func(a, b store.QueryStats) int { return strings.Compare(a.Tool, b.Tool) })
	return out, nil
}

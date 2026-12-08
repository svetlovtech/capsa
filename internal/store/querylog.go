package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The properties of a logged search, as the listing and the statistics read
// them.
var queryLogProps = []string{"nid", "tool", "query", "mode", "latency_ms", "results", "top_score", "token_id", "bundle", "hits", "at"}

// QueryLogHits is how many concepts a logged search keeps: the keys of the
// first hits of its answer, a concept once — the most a picture of the log
// lights for one search, and the most a row carries.
const QueryLogHits = 8

// QueryLog records one search — the query log is what tells whether the
// agents use the memory. topScore may be nil (no results); bundleID is the
// bundle searched, "" for every bundle. hits are the keys (`slug/path`) of
// the concepts the search answered, in the answer's order: the first
// QueryLogHits are kept as `hits`, and none makes no property — a row
// written before holds none. The query is stored as written, like every
// content value. The row is a node of its own, with no counter and no
// audit row: a search must not contend with the audit sequence.
//
// The row records use, not knowledge: the service sends it unawaited after
// every search (Unawaited; doc.go, "A sequence of requests" — the
// exception), and nothing waits for a flush of the write-ahead log on it.
func (r *Repo) QueryLog(ctx context.Context, tokenID, tool, query, bundleID, mode string, latency time.Duration, results int, topScore *float32, hits []string, opts ...SendOption) error {
	w := newWrite("query_log")
	props := helix.Props{
		helix.Prop("tool", w.Str("tool", tool)),
		helix.Prop("query", w.Str("query", query)),
		helix.Prop("mode", w.Str("mode", mode)),
		helix.Prop("latency_ms", w.I64("latency_ms", latency.Milliseconds())),
		helix.Prop("results", w.I64("results", int64(results))),
		helix.Prop("at", helix.ExprTimestamp()),
	}
	if tokenID != "" {
		props = append(props, helix.Prop("token_id", w.Str("token_id", tokenID)))
	}
	if bundleID != "" {
		props = append(props, helix.Prop("bundle", w.Str("bundle", bundleID)))
	}
	if topScore != nil {
		props = append(props, helix.Prop("top_score", helix.F32(*topScore)))
	}
	if kept := queryLogHits(hits); len(kept) > 0 {
		props = append(props, helix.Prop("hits", w.Strs("hits", kept)))
	}
	w.Bind("q", helix.G().AddN(helixdb.LabelQueryLog, props))
	// nid is the node's own id — the newest-first listing's key, unique
	// where `at` ties at a millisecond. ExprID() inside the add_n is not
	// it (a bare create has no current element): the entry after sets it.
	w.When("nid", "q", helix.G().N(helix.NodeVar("q")).SetProperty("nid", helix.ExprID()))
	if _, err := r.Send(ctx, w, opts...); err != nil {
		return fmt.Errorf("query log: %w", mapErr(err))
	}
	return nil
}

// queryLogHits is what a row keeps of the keys it is given: the first
// QueryLogHits, an empty one left out.
func queryLogHits(hits []string) []string {
	var out []string
	for _, key := range hits {
		if key == "" {
			continue
		}
		out = append(out, key)
		if len(out) == QueryLogHits {
			break
		}
	}
	return out
}

// RecentQueries returns the newest logged searches, by `nid` — the node's
// own id, which does not tie as `at` does. limit of zero or less is no rows.
func (r *Repo) RecentQueries(ctx context.Context, limit int) ([]QueryLogEntry, error) {
	if limit <= 0 {
		return []QueryLogEntry{}, nil
	}
	// The bound is below the smallest id a node has: 0, in a fresh graph.
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelQueryLog).After("nid", int64(-1)).Desc("nid").Limit(limit).Props(queryLogProps...))
	if err != nil {
		return nil, opErr("recent queries", err)
	}
	out := make([]QueryLogEntry, len(rows))
	for i := range rows {
		e, err := queryEntryOf(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("recent queries: %w", err)
		}
		out[i] = e
	}
	return out, nil
}

// QueriesBefore returns up to limit logged searches, newest first — below
// the id before when it is above zero, else from the newest — of the given
// tool and mode when named: each is a filter on its equality index
// (query_log.tool, query_log.mode) beside the one bound. A row's bundle is a
// property alone, with no index on it, so there is no filter by one. limit
// of zero or less is no rows.
func (r *Repo) QueriesBefore(ctx context.Context, before int64, tool, mode string, limit int) ([]QueryLogEntry, error) {
	if limit <= 0 {
		return []QueryLogEntry{}, nil
	}
	page := NewPage(helixdb.LabelQueryLog)
	if before > 0 {
		page.Before("nid", before)
	} else {
		page.After("nid", int64(-1)) // the bound is below the smallest id a node has
	}
	if tool != "" {
		page.Eq("tool", tool)
	}
	if mode != "" {
		page.Eq("mode", mode)
	}
	rows, err := r.Rows(ctx, page.Desc("nid").Limit(limit).Props(queryLogProps...))
	if err != nil {
		return nil, opErr("queries before", err)
	}
	out := make([]QueryLogEntry, len(rows))
	for i := range rows {
		e, err := queryEntryOf(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("queries before: %w", err)
		}
		out[i] = e
	}
	return out, nil
}

// QueryByID is one logged search by its id — the node's own id, on its
// unique index — so that a history row is read by its number and a query
// text travels in no URL. ErrNotFound when no row has the id.
func (r *Repo) QueryByID(ctx context.Context, id int64) (QueryLogEntry, error) {
	row, found, err := r.One(ctx, helixdb.LabelQueryLog, "nid", id, queryLogProps...)
	if err != nil {
		return QueryLogEntry{}, opErr("query by id", err)
	}
	if !found {
		return QueryLogEntry{}, fmt.Errorf("query by id %d: %w", id, ErrNotFound)
	}
	e, err := queryEntryOf(row)
	if err != nil {
		return QueryLogEntry{}, fmt.Errorf("query by id: %w", err)
	}
	return e, nil
}

// queryEntryOf is one logged search as the listings and the row's read
// answer it: the identifiers a row stores and no listing read before — who
// asked, of what bundle, and the concepts it answered — are read when the
// row has them; a row written without one reads without it.
func queryEntryOf(row *Row) (QueryLogEntry, error) {
	e := QueryLogEntry{
		ID:        row.Int64("nid"),
		Tool:      row.Str("tool"),
		Query:     row.Str("query"),
		Mode:      row.Str("mode"),
		LatencyMs: row.Int("latency_ms"),
		Results:   row.Int("results"),
		CreatedAt: row.Time("at"),
		TokenID:   row.Str("token_id"),
		Bundle:    row.Str("bundle"),
	}
	if row.Has("top_score") {
		score := row.Float32("top_score")
		e.TopScore = &score
	}
	if row.Has("hits") {
		e.Hits = row.Strs("hits")
	}
	return e, row.Err()
}

// QueryStats aggregates the query log per tool: the calls, how many of them
// in the vector mode (`vector` exactly: `vector+rerank` is another mode), the
// mean latency and result count, and when the tool was last used. Ordered by
// tool. It reads the counters the fold keeps and the unfolded tail after the
// watermark — pages by `at`, walked to their end and added up here — and
// never the label: no answer grows with the folded log. The tail is the rows
// of the last grace once the fold is caught up. A backlog left for the
// janitor — every log written before the fold existed — costs a page of it,
// here as in the fold, and the statistics are true all the same; a full
// page is cut at a whole millisecond, so the next one, bound after the last
// row kept, reads that millisecond from its start.
func (r *Repo) QueryStats(ctx context.Context) ([]QueryStats, error) {
	counters, err := r.queryLogCounters(ctx)
	if err != nil {
		return nil, err
	}
	if err := r.addQueryLogTail(ctx, counters); err != nil {
		return nil, err
	}
	out := make([]QueryStats, 0, len(counters.tools))
	for tool, s := range counters.tools {
		stat := QueryStats{Tool: tool, Calls: s.calls, VectorCalls: s.vector}
		if s.calls > 0 {
			stat.AvgLatencyMs = float64(s.latency) / float64(s.calls)
			stat.AvgResults = float64(s.results) / float64(s.calls)
		}
		if !s.last.IsZero() {
			stat.LastUsedAt = &s.last
		}
		out = append(out, stat)
	}
	slices.SortFunc(out, func(a, b QueryStats) int { return strings.Compare(a.Tool, b.Tool) })
	return out, nil
}

// addQueryLogTail reads the unfolded tail of the query log into the counters:
// the rows after the fold's watermark, page by page in the order of `at` — a
// full page is cut at a whole millisecond and the next one is bound after its
// last row kept; a short page is the last. Every row is read before it is
// added.
func (r *Repo) addQueryLogTail(ctx context.Context, counters *queryLogCounters) error {
	bound := queryLogBound(counters.watermark)
	for {
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelQueryLog).After("at", bound).Asc("at").
			Limit(queryLogTailRows).Props("tool", "mode", "latency_ms", "results", "at"))
		if err != nil {
			return opErr("query stats", err)
		}
		for i := range rows {
			if err := rows[i].Err(); err != nil {
				return fmt.Errorf("query stats: %w", err)
			}
		}
		full := len(rows) == queryLogTailRows
		if full {
			rows = cutQueryLogBefore(rows, rows[len(rows)-1].Time("at"))
		}
		addQueryLogRows(counters.tools, rows)
		if !full {
			return nil
		}
		bound = Millis(rows[len(rows)-1].Time("at"))
	}
}

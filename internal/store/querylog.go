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
var queryLogProps = []string{"nid", "tool", "query", "mode", "latency_ms", "results", "top_score", "at"}

// QueryLog records one search — the query log is what tells whether the
// agents use the memory. topScore may be nil (no results); bundleID is the
// bundle searched, "" for every bundle. The query is stored as written, like
// every content value. The row is a node of its own, with no counter and no
// audit row: a search must not contend with the audit sequence.
//
// The row records use, not knowledge: the service sends it unawaited after
// every search (Unawaited; doc.go, "A sequence of requests" — the
// exception), and nothing waits for a flush of the write-ahead log on it.
func (r *Repo) QueryLog(ctx context.Context, tokenID, tool, query, bundleID, mode string, latency time.Duration, results int, topScore *float32, opts ...SendOption) error {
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
		e := QueryLogEntry{
			ID:        rows[i].Int64("nid"),
			Tool:      rows[i].Str("tool"),
			Query:     rows[i].Str("query"),
			Mode:      rows[i].Str("mode"),
			LatencyMs: rows[i].Int("latency_ms"),
			Results:   rows[i].Int("results"),
			CreatedAt: rows[i].Time("at"),
		}
		if rows[i].Has("top_score") {
			score := rows[i].Float32("top_score")
			e.TopScore = &score
		}
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("recent queries: %w", err)
		}
		out[i] = e
	}
	return out, nil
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
	bound := queryLogBound(counters.watermark)
	for {
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelQueryLog).After("at", bound).Asc("at").
			Limit(queryLogTailRows).Props("tool", "mode", "latency_ms", "results", "at"))
		if err != nil {
			return nil, opErr("query stats", err)
		}
		for i := range rows {
			if err := rows[i].Err(); err != nil {
				return nil, fmt.Errorf("query stats: %w", err)
			}
		}
		full := len(rows) == queryLogTailRows
		if full {
			rows = cutQueryLogBefore(rows, rows[len(rows)-1].Time("at"))
		}
		addQueryLogRows(counters.tools, rows)
		if !full {
			break
		}
		bound = Millis(rows[len(rows)-1].Time("at"))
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

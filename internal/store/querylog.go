package store

import (
	"context"
	"encoding/json"
	"fmt"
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
// tool. The aggregates are the engine's — groupCount over the label in the
// server, and per tool the means and the newest row through the `tool`
// index — never every row over the wire.
func (r *Repo) QueryStats(ctx context.Context) ([]QueryStats, error) {
	q := helix.ReadQuery("query_stats")
	q.VarAs("calls", helix.G().NWithLabel(helixdb.LabelQueryLog).GroupCount("tool"))
	q.VarAs("vector", helix.G().NWithLabel(helixdb.LabelQueryLog).Where(helix.PredEq("mode", "vector")).GroupCount("tool"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("calls", "vector"), &out); err != nil {
		return nil, opErr("query stats", err)
	}
	calls, err := counted(out["calls"])
	if err != nil {
		return nil, fmt.Errorf("query stats: %w", err)
	}
	vector, err := counted(out["vector"])
	if err != nil {
		return nil, fmt.Errorf("query stats: the vector calls: %w", err)
	}
	if len(calls) == 0 {
		return nil, nil
	}
	// Per tool, in one request: the two means and the newest row's time —
	// aggregateBy reads numbers, so `at` of the newest row is a page's.
	q = helix.ReadQuery("query_stats_by_tool")
	names := make([]string, 0, 3*len(calls))
	vectorCalls := make(map[string]int64, len(vector))
	for _, c := range vector {
		vectorCalls[c.tool] = c.n
	}
	for i, c := range calls {
		lat, res, last := fmt.Sprintf("lat%d", i), fmt.Sprintf("res%d", i), fmt.Sprintf("last%d", i)
		source := helix.SourceEq("tool", q.ParamString(fmt.Sprintf("tool%d", i), c.tool))
		q.VarAs(lat, helix.G().NWithLabelWhere(helixdb.LabelQueryLog, source).AggregateBy(helix.AggregateMean, "latency_ms"))
		q.VarAs(res, helix.G().NWithLabelWhere(helixdb.LabelQueryLog, source).AggregateBy(helix.AggregateMean, "results"))
		// The newest row: one bound from below the lowest id, read backwards.
		q.VarAs(last, helix.G().
			NWithLabelWhere(helixdb.LabelQueryLog, helix.SourceAnd(source, helix.SourceGt("nid", q.ParamI64(fmt.Sprintf("low%d", i), -1)))).
			OrderBy("nid", helix.OrderDesc).Limit(1).ValueMap("at"))
		names = append(names, lat, res, last)
	}
	out = nil
	if err := r.read(ctx, q.Returning(names...), &out); err != nil {
		return nil, opErr("query stats", err)
	}
	stats := make([]QueryStats, len(calls))
	for i, c := range calls {
		s := QueryStats{Tool: c.tool, Calls: c.n, VectorCalls: vectorCalls[c.tool]}
		if s.AvgLatencyMs, err = meanOf(out[fmt.Sprintf("lat%d", i)], "latency_ms"); err != nil {
			return nil, fmt.Errorf("query stats: %w", err)
		}
		if s.AvgResults, err = meanOf(out[fmt.Sprintf("res%d", i)], "results"); err != nil {
			return nil, fmt.Errorf("query stats: %w", err)
		}
		last, err := Rows(out[fmt.Sprintf("last%d", i)])
		if err != nil {
			return nil, fmt.Errorf("query stats: %w", err)
		}
		if len(last) > 1 {
			return nil, fmt.Errorf("query stats: the newest row of %s answered %d rows where one was asked", c.tool, len(last))
		}
		if len(last) == 1 {
			s.LastUsedAt = last[0].TimePtr("at")
			if err := last[0].Err(); err != nil {
				return nil, fmt.Errorf("query stats: %w", err)
			}
		}
		stats[i] = s
	}
	return stats, nil
}

// toolCount is one group of a groupCount: the value and how many rows carry it.
type toolCount struct {
	tool string
	n    int64
}

// counted decodes a groupCount answer by tool: one object per value with its
// count, in the order the engine gives — by value.
func counted(raw json.RawMessage) ([]toolCount, error) {
	rows, err := Rows(raw)
	if err != nil {
		return nil, err
	}
	out := make([]toolCount, len(rows))
	for i := range rows {
		out[i] = toolCount{tool: rows[i].Str("tool"), n: rows[i].Int64("count")}
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// meanOf decodes an aggregateBy(mean) answer over a property: one object
// keyed by the property and the function — or a scalar for an empty stream,
// which is a mean of nothing.
func meanOf(raw json.RawMessage, prop string) (float64, error) {
	rows, err := Rows(raw)
	if err != nil {
		var scalar float64
		if json.Unmarshal(raw, &scalar) == nil {
			return 0, nil
		}
		return 0, err
	}
	switch len(rows) {
	case 0:
		return 0, nil
	case 1:
		mean := rows[0].Float64(prop + "_Mean")
		return mean, rows[0].Err()
	default:
		return 0, fmt.Errorf("an aggregate of %s answered %d rows where one was asked", prop, len(rows))
	}
}

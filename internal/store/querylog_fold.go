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

// The fold of the query log. Every search writes a row and no read may walk
// the label for the statistics again: at 16 µs a row, QueryStats over the
// label was 1.6 s at 100,000 rows (2026-12-05). The aggregates are kept in
// counters instead — one node a tool in the label Counter, and a watermark
// after which no row is folded yet — and a fold moves a page of rows into
// them, off the search's path: never in the request that writes the row (a
// counter grown there moved a write's p95 from 4.75 to 27.6 ms at eight
// writers). QueryStats reads the counters and the unfolded tail; the
// janitor folds a page a pass, and Stats folds a small one before it reads.

// QueryLogFoldPage is one page of the janitor's fold: about 55 ms a read and
// 5 ms a write at any depth of the log — a page costs its rows, not the
// label (2026-12-05).
const QueryLogFoldPage = 1000

// queryLogFoldGrace is how long a row is left unfolded after the server
// stamped it: a row can become visible after a row executed later than it
// was (12 of 9,000 under eight writers), and a fold that stopped at the
// head would pass it by for good.
const queryLogFoldGrace = time.Minute

// queryLogTailRows is a page of the unfolded tail, what QueryStats reads
// and walks to its end. The tail is the rows younger than the grace once the
// fold is caught up; longer, it is a backlog — true in the statistics, a
// page of it a read — and the janitor's, and Stats' next fold.
const queryLogTailRows = 1000

// queryLogCounterRows bounds the page of the counters: the watermark and a
// node a tool. No tool count comes near it.
const queryLogCounterRows = 1000

// counterProps is what a counter of the query log carries, the watermark's
// `value` among them.
var counterProps = []string{propName, "value", "calls", "vector_calls", "latency_sum", "results_sum", "last_at"}

// queryLogSum is what one tool's counter holds — and what a page adds up to.
type queryLogSum struct {
	calls, vector, latency, results int64 // latency_ms and results as sums
	last                            time.Time
}

// FoldQueryLog folds at most limit rows of the query log into the counters
// and returns how many it took. The page is the rows after the watermark by
// `at` — one bound, on the index — cut in Go at its end: rows younger than
// the grace stay for the next page, and where the limit cut a millisecond in
// two, that millisecond stays whole. The write is one request under a guard,
// the watermark where the page was read, so a page sent again — or sent by
// two processes at once — lands once: refused is 0 rows and no error. An
// empty page writes nothing. now is the caller's clock; ahead of the
// server's it only delays the fold, never loses a row.
func (r *Repo) FoldQueryLog(ctx context.Context, limit int, now time.Time) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	wm, _, err := r.queryLogWatermark(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := r.queryLogFoldPage(ctx, limit, wm, now)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return r.foldQueryLogRows(ctx, wm, rows)
}

// queryLogFoldPage is the page a fold takes: limit rows after the watermark
// by `at`, cut in Go at its end — rows younger than the grace stay for the
// next page, and a millisecond the limit cut in two stays whole — and read
// whole: a row that did not decode is an error. An empty page folds nothing.
func (r *Repo) queryLogFoldPage(ctx context.Context, limit int, wm int64, now time.Time) ([]Row, error) {
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelQueryLog).After("at", queryLogBound(wm)).Asc("at").Limit(limit).
		Props("tool", "mode", "latency_ms", "results", "at"))
	if err != nil {
		return nil, opErr("the fold's page", err)
	}
	rows = cutQueryLogPage(rows, len(rows) == limit, now.Add(-queryLogFoldGrace))
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("the fold's page: %w", err)
		}
	}
	return rows, nil
}

// foldQueryLogRows writes one page's fold in one guarded request: the sums of
// its rows go into the counters of the tools it names — made before the
// write, an idempotent request sent as often as it pleases — and the
// watermark moves to the page's last row. It answers how many rows it took:
// 0 and no error when the guard refused it (a page sent again, or by two
// processes at once, lands once).
func (r *Repo) foldQueryLogRows(ctx context.Context, wm int64, rows []Row) (int, error) {
	// The page is in the order of `at`: its last row is the newest.
	last := rows[len(rows)-1].Time("at")
	sums := make(map[string]*queryLogSum)
	addQueryLogRows(sums, rows)
	tools := make([]string, 0, len(sums))
	for tool := range sums {
		tools = append(tools, tool)
	}
	slices.Sort(tools)
	if err := r.ensureQueryLogCounters(ctx, tools); err != nil {
		return 0, err
	}
	ans, err := r.Send(ctx, queryLogFoldWrite(wm, sums, last))
	if err != nil {
		return 0, fmt.Errorf("the query log's fold: %w", mapErr(err))
	}
	if !ans.Has("_adv") {
		return 0, nil
	}
	return len(rows), nil
}

// QueryLogPrunePage is one page of the retention's delete: the oldest
// folded rows, about PRUNE_MS ms a page (2026-12-05, BenchmarkH1Prune).
const QueryLogPrunePage = 1000

// PruneQueryLog deletes at most limit rows of the query log older than
// before — folded rows only: the bound is the smaller of before and the
// millisecond after the watermark (a fold takes a page to a whole
// millisecond, so every row up to the watermark is counted), so no row is
// deleted before a fold has counted it, and a log never folded keeps every
// row. The page is the oldest rows under that one
// bound on `at`, in the index's order, dropped in one request; the
// statistics lose nothing, the counters hold what was counted. It returns
// how many it deleted: 0 when nothing is old enough — the janitor's pass
// stops on a page short of its limit.
func (r *Repo) PruneQueryLog(ctx context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	wm, folded, err := r.queryLogWatermark(ctx)
	if err != nil {
		return 0, err
	}
	if !folded {
		return 0, nil
	}
	bound := before
	if wmt := TimeAt(wm).Add(time.Millisecond); wmt.Before(bound) {
		bound = wmt
	}
	w := newWrite("query_log_prune")
	w.Bind("p", helix.G().NWithLabelWhere(helixdb.LabelQueryLog, helix.SourceLt("at", w.I64("before", Millis(bound)))).
		OrderBy("at", helix.OrderAsc).Limit(limit))
	w.DropNodes("d", "p", "p")
	ans, err := r.Send(ctx, w)
	if err != nil {
		return 0, fmt.Errorf("the query log's prune: %w", mapErr(err))
	}
	return ans.Len("p"), nil
}

// queryLogFoldWrite is the guarded fold of one page: every lane runs only
// when the watermark is where the page was read (wm), and it moves to hi.
// Sent again, the watermark is past wm and nothing is written. The tools'
// nodes are there — ensureQueryLogCounters made them.
func queryLogFoldWrite(wm int64, sums map[string]*queryLogSum, hi time.Time) *writeBatch {
	tools := make([]string, 0, len(sums))
	for tool := range sums {
		tools = append(tools, tool)
	}
	slices.Sort(tools)
	w := newWrite("query_log_fold")
	w.Lookup("_wm", helixdb.LabelCounter, propName, w.Str("wm", helixdb.QueryLogCounter))
	w.When("_wg", "_wm", Of("_wm", helix.PredEq("value", w.I64("expected", wm))))
	w.When("_adv", "_wg", helix.G().N(helix.NodeVar("_wg")).SetProperty("value", w.I64("hi", Millis(hi))))
	for i, tool := range tools {
		s := sums[tool]
		node, lane := fmt.Sprintf("_t%d", i), fmt.Sprintf("_l%d", i)
		w.Lookup(node, helixdb.LabelCounter, propName, w.Str(fmt.Sprintf("n%d", i), helixdb.QueryLogCounter+tool))
		// A tool's node is grown under the two lanes: the guard's and the
		// lookup's. It is there — the ensure made it; a create inside the
		// guarded write ran for a node already there (measured 2026-12-05:
		// the unique index of Counter.name refused the second).
		w.When(lane, "_wg", helix.G().N(helix.NodeVar(node)).Limit(1))
		t := helix.G().N(helix.NodeVar(node))
		t = t.SetProperty("calls", helix.ExprProp("calls").Add(helix.ExprParam(w.I64(fmt.Sprintf("c%d", i), s.calls).Name)))
		t = t.SetProperty("vector_calls", helix.ExprProp("vector_calls").Add(helix.ExprParam(w.I64(fmt.Sprintf("v%d", i), s.vector).Name)))
		t = t.SetProperty("latency_sum", helix.ExprProp("latency_sum").Add(helix.ExprParam(w.I64(fmt.Sprintf("l%d", i), s.latency).Name)))
		t = t.SetProperty("results_sum", helix.ExprProp("results_sum").Add(helix.ExprParam(w.I64(fmt.Sprintf("r%d", i), s.results).Name)))
		t = t.SetProperty("last_at", w.Time(fmt.Sprintf("a%d", i), s.last))
		w.When(fmt.Sprintf("_b%d", i), lane, t)
	}
	return w
}

// ensureQueryLogCounters makes the watermark and a node for each of the
// tools when they are not there — at zero: the guarded write that follows
// adds the page. What is there stays, so the request is sent as often as it
// pleases.
func (r *Repo) ensureQueryLogCounters(ctx context.Context, tools []string) error {
	w := newWrite("query_log_ensure")
	name := w.Str("wm", helixdb.QueryLogCounter)
	w.Lookup("_wm", helixdb.LabelCounter, propName, name)
	w.Unless("_kw", "_wm", helix.G().AddN(helixdb.LabelCounter, helix.Props{
		helix.Prop(propName, name), helix.Prop("value", helix.ExprVal(int64(0))),
	}))
	for i, tool := range tools {
		node, fresh := fmt.Sprintf("_t%d", i), fmt.Sprintf("_k%d", i)
		toolName := w.Str(fmt.Sprintf("n%d", i), helixdb.QueryLogCounter+tool)
		w.Lookup(node, helixdb.LabelCounter, propName, toolName)
		w.Unless(fresh, node, helix.G().AddN(helixdb.LabelCounter, helix.Props{
			helix.Prop(propName, toolName),
			helix.Prop("calls", helix.F64(0)),
			helix.Prop("vector_calls", helix.F64(0)),
			helix.Prop("latency_sum", helix.F64(0)),
			helix.Prop("results_sum", helix.F64(0)),
		}))
	}
	if _, err := r.Send(ctx, w); err != nil {
		return fmt.Errorf("the query log's counters: %w", mapErr(err))
	}
	return nil
}

// queryLogBound is the page's bound after the watermark: below the smallest
// `at` a row has when no row is folded yet.
func queryLogBound(wm int64) int64 {
	if wm <= 0 {
		return -1
	}
	return wm
}

// cutQueryLogPage keeps what one fold may take of a page in the order of
// `at`: the rows that are older than the grace, and — where the limit cut
// the page — up to the last millisecond that is whole. A full page of one
// millisecond is taken as it is: a thousand searches in a millisecond are
// not cut again, and what follows them in that millisecond is the one loss
// the fold has. Nothing is kept when no row is old enough.
func cutQueryLogPage(rows []Row, full bool, cutoff time.Time) []Row {
	n := 0
	for n < len(rows) && !rows[n].Time("at").After(cutoff) {
		n++
	}
	if n == 0 || !full {
		return rows[:n]
	}
	// The limit ended the page: the row after it is not read, and may share
	// the last millisecond — so may the first row the grace left out.
	next := rows[len(rows)-1].Time("at")
	if n < len(rows) {
		next = rows[n].Time("at")
	}
	return cutQueryLogBefore(rows[:n], next)
}

// cutQueryLogBefore keeps what one step — a fold's page, the statistics'
// walk — may take of rows in the order of `at` when the row after them
// (next) is not read and may share their last millisecond: up to the last
// millisecond that is whole, so a page bound after the last row kept reads
// that millisecond from its start and loses none of it. A page of one
// millisecond is taken as it is: a thousand searches in a millisecond are
// not cut again, and what follows them in that millisecond is the one loss
// the fold has.
func cutQueryLogBefore(rows []Row, next time.Time) []Row {
	n := len(rows)
	for n > 0 && rows[n-1].Time("at").Equal(next) {
		n--
	}
	if n == 0 {
		return rows
	}
	return rows[:n]
}

// addQueryLogRows adds rows up per tool, as the fold and the statistics
// both count them.
func addQueryLogRows(sums map[string]*queryLogSum, rows []Row) {
	for i := range rows {
		s := sums[rows[i].Str("tool")]
		if s == nil {
			s = &queryLogSum{}
			sums[rows[i].Str("tool")] = s
		}
		s.calls++
		if rows[i].Str("mode") == "vector" {
			s.vector++
		}
		s.latency += int64(rows[i].Int("latency_ms"))
		s.results += int64(rows[i].Int("results"))
		if at := rows[i].Time("at"); at.After(s.last) {
			s.last = at
		}
	}
}

// queryLogWatermark reads the watermark: the `at` of the last folded row,
// and whether the node is there at all.
func (r *Repo) queryLogWatermark(ctx context.Context) (wm int64, folded bool, err error) {
	counters, err := r.queryLogCounters(ctx)
	if err != nil {
		return 0, false, err
	}
	return counters.watermark, counters.watermarkSet, nil
}

// queryLogCounters is the fold's state as the graph holds it: the watermark
// and a tool's sums. The page is the counters after the watermark's name —
// one bound on the unique index; a counter of another family that sorts
// there is not read.
type queryLogCounters struct {
	watermark    int64 // ms; 0 with no node
	watermarkSet bool
	tools        map[string]*queryLogSum
}

func (r *Repo) queryLogCounters(ctx context.Context) (*queryLogCounters, error) {
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelCounter).After(propName, strings.TrimSuffix(helixdb.QueryLogCounter, ":")).
		Asc(propName).Limit(queryLogCounterRows).Props(counterProps...))
	if err != nil {
		return nil, opErr("the query log's counters", err)
	}
	out := &queryLogCounters{tools: make(map[string]*queryLogSum, len(rows))}
	for i := range rows {
		name := rows[i].Str(propName)
		if !strings.HasPrefix(name, helixdb.QueryLogCounter) {
			continue
		}
		if name == helixdb.QueryLogCounter {
			out.watermark, out.watermarkSet = rows[i].Int64("value"), true
		} else {
			s := &queryLogSum{
				calls:   int64(rows[i].Float64("calls")),
				vector:  int64(rows[i].Float64("vector_calls")),
				latency: int64(rows[i].Float64("latency_sum")),
				results: int64(rows[i].Float64("results_sum")),
				last:    rows[i].Time("last_at"),
			}
			out.tools[strings.TrimPrefix(name, helixdb.QueryLogCounter)] = s
		}
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("the query log's counters: %w", err)
		}
	}
	return out, nil
}

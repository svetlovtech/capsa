package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The query log against its size (queue step H1h; the table is the queue's
// report H1h.md). A search writes a row of the label and nothing deletes
// one, and QueryStats aggregates over every row. The rows are written with
// the store's own request — Repo.QueryLog, unawaited as a search writes it
// — and at each size the reads of the log are timed: QueryStats whole, each
// of its two requests alone, and RecentQueries(100). The server's resident
// set is read at each size when H1_RSS_PID names its process (Linux: /proc).
// A benchmark is not a test: nothing here asserts a time, and the suite runs
// none of it — only `-bench` does.
//
//	go test ./internal/store/ -run '^$' -bench H1QueryLog -benchtime 1x -v
//
// H1_LOG_ROWS names the sizes, comma-separated; without it: 1,000, 10,000
// and 100,000.
func BenchmarkH1QueryLog(b *testing.B) {
	ctx := context.Background()
	c := testdb.New(b)
	r := New(c)
	pid, _ := strconv.Atoi(os.Getenv("H1_RSS_PID"))
	rss, peak := h1RSS(pid)
	b.Logf("before a row: the server's RSS %.0f MiB, its peak %.0f MiB", rss, peak)
	written := 0
	for _, n := range h1LogSizes() {
		before := written
		t0 := time.Now()
		for ; written < n; written++ {
			if err := h1LogRow(ctx, r, written); err != nil {
				b.Fatal(err)
			}
		}
		seeding := time.Since(t0)
		if err := h1LogLanded(ctx, r, written); err != nil {
			b.Fatal(err)
		}
		ms := float64(seeding.Microseconds()) / 1000 / float64(written-before)
		h1LogTime(b, n, "QueryStats", func() error {
			_, err := r.QueryStats(ctx)
			return err
		})
		h1LogTime(b, n, "its two group counts over the label", func() error {
			return h1LogCounts(ctx, r)
		})
		h1LogTime(b, n, "its means and newest rows by tool", func() error {
			return h1LogByTool(ctx, r)
		})
		h1LogTime(b, n, "RecentQueries(100)", func() error {
			_, err := r.RecentQueries(ctx, 100)
			return err
		})
		rss, peak = h1RSS(pid)
		b.Logf("at %d rows: the server's RSS %.0f MiB, its peak %.0f MiB; the last %d rows written in %.1f s — %.2f ms a row unawaited",
			n, rss, peak, written-before, seeding.Seconds(), ms)
	}
	checks, err := c.Diagnostics(ctx)
	if err != nil {
		b.Fatal(err)
	}
	for _, ch := range checks {
		if ch.ID != "queries.unbounded_scans" {
			continue
		}
		for line := range strings.Lines(ch.Summary + "\n" + ch.Detail) {
			if strings.Contains(line, helixdb.LabelQueryLog) {
				b.Logf("the engine names: %s", strings.TrimSpace(line))
			}
		}
	}
}

// h1LogTools is what the benchmark's rows name: a tool and its share of ten
// rows — the search tool takes nine, a console's search the rest.
var h1LogTools = []struct {
	tool  string
	share int
}{{"memory_search", 9}, {"admin_search", 1}}

// h1LogRow writes row i as the store writes a logged search.
func h1LogRow(ctx context.Context, r *Repo, i int) error {
	tool, mode := h1LogTool(i), h1LogMode(i)
	score := float32(i%50) / 100
	bundle := ""
	if i%3 == 0 {
		bundle = fmt.Sprintf("00000000-0000-4000-8000-%012d", i%3)
	}
	return r.QueryLog(ctx, "", tool, fmt.Sprintf("query %d", i), bundle, mode,
		time.Duration(i%400+1)*time.Millisecond, i%7, &score, Unawaited())
}

// h1LogTool is the tool row i names, by the shares: nine of the search tool,
// one of the console's.
func h1LogTool(i int) string {
	take := i % 10
	for _, t := range h1LogTools {
		if take < t.share {
			return t.tool
		}
		take -= t.share
	}
	return h1LogTools[0].tool
}

// h1LogMode is the mode row i names: half the rows of the vector mode, four
// of ten of the word search's, one of ten reranked.
func h1LogMode(i int) string {
	switch (i / 7) % 10 {
	case 0, 1, 2, 3, 4:
		return "vector"
	case 9:
		return "vector+rerank"
	default:
		return "fts"
	}
}

// h1LogLanded waits until the log holds n rows — an unawaited write is
// answered before it is read.
func h1LogLanded(ctx context.Context, r *Repo, n int) error {
	deadline := time.Now().Add(2 * time.Minute)
	for {
		stats, err := r.QueryStats(ctx)
		if err != nil {
			return err
		}
		var landed int64
		for _, s := range stats {
			landed += s.Calls
		}
		if landed >= int64(n) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%d of %d rows are in the log", landed, n)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// h1LogCounts is QueryStats's first request alone: the two group counts over
// the label — the shape the engine names «every QueryLog node».
func h1LogCounts(ctx context.Context, r *Repo) error {
	q := helix.ReadQuery("h1_query_log_counts")
	q.VarAs("calls", helix.G().NWithLabel(helixdb.LabelQueryLog).GroupCount("tool"))
	q.VarAs("vector", helix.G().NWithLabel(helixdb.LabelQueryLog).Where(helix.PredEq("mode", "vector")).GroupCount("tool"))
	var out map[string]json.RawMessage
	return r.read(ctx, q.Returning("calls", "vector"), &out)
}

// h1LogByTool is QueryStats's second request alone, over the benchmark's
// tools: per tool two means that walk the tool's rows, and its newest row.
func h1LogByTool(ctx context.Context, r *Repo) error {
	q := helix.ReadQuery("h1_query_log_by_tool")
	names := make([]string, 0, 3*len(h1LogTools))
	for i, t := range h1LogTools {
		lat, res, last := fmt.Sprintf("lat%d", i), fmt.Sprintf("res%d", i), fmt.Sprintf("last%d", i)
		source := helix.SourceEq("tool", q.ParamString(fmt.Sprintf("tool%d", i), t.tool))
		q.VarAs(lat, helix.G().NWithLabelWhere(helixdb.LabelQueryLog, source).AggregateBy(helix.AggregateMean, "latency_ms"))
		q.VarAs(res, helix.G().NWithLabelWhere(helixdb.LabelQueryLog, source).AggregateBy(helix.AggregateMean, "results"))
		q.VarAs(last, helix.G().
			NWithLabelWhere(helixdb.LabelQueryLog, helix.SourceAnd(source, helix.SourceGt("nid", q.ParamI64(fmt.Sprintf("low%d", i), -1)))).
			OrderBy("nid", helix.OrderDesc).Limit(1).ValueMap("at"))
		names = append(names, lat, res, last)
	}
	var out map[string]json.RawMessage
	return r.read(ctx, q.Returning(names...), &out)
}

// h1LogTime times one read of the log (h1Time: 21 samples, five for a call
// over 500 ms) and logs its p50 / p95 in milliseconds at n rows.
func h1LogTime(b *testing.B, n int, name string, call func() error) {
	b.Helper()
	p50, p95, _ := h1Time(b, nil, call)
	b.Logf("at %d rows: %s — p50 / p95 %.2f / %.2f ms", n, name, p50, p95)
}

// h1LogWrite writes a row of the log as a search does, unawaited, and with
// counter also grows one counter of the tool in the same request.
func h1LogWrite(ctx context.Context, r *Repo, counter bool) error {
	if !counter {
		return r.QueryLog(ctx, "", h1LogTools[0].tool, "probe", "", "vector", time.Millisecond, 0, nil, Unawaited())
	}
	w := newWrite("h1_log_counter")
	w.Bind("q", helix.G().AddN(helixdb.LabelQueryLog, helix.Props{
		helix.Prop("tool", w.Str("tool", h1LogTools[0].tool)),
		helix.Prop("query", w.Str("query", "probe")),
		helix.Prop("mode", w.Str("mode", "vector")),
		helix.Prop("latency_ms", w.I64("latency_ms", 1)),
		helix.Prop("results", w.I64("results", 0)),
		helix.Prop("at", helix.ExprTimestamp()),
	}))
	w.When("nid", "q", helix.G().N(helix.NodeVar("q")).SetProperty("nid", helix.ExprID()))
	// The counter of the tool: CounterIf's shape for a write of no lane,
	// without its audit row (write.go).
	name := w.Str("counter", "h1-bench:"+h1LogTools[0].tool)
	w.Bind("_ctr", helix.G().NWithLabelWhere(helixdb.LabelCounter, helix.SourceEq("name", name)))
	w.When("_bump", "_ctr", helix.G().N(helix.NodeVar("_ctr")).
		SetProperty("value", helix.ExprProp("value").Add(helix.ExprVal(int64(1)))))
	w.Unless("_mk", "_ctr", helix.G().AddN(helixdb.LabelCounter, helix.Props{
		helix.Prop("name", name), helix.Prop("value", helix.F64(1)),
	}))
	_, err := r.Send(ctx, w, Unawaited())
	return err
}

// BenchmarkH1LogCounter is what a counter grown in the search's own request
// costs a search — the choice between a counter in the request and one kept
// by a pass (queue step H1h). The log's row is written as a search writes it,
// alone and beside a counter of the tool grown in the same request, by 1, 8
// and 16 writers at once, 20 rows each; the writers of a round share the
// tool, as nine of ten searches do, so every bump meets on one node. A
// conflicting send is sent again by the client (Repo.Send: 32 sends, a pause
// of 1 ms doubling to 25), and the wait is the writer's. Logged for each
// count of writers, without and with the counter: p50 / p95 / max of a write
// in milliseconds — the second round, the first being the warm-up. Run by
// `-bench` alone: nothing here asserts a time.
//
//	go test ./internal/store/ -run '^$' -bench H1LogCounter -benchtime 1x -v
func BenchmarkH1LogCounter(b *testing.B) {
	ctx := context.Background()
	r := New(testdb.New(b))
	const per = 20
	for _, counter := range []bool{false, true} {
		for _, writers := range []int{1, 8, 16} {
			var all []time.Duration
			for round := range 2 {
				took := make([][]time.Duration, writers)
				errs := make([]error, writers)
				start := make(chan struct{})
				var wg sync.WaitGroup
				for w := range writers {
					wg.Go(func() {
						took[w] = make([]time.Duration, 0, per)
						<-start
						for range per {
							t0 := time.Now()
							errs[w] = errors.Join(errs[w], h1LogWrite(ctx, r, counter))
							took[w] = append(took[w], time.Since(t0))
						}
					})
				}
				close(start)
				wg.Wait()
				for _, err := range errs {
					if err != nil {
						b.Fatal(err)
					}
				}
				if round == 1 {
					all = slices.Concat(took...)
				}
			}
			slices.Sort(all)
			at := func(i int) float64 { return float64(all[i].Microseconds()) / 1000 }
			b.Logf("%d writers, the counter %t: a write p50 / p95 / max %.2f / %.2f / %.2f ms",
				writers, counter, at(len(all)/2), at(len(all)*19/20), at(len(all)-1))
		}
	}
}

// h1LogSizes are the sizes measured: H1_LOG_ROWS, comma-separated.
func h1LogSizes() []int {
	var out []int
	for field := range strings.SplitSeq(os.Getenv("H1_LOG_ROWS"), ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(field)); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return []int{1000, 10000, 100000}
	}
	return out
}

// h1RSS is a process's resident set and the peak of it since its start, in
// MiB, from /proc/<pid>/status: zero for no pid, or where /proc is not.
func h1RSS(pid int) (rss, peak float64) {
	if pid <= 0 {
		return 0, 0
	}
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0, 0
	}
	for line := range strings.Lines(string(status)) {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		kb, _ := strconv.ParseFloat(fields[1], 64)
		switch fields[0] {
		case "VmRSS:":
			rss = kb / 1024
		case "VmHWM:":
			peak = kb / 1024
		}
	}
	return rss, peak
}

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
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

// The query log against its size. A search writes a row of the label and nothing deletes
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
		if ch.ID != diagUnboundedScans {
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
}{{toolMemorySearch, 9}, {toolAdminSearch, 1}}

// h1LogRow writes row i as the store writes a logged search.
func h1LogRow(ctx context.Context, r *Repo, i int) error {
	return h1LogRowOf(ctx, r, i, nil)
}

// h1LogRowOf writes row i as h1LogRow does, keeping hits — the keys of the
// concepts the search answered — when it is given any.
func h1LogRowOf(ctx context.Context, r *Repo, i int, hits []string) error {
	tool, mode := h1LogTool(i), h1LogMode(i)
	score := float32(i%50) / 100
	bundle := ""
	if i%3 == 0 {
		bundle = fmt.Sprintf("00000000-0000-4000-8000-%012d", i%3)
	}
	return r.QueryLog(ctx, "", tool, fmt.Sprintf("query %d", i), bundle, mode,
		time.Duration(i%400+1)*time.Millisecond, i%7, &score, slices.Clone(hits), Unawaited())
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
		return modeVector
	case 9:
		return modeVectorRerank
	default:
		return modeFTS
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
	q.VarAs(modeVector, helix.G().NWithLabel(helixdb.LabelQueryLog).Where(helix.PredEq("mode", modeVector)).GroupCount("tool"))
	var out map[string]json.RawMessage
	return r.read(ctx, q.Returning("calls", modeVector), &out)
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
		return r.QueryLog(ctx, "", h1LogTools[0].tool, "probe", "", modeVector, time.Millisecond, 0, nil, nil, Unawaited())
	}
	w := newWrite("h1_log_counter")
	w.Bind("q", helix.G().AddN(helixdb.LabelQueryLog, helix.Props{
		helix.Prop("tool", w.Str("tool", h1LogTools[0].tool)),
		helix.Prop("query", w.Str("query", "probe")),
		helix.Prop("mode", w.Str("mode", modeVector)),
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
// by a pass. The log's row is written as a search writes it,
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

// h1FoldWatermark and h1FoldPrefix name the fold's nodes in the label Counter:
// the watermark and one node a tool, the shape the build may take.
const (
	h1FoldWatermark = "h1-fold:watermark"
	h1FoldPrefix    = "h1-fold:"
	// h1PageSize is the fold's page, in rows.
	h1PageSize = 1000
)

// h1FoldSums are the properties a fold grows on a tool's node, by the page's
// rows: the calls, those of the vector mode, the two sums the means are of.
var h1FoldSums = [4]string{"calls", "vector_calls", "latency_sum", "results_sum"}

// h1FoldSum is what one page adds to a tool's node.
type h1FoldSum struct {
	n, vector, latency, results int64
	last                        time.Time
}

// BenchmarkH1Fold is the fold's shape, measured before anything is sent:
// the statistics are to be read from one node a tool, grown by a pass over
// tool, grown by a pass over the log behind a watermark, and never over the
// label. At each size: the page behind a `nid` watermark — 1,000 rows after
// nid 0 and after the middle — alone and with a second bound on `at` (half
// the rows older than it; the last rows alone), which a fold lagging by `at`
// needs. Then, at the largest size, under eight writers at once: whether a
// row lands after one executed later than it was (and then with a lower nid —
// a fold by nid would skip it). Then the guarded fold: an idempotent request
// makes the watermark and the tools' nodes, and one request a page folds its
// page and advances the watermark, guarded on it — the same request sent
// again must write nothing. Logged: each write's p50 / p95 over the pages,
// the nodes beside the log's own aggregates, and what the engine names. A
// benchmark is not a test: nothing here asserts a time. H1_LOG_ROWS as above.
//
//	go test ./internal/store/ -run '^$' -bench H1Fold -benchtime 1x -v
func BenchmarkH1Fold(b *testing.B) {
	ctx := context.Background()
	r := New(testdb.New(b))
	written := 0
	for _, n := range h1LogSizes() {
		t0 := time.Now()
		for ; written < n; written++ {
			if err := h1LogRow(ctx, r, written); err != nil {
				b.Fatal(err)
			}
		}
		if err := h1LogLanded(ctx, r, written); err != nil {
			b.Fatal(err)
		}
		seeding := time.Since(t0)
		bounds := []struct {
			name string
			at   time.Time
		}{{"every row is older", time.Time{}}, {"half the rows are older", t0.Add(seeding / 2)}, {"the last rows alone are older", t0.Add(seeding - 20*time.Millisecond)}}
		for _, wm := range []int64{0, int64(n / 2)} {
			for _, bound := range bounds {
				rows, err := h1FoldPage(ctx, r, wm, bound.at)
				if err != nil {
					b.Fatal(err)
				}
				name := fmt.Sprintf("the fold's page of 1,000 after nid %d, %s its bound on at", wm, bound.name)
				h1LogTime(b, n, name, func() error {
					_, err := h1FoldPage(ctx, r, wm, bound.at)
					return err
				})
				b.Logf("at %d rows: %s — %d rows answered", n, name, len(rows))
			}
		}
		// The page by `at` alone — the watermark of a fold that lags by it.
		if mid, err := h1FoldPage(ctx, r, int64(n/2), time.Time{}); err != nil {
			b.Fatal(err)
		} else if len(mid) > 0 {
			from := mid[0].Time("at")
			h1LogTime(b, n, "the fold's page of 1,000 by at, after the middle", func() error {
				_, err := h1FoldPageAt(ctx, r, from)
				return err
			})
		}
	}
	late, low, polls, seen, latest := h1LateLandings(b, r, written)
	b.Logf("at %d rows, eight writers of 1,000: %d polls of the newest 1,000 rows saw %d rows; %d landed after a row executed later than they were, %d of them with a lower nid than a row seen before, the latest of them %.1f ms behind the newest row seen before it",
		written, polls, seen, late, low, float64(latest.Microseconds())/1000)
	if err := h1LogLanded(ctx, r, written); err != nil {
		b.Fatal(err)
	}

	// The guarded fold, over the whole log in pages of 1,000.
	tools := []string{h1LogTools[0].tool, h1LogTools[1].tool}
	slices.Sort(tools)
	if err := h1FoldEnsure(ctx, r, tools); err != nil {
		b.Fatal(err)
	}
	var wm, lastWm, lastHi int64
	var lastSums map[string]h1FoldSum
	var writes []float64
	pages := 0
	for {
		page, err := h1FoldPage(ctx, r, wm, time.Time{})
		if err != nil {
			b.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		sums := map[string]h1FoldSum{}
		for i := range page {
			s := sums[page[i].Str("tool")]
			s.n++
			if page[i].Str("mode") == modeVector {
				s.vector++
			}
			s.latency += page[i].Int64("latency_ms")
			s.results += page[i].Int64("results")
			if last := page[i].Time("at"); last.After(s.last) {
				s.last = last
			}
			if err := page[i].Err(); err != nil {
				b.Fatal(err)
			}
			sums[page[i].Str("tool")] = s
		}
		hi := page[len(page)-1].Int64("nid")
		t0 := time.Now()
		ans, err := h1FoldWrite(ctx, r, wm, hi, tools, sums)
		writes = append(writes, float64(time.Since(t0).Microseconds())/1000)
		if err != nil {
			b.Fatal(err)
		}
		if !ans.Has("_adv") {
			b.Fatalf("page %d: the fold of %d rows behind nid %d was refused", pages, len(page), wm)
		}
		lastWm, lastHi, lastSums = wm, hi, sums
		wm = hi
		pages++
	}
	slices.Sort(writes)
	p50, p95 := writes[len(writes)/2], writes[len(writes)*19/20]
	b.Logf("the fold: %d pages of 1,000 or less, a write p50 / p95 %.2f / %.2f ms; the watermark at nid %d", pages, p50, p95, wm)

	// The same request again: the watermark moved, and every lane is refused.
	before := h1FoldNodes(ctx, r, tools)
	ans, err := h1FoldWrite(ctx, r, lastWm, lastHi, tools, lastSums)
	if err != nil {
		b.Fatal(err)
	}
	after := h1FoldNodes(ctx, r, tools)
	b.Logf("the fold of the last page sent again: the watermark's lane wrote %t, a tool's %t; the nodes are unchanged: %t",
		ans.Has("_adv"), ans.Has("_b0"), reflect.DeepEqual(before, after))
	for i, tool := range tools {
		node, found, err := r.One(ctx, helixdb.LabelCounter, "name", h1FoldPrefix+tool, "calls", "vector_calls", "latency_sum", "results_sum", "last_at")
		if err != nil || !found {
			b.Fatalf("the node of %s: found %t, %v", tool, found, err)
		}
		b.Logf("the node of %s after the fold: calls %.0f, vector %.0f, mean latency %.3f ms, mean results %.3f; the node as the request left it: %+v",
			tool, node.Float64("calls"), node.Float64("vector_calls"), node.Float64("latency_sum")/node.Float64("calls"), node.Float64("results_sum")/node.Float64("calls"), before[i])
	}
	truth, err := r.QueryStats(ctx)
	if err != nil {
		b.Fatal(err)
	}
	var calls, vector int64
	for _, s := range truth {
		calls += s.Calls
		vector += s.VectorCalls
	}
	var folded, foldedVector int64
	for _, s := range before {
		folded += s.n
		foldedVector += s.vector
	}
	b.Logf("the log's own aggregates at the watermark: calls %d, vector %d — the nodes hold %d and %d", calls, vector, folded, foldedVector)

	checks, err := r.client.Diagnostics(ctx)
	if err != nil {
		b.Fatal(err)
	}
	for _, ch := range checks {
		for line := range strings.Lines(ch.Summary + "\n" + ch.Detail) {
			if strings.Contains(line, helixdb.LabelQueryLog) || strings.Contains(line, helixdb.LabelCounter) {
				b.Logf("the engine names (%s): %s", ch.ID, strings.TrimSpace(line))
			}
		}
	}
}

// h1FoldPage reads the fold's page: the rows after the watermark, by nid, at
// most h1PageSize. A before that is not zero keeps the rows older than it — a second
// bound, on `at`, beside the one on nid.
func h1FoldPage(ctx context.Context, r *Repo, wm int64, before time.Time) ([]Row, error) {
	p := NewPage(helixdb.LabelQueryLog).After("nid", wm).Asc("nid").Limit(h1PageSize).
		Props("nid", "tool", "mode", "latency_ms", "results", "at")
	if !before.IsZero() {
		p = p.Where(helix.SourceLt("at", p.q.ParamI64("before", Millis(before))))
	}
	return r.Rows(ctx, p)
}

// h1FoldPageAt is h1FoldPage with its one bound on `at`: the page of a fold
// whose watermark lags by it.
func h1FoldPageAt(ctx context.Context, r *Repo, from time.Time) ([]Row, error) {
	return r.Rows(ctx, NewPage(helixdb.LabelQueryLog).After("at", Millis(from)).Asc("at").Limit(h1PageSize).
		Props("nid", "tool", "mode", "latency_ms", "results", "at"))
}

// h1LateLandings writes with writers at once, 1,000 rows each, unawaited as a
// search writes them, and polls the newest 1,000 rows meanwhile: a row seen
// for the first time whose `at` is older than that of a row seen before it
// landed after one executed later. Of those, low counts the ones with a nid
// lower than any seen before — a fold by nid would have passed them by — and
// latest is how long after the newest row seen before it the latest of them
// was stamped: what the fold's grace must cover.
func h1LateLandings(b *testing.B, r *Repo, base int) (late, low, polls, rows int, latest time.Duration) {
	b.Helper()
	ctx := context.Background()
	const writers, per = 8, 1000
	seen := make(map[int64]bool)
	var maxAt time.Time
	var maxNid int64
	errs := make([]error, writers)
	start, done := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			<-start
			for i := range per {
				errs[w] = errors.Join(errs[w], h1LogRow(ctx, r, base+w*per+i))
			}
		})
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	close(start)
	for {
		entries, err := r.RecentQueries(ctx, 1000)
		if err != nil {
			b.Fatal(err)
		}
		var now time.Time
		var top int64
		for _, e := range entries {
			if seen[e.ID] {
				continue
			}
			seen[e.ID] = true
			if e.CreatedAt.Before(maxAt) {
				late++
				if e.ID < maxNid {
					low++
				}
				if behind := maxAt.Sub(e.CreatedAt); behind > latest {
					latest = behind
				}
			}
			if e.CreatedAt.After(now) {
				now = e.CreatedAt
			}
			if e.ID > top {
				top = e.ID
			}
		}
		if now.After(maxAt) {
			maxAt = now
		}
		maxNid = max(maxNid, top)
		polls++
		select {
		case <-done:
			// The writers' answers are back: their rows are read at once.
			for _, err := range errs {
				if err != nil {
					b.Fatal(err)
				}
			}
			return late, low, polls, len(seen), latest
		default:
		}
	}
}

// h1FoldEnsure makes the watermark and the tools' nodes when they are not
// there — a request sent as often as it pleases: what is there stays.
func h1FoldEnsure(ctx context.Context, r *Repo, tools []string) error {
	w := newWrite("h1_fold_ensure")
	name := w.Str("wm", h1FoldWatermark)
	w.Lookup("_wm", helixdb.LabelCounter, "name", name)
	w.Unless("_kw", "_wm", helix.G().AddN(helixdb.LabelCounter, helix.Props{
		helix.Prop("name", name), helix.Prop("value", helix.ExprVal(int64(0))),
	}))
	for i, tool := range tools {
		node, fresh := fmt.Sprintf("_t%d", i), fmt.Sprintf("_k%d", i)
		tn := w.Str(fmt.Sprintf("n%d", i), h1FoldPrefix+tool)
		w.Lookup(node, helixdb.LabelCounter, "name", tn)
		props := make(helix.Props, 0, 1+len(h1FoldSums))
		props = append(props, helix.Prop("name", tn))
		for _, prop := range h1FoldSums {
			props = append(props, helix.Prop(prop, helix.F64(0)))
		}
		w.Unless(fresh, node, helix.G().AddN(helixdb.LabelCounter, props))
	}
	_, err := r.Send(ctx, w)
	return err
}

// h1FoldWrite is the guarded fold of one page: every lane runs only when the
// watermark is where the page was read (wm), and it moves to hi — the page's
// last nid. Sent again, the watermark is past wm and nothing is written.
// A tool's bump runs under the two lanes: the guard's and its node's.
func h1FoldWrite(ctx context.Context, r *Repo, wm, hi int64, tools []string, sums map[string]h1FoldSum) (*Answer, error) {
	w := newWrite("h1_fold")
	w.Lookup("_wm", helixdb.LabelCounter, "name", w.Str("wm", h1FoldWatermark))
	w.When("_wg", "_wm", Of("_wm", helix.PredEq("value", w.I64("expected", wm))))
	w.When("_adv", "_wg", helix.G().N(helix.NodeVar("_wg")).SetProperty("value", w.I64("hi", hi)))
	for i, tool := range tools {
		s := sums[tool]
		node, lane := fmt.Sprintf("_t%d", i), fmt.Sprintf("_l%d", i)
		w.Lookup(node, helixdb.LabelCounter, "name", w.Str(fmt.Sprintf("n%d", i), h1FoldPrefix+tool))
		w.When(lane, "_wg", helix.G().N(helix.NodeVar(node)).Limit(1))
		t := helix.G().N(helix.NodeVar(node))
		for j, prop := range h1FoldSums {
			t = t.SetProperty(prop, helix.ExprProp(prop).Add(helix.ExprParam(w.I64(fmt.Sprintf("s%d_%d", i, j), [4]int64{s.n, s.vector, s.latency, s.results}[j]).Name)))
		}
		t = t.SetProperty("last_at", w.Time(fmt.Sprintf("a%d", i), s.last))
		w.When(fmt.Sprintf("_b%d", i), lane, t)
	}
	return r.Send(ctx, w)
}

// h1FoldNodes reads the tools' nodes as they are, in the tools' order.
func h1FoldNodes(ctx context.Context, r *Repo, tools []string) []h1FoldSum {
	out := make([]h1FoldSum, len(tools))
	for i, tool := range tools {
		node, found, err := r.One(ctx, helixdb.LabelCounter, "name", h1FoldPrefix+tool, h1FoldSums[:]...)
		if err != nil || !found {
			return nil
		}
		var vals [4]int64
		for j, prop := range h1FoldSums {
			vals[j] = int64(node.Float64(prop))
		}
		out[i] = h1FoldSum{n: vals[0], vector: vals[1], latency: vals[2], results: vals[3]}
		if err := node.Err(); err != nil {
			return nil
		}
	}
	return out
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

// BenchmarkH1FoldSmall is the fold's small page and its grace: a page of 100 rows — Stats' own — and one of 1,000 — the janitor's —
// each timed behind 10,000 rows, on a clock past the grace; and eight
// writers' late rows — how long after the newest row seen before them the
// latest of them was stamped, which the grace must cover. Run by `-bench`
// alone: nothing here asserts a time.
//
//	go test ./internal/store/ -run '^$' -bench H1FoldSmall -benchtime 1x -v
func BenchmarkH1FoldSmall(b *testing.B) {
	ctx := context.Background()
	r := New(testdb.New(b))
	const behind = 10_000
	written := behind
	for i := range behind {
		if err := h1LogRow(ctx, r, i); err != nil {
			b.Fatal(err)
		}
	}
	if err := h1LogLanded(ctx, r, written); err != nil {
		b.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	for _, size := range []int{100, 1000} {
		p50, p95, _ := h1Time(b, func() error {
			for i := range size {
				if err := h1LogRow(ctx, r, written+i); err != nil {
					return err
				}
			}
			written += size
			return h1LogLanded(ctx, r, written)
		}, func() error {
			_, err := r.FoldQueryLog(ctx, size, later)
			return err
		})
		b.Logf("a page of %d rows behind 10,000, on a clock past the grace: the fold — p50 / p95 %.2f / %.2f ms", size, p50, p95)
	}
	late, low, polls, seen, latest := h1LateLandings(b, r, written)
	b.Logf("eight writers of 1,000: %d polls of the newest 1,000 rows saw %d rows; %d landed after a row executed later than they were, %d of them with a lower nid than a row seen before, the latest of them %.1f ms behind the newest row seen before it",
		polls, seen, late, low, float64(latest.Microseconds())/1000)
}

// h1PruneRows is the retention's page: a thousand rows, the janitor's fold's.
const h1PruneRows = 1000

// h1PrunePage is the delete's shape: the oldest rows under one bound on
// `at` — a page in the index's order — dropped in one request. It answers
// how many the page held.
func h1PrunePage(ctx context.Context, r *Repo, before time.Time, limit int) (int, error) {
	w := newWrite("query_log_prune")
	w.Bind("p", helix.G().NWithLabelWhere(helixdb.LabelQueryLog, helix.SourceLt("at", w.I64("before", Millis(before)))).
		OrderBy("at", helix.OrderAsc).Limit(limit))
	w.DropNodes("d", "p", "p")
	ans, err := r.Send(ctx, w)
	if err != nil {
		return 0, err
	}
	return ans.Len("p"), nil
}

// BenchmarkH1Prune times the delete's shape before anything is sent (the retention): the oldest rows under one bound on `at`, a page
// of h1PruneRows in the index's order, dropped in one request — the whole
// log deleted page by page under a bound fixed at the top, as a
// retention's bound stands at N days behind the last search. A page is
// logged at the start of the prune, the label whole behind the bound, and
// over the prune; the server's resident set is read before and after when
// H1_RSS_PID names its process — whether a delete gives the rows' memory
// back. Run by `-bench` alone: nothing here asserts a time.
//
//	go test ./internal/store/ -run '^$' -bench H1Prune -benchtime 1x -v
func BenchmarkH1Prune(b *testing.B) {
	ctx := context.Background()
	c := testdb.New(b)
	r := New(c)
	pid, _ := strconv.Atoi(os.Getenv("H1_RSS_PID"))
	written, gone := 0, 0 // the rows written so far, and those the prunes took
	for _, n := range h1LogSizes() {
		for ; written < n; written++ {
			if err := h1LogRow(ctx, r, written); err != nil {
				b.Fatal(err)
			}
		}
		// The rows the log holds: the prunes before took theirs.
		if err := h1LogLanded(ctx, r, written-gone); err != nil {
			b.Fatal(err)
		}
		rssBefore, peakBefore := h1RSS(pid)
		t0 := time.Now()
		var pages []float64
		deleted := 0
		for {
			t1 := time.Now()
			k, err := h1PrunePage(ctx, r, time.Now().Add(time.Hour), h1PruneRows)
			if err != nil {
				b.Fatal(err)
			}
			pages = append(pages, float64(time.Since(t1).Microseconds())/1000)
			deleted += k
			if k < h1PruneRows {
				break
			}
		}
		rssAfter, _ := h1RSS(pid)
		sorted := slices.Clone(pages)
		slices.Sort(sorted)
		b.Logf("at %d rows: the prune took %d rows in %d pages of %d in %.1f s — the first page %.2f ms, the last %.2f ms, a page p50 / p95 %.2f / %.2f ms over the prune; the server's RSS %.0f MiB before, %.0f MiB after (its peak before %.0f MiB)",
			n, deleted, len(pages), h1PruneRows, time.Since(t0).Seconds(), pages[0], pages[len(pages)-1],
			sorted[len(sorted)/2], sorted[(len(sorted)*95)/100], rssBefore, rssAfter, peakBefore)
		if deleted != written-gone {
			b.Fatalf("the prune took %d rows of %d", deleted, written-gone)
		}
		gone = written
	}
	checks, err := c.Diagnostics(ctx)
	if err != nil {
		b.Fatal(err)
	}
	for _, ch := range checks {
		if ch.ID != diagUnboundedScans {
			continue
		}
		for line := range strings.Lines(ch.Summary + "\n" + ch.Detail) {
			if strings.Contains(line, helixdb.LabelQueryLog) {
				b.Logf("the engine names: %s", strings.TrimSpace(line))
			}
		}
	}
}

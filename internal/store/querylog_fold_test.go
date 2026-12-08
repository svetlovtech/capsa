package store

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// logged is the truth the statistics are held against: the whole log —
// its newest thousand rows — listed by nid and added up as QueryStats does.
func logged(ctx context.Context, t *testing.T, r *Repo) []QueryStats {
	t.Helper()
	return loggedN(ctx, t, r, 1000)
}

// loggedN is logged over the newest n rows.
func loggedN(ctx context.Context, t *testing.T, r *Repo, n int) []QueryStats {
	t.Helper()
	entries, err := r.RecentQueries(ctx, n)
	require.NoError(t, err)
	byTool := map[string]*QueryStats{}
	for _, e := range entries {
		s := byTool[e.Tool]
		if s == nil {
			s = &QueryStats{Tool: e.Tool}
			byTool[e.Tool] = s
		}
		s.Calls++
		if e.Mode == modeVector {
			s.VectorCalls++
		}
		s.AvgLatencyMs += float64(e.LatencyMs)
		s.AvgResults += float64(e.Results)
		if s.LastUsedAt == nil || e.CreatedAt.After(*s.LastUsedAt) {
			at := e.CreatedAt
			s.LastUsedAt = &at
		}
	}
	out := make([]QueryStats, 0, len(byTool))
	for _, s := range byTool {
		s.AvgLatencyMs /= float64(s.Calls)
		s.AvgResults /= float64(s.Calls)
		out = append(out, *s)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Tool < out[j-1].Tool; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// writeLog writes seven rows: five of memory_search in the two modes, two
// of admin_search — neither in the vector mode.
func writeLog(t *testing.T, r *Repo) {
	t.Helper()
	for _, e := range []struct {
		tool, mode string
		latency    time.Duration
		results    int
	}{
		{toolMemorySearch, modeVector, 150 * time.Millisecond, 3},
		{toolMemorySearch, modeFTS, 20 * time.Millisecond, 0},
		{toolAdminSearch, modeVectorRerank, 5 * time.Millisecond, 1},
		{toolMemorySearch, modeVector, 10 * time.Millisecond, 2},
		{toolMemorySearch, modeFTS, 30 * time.Millisecond, 4},
		{toolAdminSearch, modeFTS, 8 * time.Millisecond, 1},
		{toolMemorySearch, modeVector, 40 * time.Millisecond, 5},
	} {
		require.NoError(t, r.QueryLog(t.Context(), "", e.tool, "q", "", e.mode, e.latency, e.results, nil, nil))
	}
}

// The statistics answer what the log holds at every step of the fold: with
// nothing folded (the tail is the whole log), after each page, after the
// last one, and with a row written after it. Rows younger than the grace
// stay for the next page, and a log folded whole gives a page nothing.
func TestQueryLogFoldKeepsTheStatisticsTrue(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	agrees := func(step string) {
		t.Helper()
		got, err := r.QueryStats(ctx)
		require.NoError(t, err)
		require.Equal(t, logged(ctx, t, r), got, step)
	}
	agrees("an empty log")

	writeLog(t, r)
	agrees("nothing folded: the tail is the whole log")

	// Rows just written are younger than the grace: nothing is taken, and
	// no watermark is made for an empty page.
	n, err := r.FoldQueryLog(ctx, 1000, time.Now())
	require.NoError(t, err)
	assert.Zero(t, n, "rows within the grace stay for the next page")
	_, folded, err := r.queryLogWatermark(ctx)
	require.NoError(t, err)
	assert.False(t, folded, "an empty page writes nothing")

	// A clock past the grace: three rows a page, two full pages, then the
	// one row left.
	// Three rows a page at most — fewer where the limit cut a millisecond,
	// which stays whole — until a page takes nothing.
	later := time.Now().Add(time.Hour)
	var taken int
	for range 10 {
		n, err := r.FoldQueryLog(ctx, 3, later)
		require.NoError(t, err)
		if n == 0 {
			break
		}
		assert.LessOrEqual(t, n, 3)
		taken += n
		agrees("after a page")
	}
	assert.Equal(t, 7, taken, "the seven rows, each in one page")
	agrees("everything folded")

	// The nodes hold the log: the calls, the sums behind the means.
	counters, err := r.queryLogCounters(ctx)
	require.NoError(t, err)
	assert.True(t, counters.watermarkSet, "the watermark is there")
	require.Contains(t, counters.tools, toolMemorySearch)
	require.Contains(t, counters.tools, toolAdminSearch)
	assert.Equal(t, int64(5), counters.tools[toolMemorySearch].calls)
	assert.Equal(t, int64(3), counters.tools[toolMemorySearch].vector)
	assert.Equal(t, int64(250), counters.tools[toolMemorySearch].latency)
	assert.Equal(t, int64(14), counters.tools[toolMemorySearch].results)
	assert.Equal(t, int64(2), counters.tools[toolAdminSearch].calls)
	assert.Equal(t, int64(0), counters.tools[toolAdminSearch].vector)
	assert.Equal(t, int64(13), counters.tools[toolAdminSearch].latency)
	assert.Equal(t, int64(2), counters.tools[toolAdminSearch].results)
	assert.False(t, counters.tools[toolMemorySearch].last.Before(counters.watermarkTime()), "a tool's last use is not older than the watermark")

	// The log folded whole: a page again takes nothing, and the nodes stand.
	n, err = r.FoldQueryLog(ctx, 3, later)
	require.NoError(t, err)
	assert.Zero(t, n, "nothing is left to fold")
	again, err := r.queryLogCounters(ctx)
	require.NoError(t, err)
	assert.Equal(t, counters, again)

	// A row written after the fold is the tail: counted, and folded next.
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "q", "", modeFTS, 7*time.Millisecond, 1, nil, nil))
	agrees("a row after the fold is the tail")
	n, err = r.FoldQueryLog(ctx, 1000, later)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	agrees("the tail folded")
}

// watermarkTime is the watermark as the instant it names.
func (c *queryLogCounters) watermarkTime() time.Time { return TimeAt(c.watermark) }

// The same page under one watermark lands once: read twice before either is
// written, the guard refuses the second write and the nodes stand.
func TestQueryLogFoldLandsAPageOnce(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	writeLog(t, r)
	require.NoError(t, r.ensureQueryLogCounters(ctx, []string{toolMemorySearch, toolAdminSearch}))
	wm, folded, err := r.queryLogWatermark(ctx)
	require.NoError(t, err)
	require.True(t, folded)

	// The page as the fold reads it: the three oldest rows, by `at`.
	later := time.Now().Add(time.Hour)
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelQueryLog).After("at", queryLogBound(wm)).Asc("at").Limit(3).
		Props("tool", "mode", "latency_ms", "results", "at"))
	require.NoError(t, err)
	require.Len(t, rows, 3)
	page := map[string]*queryLogSum{}
	for i := range rows {
		s := page[rows[i].Str("tool")]
		if s == nil {
			s = &queryLogSum{}
			page[rows[i].Str("tool")] = s
		}
		s.calls++
		s.latency += int64(rows[i].Int("latency_ms"))
		s.results += int64(rows[i].Int("results"))
		s.last = rows[i].Time("at")
	}

	// The ensure made the nodes at zero: the page fills them, under the guard.
	ans, err := r.Send(ctx, queryLogFoldWrite(wm, page, later))
	require.NoError(t, err)
	assert.True(t, ans.Has("_adv"), "the first write lands")
	counters, err := r.queryLogCounters(ctx)
	require.NoError(t, err)
	var calls int64
	for _, s := range counters.tools {
		calls += s.calls
	}
	assert.Equal(t, int64(3), calls, "three rows are in the nodes, each under its tool")
	assert.False(t, TimeAt(counters.watermark).Before(rows[2].Time("at")), "the watermark passed the page")

	// The same page under the same watermark again: refused, the nodes stand.
	ans, err = r.Send(ctx, queryLogFoldWrite(wm, page, later))
	require.NoError(t, err)
	assert.False(t, ans.Has("_adv"), "the second write of one page is refused")
	again, err := r.queryLogCounters(ctx)
	require.NoError(t, err)
	assert.Equal(t, counters, again)
}

// cutQueryLogPage keeps the rows older than the grace and, where the limit
// cut the page, leaves a millisecond whole; a full page of one millisecond
// is taken as it is.
func TestCutQueryLogPageKeepsTheGraceAndAWholeMillisecond(t *testing.T) {
	at := func(ms int64) Row {
		return Row{props: map[string]json.RawMessage{"at": json.RawMessage(strconv.FormatInt(ms, 10))}}
	}
	cutoff := TimeAt(1_000)
	kept := func(rows []Row) []int64 {
		out := make([]int64, len(rows))
		for i := range rows {
			out[i] = rows[i].Int64("at")
		}
		return out
	}
	// A short page: the rows up to the cutoff, the younger ones after it stay.
	assert.Equal(t, []int64{900, 1_000}, kept(cutQueryLogPage([]Row{at(900), at(1_000), at(1_001), at(1_002)}, false, cutoff)))
	assert.Empty(t, cutQueryLogPage([]Row{at(1_001), at(1_002)}, false, cutoff), "nothing is old enough")
	assert.Empty(t, cutQueryLogPage(nil, true, cutoff))
	// A full page the limit cut inside a millisecond: that millisecond stays whole.
	assert.Equal(t, []int64{900}, kept(cutQueryLogPage([]Row{at(900), at(1_000), at(1_000), at(1_000)}, true, cutoff)))
	// The grace ended a full page before a new millisecond: nothing ties.
	assert.Equal(t, []int64{900, 999, 999}, kept(cutQueryLogPage([]Row{at(900), at(999), at(999), at(1_000)}, true, TimeAt(999))))
	// A full page of one millisecond is taken as it is.
	assert.Equal(t, []int64{1_000, 1_000, 1_000}, kept(cutQueryLogPage([]Row{at(1_000), at(1_000), at(1_000)}, true, cutoff)))
}

// cutQueryLogBefore is the statistics' cut of a full page: the rows that
// share its last millisecond stay for the next page — bound after the last
// row kept, it reads that millisecond from its start — and a page of one
// millisecond is taken as it is.
func TestCutQueryLogBeforeLeavesAMillisecondWhole(t *testing.T) {
	at := func(ms int64) Row {
		return Row{props: map[string]json.RawMessage{"at": json.RawMessage(strconv.FormatInt(ms, 10))}}
	}
	kept := func(rows []Row) []int64 {
		out := make([]int64, len(rows))
		for i := range rows {
			out[i] = rows[i].Int64("at")
		}
		return out
	}
	next := TimeAt(1_002)
	assert.Empty(t, cutQueryLogBefore(nil, next))
	// No tie: the page stands.
	assert.Equal(t, []int64{1_000, 1_001}, kept(cutQueryLogBefore([]Row{at(1_000), at(1_001)}, next)))
	// The row after the page may share the last millisecond: it stays whole.
	assert.Equal(t, []int64{1_000, 1_001, 1_001}, kept(cutQueryLogBefore([]Row{at(1_000), at(1_001), at(1_001), at(1_002), at(1_002)}, next)))
	// A page of one millisecond is taken as it is.
	assert.Equal(t, []int64{1_002, 1_002}, kept(cutQueryLogBefore([]Row{at(1_002), at(1_002)}, next)))
}

// A backlog over a page — every log written before the fold existed — is
// walked to its end: with nothing folded, two thousand rows are two full
// pages and the statistics equal the whole log; after one page is folded,
// the tail is over a page again and they still do.
func TestQueryStatsWalksAnUnfoldedTailToEnd(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	const rows = 2 * queryLogTailRows
	for i := range rows {
		tool, mode := toolMemorySearch, modeFTS
		if i%5 == 0 {
			tool = toolAdminSearch
		}
		if i%3 == 0 {
			mode = modeVector
		}
		require.NoError(t, r.QueryLog(ctx, "", tool, "q", "", mode, time.Duration(i%7)*time.Millisecond, i%4, nil, nil, Unawaited()))
	}
	_, folded, err := r.queryLogWatermark(ctx)
	require.NoError(t, err)
	require.False(t, folded, "nothing is folded")
	listed, err := r.RecentQueries(ctx, rows)
	require.NoError(t, err)
	require.Len(t, listed, rows, "every row is in the log: the truth is the whole of it")
	got, err := r.QueryStats(ctx)
	require.NoError(t, err)
	require.Equal(t, loggedN(ctx, t, r, rows), got, "nothing folded: the tail is two pages, walked to its end")

	n, err := r.FoldQueryLog(ctx, queryLogTailRows, time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.Positive(t, n)
	assert.LessOrEqual(t, n, queryLogTailRows, "one page at most")
	assert.Greater(t, rows-n, queryLogTailRows, "the tail is over a page still")
	got, err = r.QueryStats(ctx)
	require.NoError(t, err)
	assert.Equal(t, loggedN(ctx, t, r, rows), got, "one page folded: the counters and the tail are the log")
}

// The engine's diagnostics name no shape of the query log after its
// requests: the statistics' two pages — the counters' and the tail's — the
// fold's page and write, the newest page and the row each have the index
// they want (the counters' page runs on the range index beside the unique
// one; on the unique one alone the diagnostics named «Counter.name (node
// range)»). The control is the shape the store no longer sends — a count
// over the whole label — and it is named.
func TestQueryLogRequestsNameNoMissingIndex(t *testing.T) {
	ctx := t.Context()
	c := testdb.Another(t)
	r := New(c)
	writeLog(t, r)
	later := time.Now().Add(time.Hour)
	for _, step := range []func() error{
		func() error { _, err := r.QueryStats(ctx); return err },
		func() error { _, err := r.FoldQueryLog(ctx, 3, later); return err },
		func() error { _, err := r.FoldQueryLog(ctx, 1000, later); return err },
		func() error { _, err := r.QueryStats(ctx); return err },
		func() error { _, err := r.RecentQueries(ctx, 5); return err },
	} {
		require.NoError(t, step())
		named := queryLogShapesNamed(ctx, t, c)
		assert.Empty(t, named, "the diagnostics name a shape of the query log without an index: %q", named)
	}

	q := helix.ReadQuery("control")
	q.VarAs("calls", helix.G().NWithLabel(helixdb.LabelQueryLog).GroupCount("tool"))
	var out map[string]json.RawMessage
	require.NoError(t, r.read(ctx, q.Returning("calls"), &out))
	named := queryLogShapesNamed(ctx, t, c)
	require.Len(t, named, 1, "the control alone is named")
	assert.Contains(t, named[0], "every "+helixdb.LabelQueryLog+" node", "the control: a count over the label is named")
}

// The retention deletes folded rows only. A log never folded keeps every
// row; once the log is folded, the rows older than the bound go — the
// listing no longer has them — and the statistics do not move: the counters
// hold what was counted. A bound older than the watermark deletes up to it
// alone, and a row written after the fold stays until a fold counts it.
func TestPruneQueryLogDeletesFoldedRowsOnly(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	later := time.Now().Add(time.Hour)
	writeLog(t, r)
	want := logged(ctx, t, r)
	agrees := func(step string) {
		t.Helper()
		got, err := r.QueryStats(ctx)
		require.NoError(t, err)
		require.Equal(t, want, got, step)
	}
	listed := func() int {
		t.Helper()
		entries, err := r.RecentQueries(ctx, 100)
		require.NoError(t, err)
		return len(entries)
	}

	// Nothing folded: nothing is deleted, however old the bound.
	n, err := r.PruneQueryLog(ctx, later, 1000)
	require.NoError(t, err)
	assert.Zero(t, n, "a log never folded keeps every row")
	assert.Equal(t, 7, listed())

	// Folded whole, three rows a page at most.
	for range 10 {
		n, err := r.FoldQueryLog(ctx, 3, later)
		require.NoError(t, err)
		if n == 0 {
			break
		}
	}
	agrees("folded")

	// A bound a millisecond past the oldest row: up to it alone — the rows
	// as old as it stay, whatever ties the millisecond holds.
	entries, err := r.RecentQueries(ctx, 100)
	require.NoError(t, err)
	require.Len(t, entries, 7)
	n, err = r.PruneQueryLog(ctx, entries[6].CreatedAt.Add(time.Millisecond), 1000)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, n, 1, "the oldest row goes")
	assert.LessOrEqual(t, n, 7)
	assert.Equal(t, 7-n, listed())
	agrees("the first rows deleted")

	// The rest, in pages of three until a page takes nothing.
	for range 5 {
		k, err := r.PruneQueryLog(ctx, later, 3)
		require.NoError(t, err)
		if k == 0 {
			break
		}
		assert.LessOrEqual(t, k, 3)
		n += k
	}
	assert.Equal(t, 7, n, "the seven rows, each in one page")
	assert.Zero(t, listed(), "the listing no longer has them")
	agrees("every row deleted: the counters hold the log")

	// A row written after the fold is the tail: older than the bound as the
	// clock sees it, it stays until a fold has counted it.
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "q", "", modeFTS, 7*time.Millisecond, 1, nil, nil))
	n, err = r.PruneQueryLog(ctx, later, 1000)
	require.NoError(t, err)
	assert.Zero(t, n, "an unfolded row stays")
	n, err = r.FoldQueryLog(ctx, 1000, later)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, err = r.PruneQueryLog(ctx, later, 1000)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "counted, it is the retention's")
	assert.Zero(t, listed())
	n, err = r.PruneQueryLog(ctx, later, 1000)
	require.NoError(t, err)
	assert.Zero(t, n, "nothing is left to delete")
}

// The retention's request leaves the diagnostics quiet too: no shape of the
// query log is named after a page is deleted.
func TestPruneQueryLogNamesNoMissingIndex(t *testing.T) {
	ctx := t.Context()
	c := testdb.Another(t)
	r := New(c)
	writeLog(t, r)
	later := time.Now().Add(time.Hour)
	for range 10 {
		n, err := r.FoldQueryLog(ctx, 3, later)
		require.NoError(t, err)
		if n == 0 {
			break
		}
	}
	require.NoError(t, func() error { _, err := r.PruneQueryLog(ctx, later, 3); return err }())
	require.NoError(t, func() error { _, err := r.PruneQueryLog(ctx, later, 1000); return err }())
	assert.Empty(t, queryLogShapesNamed(ctx, t, c), "the diagnostics name a shape of the query log")
}

// queryLogShapesNamed is every line of the diagnostics that names the query
// log's label or the counters'.
func queryLogShapesNamed(ctx context.Context, t *testing.T, c *helixdb.Client) (named []string) {
	t.Helper()
	checks, err := c.Diagnostics(ctx)
	require.NoError(t, err)
	for _, ch := range checks {
		for line := range strings.Lines(ch.Summary + "\n" + ch.Detail) {
			if line = strings.TrimSpace(line); strings.Contains(line, helixdb.LabelQueryLog) || strings.Contains(line, helixdb.LabelCounter) {
				named = append(named, line)
			}
		}
	}
	return named
}

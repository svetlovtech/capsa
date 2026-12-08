package store

import (
	"context"
	"errors"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// fakeSeries is a sequence of rows for the arithmetic's test: a seq and the
// time its row carries. first answers as the store's probe does — the first
// row at or after a position — by a walk, so what is tested is the search.
type fakeSeries map[int64]int64

func (f fakeSeries) head() int64 {
	var top int64
	for seq := range f {
		top = max(top, seq)
	}
	return top
}

func (f fakeSeries) first(pos int64) (seekRow, error) {
	for seq := pos; seq <= f.head(); seq++ {
		if at, ok := f[seq]; ok {
			return seekRow{seq: seq, at: at, ok: true}, nil
		}
	}
	return seekRow{}, nil
}

// exact is the row a whole read would answer: the smallest seq whose time is
// at or after at.
func (f fakeSeries) exact(at int64) (int64, bool) {
	var best int64
	for seq, rowAt := range f {
		if rowAt >= at && (best == 0 || seq < best) {
			best = seq
		}
	}
	return best, best > 0
}

// The arithmetic of the seek, over rows whose time rises with their seq: at
// every bound the search answers what a whole read would — the beginning,
// the middle, the end, the time before the first row and after the last —
// with an odd count and an even one, one row, none, and a seq that has no
// row. A gap never answers a seq that is not there.
func TestTheSeekAnswersWhatAWholeReadAnswers(t *testing.T) {
	series := map[string]fakeSeries{
		"none":                   {},
		"one row":                {1: 100},
		"three rows":             {1: 10, 2: 20, 3: 30},
		"eight rows":             {1: 10, 2: 20, 3: 30, 4: 40, 5: 50, 6: 60, 7: 70, 8: 80},
		"a gap":                  {1: 10, 2: 20, 4: 40, 5: 50},
		"a gap above the answer": {1: 10, 2: 20, 3: 30, 10: 35},
		"one time for every row": {1: 7, 2: 7, 3: 7, 4: 7},
		"the first seq is not 1": {4: 10, 5: 20, 6: 30},
		"the rows start above 1": {2: 10, 3: 20},
	}
	for name, f := range series {
		t.Run(name, func(t *testing.T) {
			head := f.head()
			var top int64 = 120
			for _, at := range f {
				top = max(top, at+2)
			}
			var probes int
			counting := func(pos int64) (seekRow, error) {
				probes++
				return f.first(pos)
			}
			for at := int64(-2); at <= top; at++ {
				seq, ok, err := seek(head, at, counting)
				require.NoError(t, err)
				want, wantOK := f.exact(at)
				assert.Equal(t, want, seq, "the seq for at=%d", at)
				assert.Equal(t, wantOK, ok, "whether a row is at or after at=%d", at)
			}
		})
	}
}

// The bounds of the search: at most ⌈log₂ head⌉ probes over a sequence
// without a gap, and one landing more when the last probe was not the row —
// over 100,000 rows, seventeen and one. A failure of a probe is the search's.
func TestTheSeekTakesLogProbes(t *testing.T) {
	const n = 100_000
	f := make(fakeSeries, n)
	for i := int64(1); i <= n; i++ {
		f[i] = i * 1000
	}
	for _, tc := range []struct {
		name string
		at   int64
		want int
	}{
		{"the beginning", 1000, 17},
		{"the middle", 50_000_500, 17},
		{"the last row", n * 1000, 17},
		{"after the last row", n*1000 + 1, 17},
		{"before the first row", -1, 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probes := 0
			seq, ok, err := seek(n, tc.at, func(pos int64) (seekRow, error) {
				probes++
				return f.first(pos)
			})
			require.NoError(t, err)
			assert.LessOrEqual(t, probes, 18, "⌈log₂ 100,000⌉ probes and one landing")
			assert.GreaterOrEqual(t, probes, 17)
			want, wantOK := f.exact(tc.at)
			assert.Equal(t, want, seq)
			assert.Equal(t, wantOK, ok)
		})
	}

	stop := errors.New("the server did not answer")
	_, _, err := seek(8, 5, func(int64) (seekRow, error) { return seekRow{}, stop })
	require.ErrorIs(t, err, stop)
}

// seedRow stores a row of the label with the seq and the time given, as the
// product writes them — an i64 of milliseconds — with the properties beside.
// It is a test's stand-in for a write, not a way into the store.
func seedRow(ctx context.Context, t *testing.T, r *Repo, label, timeProp string, seq, at int64, beside helix.Props) {
	t.Helper()
	w := newWrite("seed_row")
	props := make(helix.Props, 0, 2+len(beside))
	props = append(props, helix.Prop("seq", w.I64("_seq", seq)), helix.Prop(timeProp, w.I64("_at", at)))
	props = append(props, beside...)
	w.Bind("n", helix.G().AddN(label, props))
	_, err := r.Send(ctx, w)
	require.NoError(t, err)
}

// auditRows is every audit row the test seeded, read whole: the exact scan
// the seek is held against.
func auditRows(ctx context.Context, t *testing.T, r *Repo) map[int64]int64 {
	t.Helper()
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelAudit).Asc("seq").Limit(0).Props("seq", "at"))
	require.NoError(t, err)
	out := make(map[int64]int64, len(rows))
	for i := range rows {
		out[rows[i].Int64("seq")] = rows[i].Int64("at")
	}
	return out
}

// The seek over the audit log lands on the row an exact scan answers: at
// the beginning, the middle and the end of the log, between two rows and on
// a row's own millisecond, before the first row and after the last, and
// over a seq that has no row. Every row is the product's own shape — a seq
// and an i64 of milliseconds. The probes filter on `seq` alone, under its
// index: the engine's diagnostics name no filter without one.
func TestFirstChangeSinceLandsOnTheRowAnExactScanAnswers(t *testing.T) {
	r := New(testdb.Another(t)) // a server of this test's own: what the engine names is the server's state, and the shared one keeps what another test made
	ctx := t.Context()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	const minute = 60_000
	// 300 rows a minute apart; seq 150 has no row.
	for i := 1; i <= 301; i++ {
		if i == 150 {
			continue
		}
		seedRow(ctx, t, r, helixdb.LabelAudit, "at", int64(i), base+int64(i)*minute, nil)
	}
	rows := auditRows(ctx, t, r)
	require.Len(t, rows, 300)

	exact := func(at int64) (int64, bool) {
		var best int64
		for seq, rowAt := range rows {
			if rowAt >= at && (best == 0 || seq < best) {
				best = seq
			}
		}
		return best, best > 0
	}
	for name, at := range map[string]int64{
		"the beginning":              base + minute,
		"the middle":                 base + 151*minute,
		"the last row":               base + 301*minute,
		"between two rows":           base + 7*minute + 1,
		"where no row is":            base + 150*minute,
		"just under where no row is": base + 149*minute + 59_000,
		"before the first row":       base - 1,
		"after the last row":         base + 301*minute + 1,
	} {
		t.Run(name, func(t *testing.T) {
			seq, ok, err := r.FirstChangeSince(ctx, time.UnixMilli(at).UTC())
			require.NoError(t, err)
			want, wantOK := exact(at)
			assert.Equal(t, want, seq)
			assert.Equal(t, wantOK, ok)
			if ok {
				assert.GreaterOrEqual(t, rows[seq], at, "the row is at or after the time")
			}
		})
	}

	// An empty log: no row, and no error.
	_, err := r.client.Cypher(ctx, "empty_audit", "MATCH (n:Audit) DELETE n", nil)
	require.NoError(t, err)
	seq, ok, err := r.FirstChangeSince(ctx, time.UnixMilli(base).UTC())
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, seq)

	// Every request filtered on `seq` under its index.
	assertEngineIndexed(ctx, t, r, "the seek")
}

// assertEngineIndexed asks the engine's diagnostics after a step: its
// `queries.missing_indexes` is `pass` — nothing filtered without an index.
func assertEngineIndexed(ctx context.Context, t *testing.T, r *Repo, step string) {
	t.Helper()
	checks, err := r.client.Diagnostics(ctx)
	require.NoError(t, err)
	for _, c := range checks {
		if c.ID == "queries.missing_indexes" {
			assert.Equal(t, "pass", c.Status, "after %s the engine's line is: %s | %s", step, c.Summary, c.Detail)
			return
		}
	}
	t.Fatalf("after %s the engine's diagnostics carry no queries.missing_indexes", step)
}

// The feed at a time after a step of the server's clock: what the seek
// answers over rows whose time does not rise with their seq, and what a feed
// opened there shows — pinned as the code answers today, not as it should
// (docs/helixdb.md, section 3, "What the read assumes"). The rows are seeded
// as the clock would stamp them across a step back, and the feed is
// `Changes` from `seq - 1`, the page `Service.ChangesAt` opens. In the first
// log the search's first probe is the middle, seq 2 — the first row after
// the step, before the time — so the search goes above it and never below:
// it lands on seq 4, and change 1, written before the step at a time at or
// after the bound, is never shown. In the second the search lands where an
// exact scan does, on a row from before the step, and the feed shows change
// 3 too — written after the step, before the time. So a feed opened by a
// time skips a change or shows one the time would cut; it never opens on a
// row before the time. A complete read at any point of the year needs an
// index on the time, and none is in the contract.
func TestFirstChangeSinceAfterAClockStepSkipsAChangeBeforeTheStep(t *testing.T) {
	noon := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	at := func(ms int64) time.Time { return noon.Add(time.Duration(ms) * time.Millisecond) }
	for _, tc := range []struct {
		name  string
		ms    []int64 // the rows' `at`, seq 1–4, in milliseconds from noon
		from  int64   // the time the feed is opened at
		land  int64   // the seq the search lands on
		exact int64   // the smallest seq at or after the time, as a whole read answers
		feed  []int64 // what `Changes` from `land - 1` shows, by cursor
	}{
		{"a change from before the step is skipped", []int64{25, 5, 10, 40}, 20, 4, 1, []int64{4}},
		{"a change from after the step, before the time, is shown", []int64{0, 20, 5, 30}, 6, 2, 2, []int64{2, 3, 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t)
			ctx := t.Context()
			for i, ms := range tc.ms {
				seedRow(ctx, t, r, helixdb.LabelAudit, "at", int64(i+1), at(ms).UnixMilli(),
					helix.Props{helix.Prop("action", helix.ExprVal("concept.put"))})
			}
			rows := fakeSeries(auditRows(ctx, t, r))
			require.Len(t, rows, 4)

			seq, ok, err := r.FirstChangeSince(ctx, at(tc.from))
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.land, seq, "the row the search lands on")
			exact, _ := rows.exact(at(tc.from).UnixMilli())
			assert.Equal(t, tc.exact, exact, "the row a whole read would open the feed at")

			changes, _, err := r.Changes(ctx, seq-1, 10, nil)
			require.NoError(t, err)
			cursors := make([]int64, 0, len(changes))
			for _, c := range changes {
				cursors = append(cursors, c.Cursor)
			}
			assert.Equal(t, tc.feed, cursors, "the feed opened there")
		})
	}
}

// A window of the episodes: the first page finds the window's first row by
// the seek and reads on `seq`; the next pages take the last row's seq. A tie
// at one millisecond is not lost between pages, a foreign bundle's episode
// never shows to a restricted token, the caller's `until` cuts the page at
// the first row at or after it, and an empty window is empty.
func TestEpisodesInWindowPagesTheLogBetweenTwoTimes(t *testing.T) {
	r := New(testdb.Another(t)) // as above: the diagnostics are read here, of this test's reads alone
	ctx := t.Context()
	t1 := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	t2, t3 := t1.Add(time.Hour), t1.Add(2*time.Hour)
	episode := func(bundle string) helix.Props {
		return helix.Props{
			helix.Prop("bundle_id", helix.ExprVal(bundle)), helix.Prop(propContent, helix.ExprVal("a note")),
			helix.Prop("actor", helix.ExprVal("ann")), helix.Prop("pending", helix.ExprVal(true)),
		}
	}
	const a, b = "bundle-a", "bundle-b"
	// Five rows share t1 — the last one above a seq that has no row.
	type row struct {
		seq    int64
		bundle string
		at     time.Time
	}
	for _, e := range []row{
		{1, a, t1}, {2, b, t1}, {3, a, t1}, {4, a, t1}, {6, a, t1},
		{7, b, t2}, {8, a, t2}, {9, a, t3}, {10, b, t3},
	} {
		seedRow(ctx, t, r, helixdb.LabelEpisode, "happened_at", e.seq, e.at.UnixMilli(), episode(e.bundle))
	}
	ids := func(out []Episode) []int64 {
		got := make([]int64, 0, len(out))
		for _, e := range out {
			got = append(got, e.ID)
			assert.Equal(t, "a note", e.Content)
		}
		return got
	}

	// A tie at one millisecond, two rows a page: the five rows of t1 come
	// through, the one above the gap too.
	var got []int64
	var after int64
	for range 5 {
		out, next, hasMore, err := r.EpisodesInWindow(ctx, nil, t1, t2, after, 2)
		require.NoError(t, err)
		got, after = append(got, ids(out)...), next
		if !hasMore {
			break
		}
	}
	assert.Equal(t, []int64{1, 2, 3, 4, 6}, got)

	for _, tc := range []struct {
		name         string
		ids          []string
		since, until time.Time
		after        int64
		limit        int
		want         []int64
		next         int64
		more         bool
	}{
		{name: "every bundle, open", since: t1, until: time.Time{}, limit: 10, want: []int64{1, 2, 3, 4, 6, 7, 8, 9, 10}, next: 10},
		{name: "bundle a", ids: []string{a}, since: t1, until: time.Time{}, limit: 10, want: []int64{1, 3, 4, 6, 8, 9}, next: 9},
		{name: "bundle b", ids: []string{b}, since: t1, until: time.Time{}, limit: 10, want: []int64{2, 7, 10}, next: 10},
		{name: "an unknown bundle", ids: []string{"zzz"}, since: t1, until: time.Time{}, limit: 10, want: []int64{}},
		{name: "until cuts at a row's time", since: t1, until: t2, limit: 10, want: []int64{1, 2, 3, 4, 6}, next: 6},
		{name: "until inside the log", ids: []string{a}, since: t1, until: t3, limit: 10, want: []int64{1, 3, 4, 6, 8}, next: 8},
		{name: "an empty window", since: t1.Add(time.Minute), until: t2, limit: 10, want: []int64{}},
		{name: "before the first row", since: t1.Add(-time.Hour), until: t2, limit: 10, want: []int64{1, 2, 3, 4, 6}, next: 6},
		{name: "after the last row", since: t3.Add(time.Millisecond), until: time.Time{}, limit: 10, want: []int64{}},
		{name: "past the end", since: t1, until: time.Time{}, after: 10, limit: 10, want: []int64{}, next: 10},
		{name: "the next page of a tie", since: t1, until: t2, after: 2, limit: 10, want: []int64{3, 4, 6}, next: 6},
		{name: "a restricted next page", ids: []string{b}, since: t1, until: time.Time{}, after: 2, limit: 10, want: []int64{7, 10}, next: 10},
		{name: "no rows asked", since: t1, until: time.Time{}, limit: 0, want: []int64{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, next, hasMore, err := r.EpisodesInWindow(ctx, tc.ids, tc.since, tc.until, tc.after, tc.limit)
			require.NoError(t, err)
			assert.Equal(t, tc.want, ids(out))
			assert.Equal(t, tc.next, next)
			assert.False(t, hasMore, "nothing follows: the page is not full")
			if tc.want == nil {
				assert.NotNil(t, out)
			}
		})
	}

	// A full page says more: three rows a page over the whole log.
	out, next, hasMore, err := r.EpisodesInWindow(ctx, nil, t1, time.Time{}, 0, 3)
	require.NoError(t, err)
	assert.Equal(t, []int64{1, 2, 3}, ids(out))
	assert.Equal(t, int64(3), next)
	assert.True(t, hasMore, "a row of the window follows the page")

	// Every request filtered under an index: the seek's probes and the pages.
	assertEngineIndexed(ctx, t, r, "the window")
}

// The window of the agents' log (`EpisodesInWindow`) after the same step of
// the server's clock: its first page is opened by the lower search alone and
// stops at its first row at or after `until`, so it loses a row of the
// window on either side. With seq 1–4 at noon + [0, 20, 5, 30] ms and the
// window [noon, noon + 10 ms], the search lands on seq 1 and the page stops
// at seq 2, a row from before the step: seq 3, inside the window, stands
// above the stop — the page [1], where the read from the head says [3, 1].
// With seq 1–4 at noon + [25, 5, 10, 40] ms and the window from noon + 20 ms,
// the search lands on seq 4, as it does for the console's page below its
// floor: seq 1 stands below the start — the page [4], where the read from the
// head says [4, 1]. Pinned as the code answers today; what would move it is
// the index the tests of the console's page name.
func TestEpisodesInWindowAfterAClockStepMissesARowOfTheWindow(t *testing.T) {
	noon := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	at := func(ms int64) time.Time { return noon.Add(time.Duration(ms) * time.Millisecond) }
	ids := func(out []Episode) []int64 {
		got := make([]int64, 0, len(out))
		for _, e := range out {
			got = append(got, e.ID)
		}
		return got
	}
	for _, tc := range []struct {
		name         string
		ms           []int64 // the rows' time, seq 1–4, in milliseconds from noon
		since, until time.Time
		want         []int64 // the page, oldest first
		head         []int64 // what the read from the head answers, newest first
	}{
		{"a row above the stop", []int64{0, 20, 5, 30}, at(0), at(10), []int64{1}, []int64{3, 1}},
		{"a row below the start", []int64{25, 5, 10, 40}, at(20), time.Time{}, []int64{4}, []int64{4, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t)
			ctx := t.Context()
			b := seedBundle(t, r, slugOps)
			for i, ms := range tc.ms {
				seedRow(ctx, t, r, helixdb.LabelEpisode, "happened_at", int64(i+1), at(ms).UnixMilli(), helix.Props{
					helix.Prop("bundle_id", helix.ExprVal(b.ID)), helix.Prop(propContent, helix.ExprVal("a note")),
					helix.Prop("actor", helix.ExprVal("bob")), helix.Prop("pending", helix.ExprVal(true)),
				})
			}
			out, next, hasMore, err := r.EpisodesInWindow(ctx, []string{b.ID}, tc.since, tc.until, 0, 10)
			require.NoError(t, err)
			assert.Equal(t, tc.want, ids(out), "the page, oldest first")
			assert.Equal(t, tc.want[len(tc.want)-1], next, "the cursor is the page's last row")
			assert.False(t, hasMore, "the page is not full")

			head, _, err := r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{Since: tc.since, Until: tc.until}, 10)
			require.NoError(t, err)
			assert.Equal(t, tc.head, logIDs(head), "the read from the head")
		})
	}
}

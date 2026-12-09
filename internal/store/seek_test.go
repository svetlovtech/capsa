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

// The feed at a time after a step of the server's clock, over rows whose
// time does not rise with their seq — pinned as the code answers today, not
// as it should (docs/helixdb.md, section 3, "What the read assumes"). A feed
// opened by a time skips a change or shows one the time would cut; it never
// opens on a row before the time. A complete read at any point of the year
// needs an index on the time, and none is in the contract.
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

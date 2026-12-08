package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// windowRepo seeds a bundle's log across a day on the test's own clock and
// answers the repo and the bundle. Every row waits; rows 2 and 4 are ann's.
func windowRepo(t *testing.T) (*Repo, *Bundle, []time.Time) {
	t.Helper()
	ctx := t.Context()
	r := newRepo(t)
	b := seedBundle(t, r, slugOps)
	noon := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	times := []time.Time{noon, noon, noon.Add(time.Hour), noon.Add(3 * time.Hour), noon.Add(3 * time.Hour), noon.Add(26 * time.Hour)}
	for i, when := range times {
		actor := "bob"
		if i == 1 || i == 3 {
			actor = "ann"
		}
		seedRow(ctx, t, r, helixdb.LabelEpisode, "happened_at", int64(i+1), when.UnixMilli(), helix.Props{
			helix.Prop("bundle_id", helix.ExprVal(b.ID)), helix.Prop(propContent, helix.ExprVal("a note")),
			helix.Prop("actor", helix.ExprVal(actor)), helix.Prop("pending", helix.ExprVal(true)),
		})
	}
	return r, b, times
}

func logIDs(rows []EpisodeState) []int64 {
	out := make([]int64, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].ID)
	}
	return out
}

// The page is newest first inside its window; a tie at one millisecond is
// not lost between pages; the cursor walks to the end and past it.
func TestEpisodeLogInWindowPages(t *testing.T) {
	ctx := t.Context()
	r, b, times := windowRepo(t)
	ids := []string{b.ID}
	since, until := times[0], times[5].Add(-time.Millisecond)
	rows, total, next, err := r.EpisodeLogInWindow(ctx, ids, since, until, EpisodeFilter{}, 0, 2)
	require.NoError(t, err)
	assert.Equal(t, []int64{5, 4}, logIDs(rows), "newest first")
	assert.Equal(t, int64(4), next, "the cursor is the page's oldest row")
	assert.Equal(t, 5, total)

	var got []int64
	for next > 0 {
		rows, total, next, err = r.EpisodeLogInWindow(ctx, ids, since, until, EpisodeFilter{}, next, 2)
		require.NoError(t, err)
		assert.Equal(t, 5, total, "the total is the window's on every page")
		got = append(got, logIDs(rows)...)
	}
	assert.Equal(t, []int64{3, 2, 1}, got, "the tie at three hours and at noon is whole")

	rows, total, next, err = r.EpisodeLogInWindow(ctx, ids, since, until, EpisodeFilter{}, 1, 2)
	require.NoError(t, err)
	assert.Empty(t, rows, "a cursor under the first row: the next page past the end")
	assert.Equal(t, int64(0), next)
	assert.Equal(t, 5, total)
}

// A window before the first row, after the last, between two rows and
// reversed is empty: no rows, no cursor, a total of zero — and no error.
func TestEpisodeLogInWindowEmpty(t *testing.T) {
	ctx := t.Context()
	r, b, times := windowRepo(t)
	ids := []string{b.ID}
	before, after := times[0].Add(-time.Hour), times[5].Add(time.Hour)
	cases := []struct {
		name         string
		since, until time.Time
	}{
		{"before the first row", before, times[0].Add(-time.Millisecond)},
		{"after the last row", after, after.Add(time.Hour)},
		{"between two rows", times[1].Add(time.Minute), times[2].Add(-time.Minute)},
		{"a start after the end", times[3], times[1]},
		{"only a start, after the last row", after, time.Time{}},
		{"only an end, before the first row", time.Time{}, before},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, total, next, err := r.EpisodeLogInWindow(ctx, ids, tc.since, tc.until, EpisodeFilter{}, 0, 10)
			require.NoError(t, err)
			assert.Empty(t, rows)
			assert.Equal(t, 0, total)
			assert.Equal(t, int64(0), next)
		})
	}
	rows, _, _, err := r.EpisodeLogInWindow(ctx, ids, times[0], time.Time{}, EpisodeFilter{}, 0, 0)
	require.NoError(t, err)
	assert.Empty(t, rows, "no rows asked")
}

// The totals are the window's behind its filters; `until` at a row's time
// keeps that row; a restricted token never sees a foreign bundle's episode.
func TestEpisodeLogInWindowFilters(t *testing.T) {
	ctx := t.Context()
	r, b, times := windowRepo(t)
	foreign := seedBundle(t, r, "foreign")
	seedRow(ctx, t, r, helixdb.LabelEpisode, "happened_at", 7, times[2].UnixMilli(), helix.Props{
		helix.Prop("bundle_id", helix.ExprVal(foreign.ID)), helix.Prop(propContent, helix.ExprVal("a foreign note")),
		helix.Prop("actor", helix.ExprVal("ann")), helix.Prop("pending", helix.ExprVal(true)),
	})
	cases := []struct {
		name  string
		f     EpisodeFilter
		until time.Time
		want  []int64
		total int
	}{
		{"the actor", EpisodeFilter{Actor: "ann"}, times[5], []int64{4, 2}, 2},
		{"the text", EpisodeFilter{Text: "A NOTE"}, times[5], []int64{6, 5, 4, 3, 2, 1}, 6},
		{"a text nowhere", EpisodeFilter{Text: "nowhere"}, times[5], []int64{}, 0},
		{"until at a row's time keeps it", EpisodeFilter{}, times[2], []int64{3, 2, 1}, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, total, _, err := r.EpisodeLogInWindow(ctx, []string{b.ID}, times[0], tc.until, tc.f, 0, 10)
			require.NoError(t, err)
			assert.Equal(t, tc.want, logIDs(rows))
			assert.Equal(t, tc.total, total)
		})
	}
	rows, total, _, err := r.EpisodeLogInWindow(ctx, []string{b.ID}, times[0], times[5], EpisodeFilter{Actor: "ann"}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{4, 2}, logIDs(rows), "a foreign bundle's episode never shows")
	assert.Equal(t, 2, total)
}

// The two readings are equal on the same log: the route's read from the head
// and the window's through the seek — the rows in the same order and the
// same totals, at the window's first page and the next, with and without
// the filters.
func TestEpisodeLogInWindowMatchesTheRoute(t *testing.T) {
	ctx := t.Context()
	r, b, times := windowRepo(t)
	filters := []EpisodeFilter{
		{},
		{Actor: "ann"},
		{Text: "note"},
		{Until: times[3]},
		{Since: times[1], Actor: "bob", Text: "note"},
	}
	for _, f := range filters {
		t.Run(f.Actor+f.Text, func(t *testing.T) {
			since, until := f.Since, f.Until
			if since.IsZero() {
				since = times[0]
			}
			if until.IsZero() {
				until = times[5]
			}
			want, wantTotal, err := r.ListEpisodeStates(ctx, b.ID, f, 3)
			require.NoError(t, err)
			got, total, next, err := r.EpisodeLogInWindow(ctx, []string{b.ID}, since, until, f, 0, 3)
			require.NoError(t, err)
			assert.Equal(t, logIDs(want), logIDs(got), "the first page")
			assert.Equal(t, want, got, "the first page, whole")
			assert.Equal(t, wantTotal, total)
			if next == 0 {
				return // the window is one page: there is no next
			}
			want, _, err = r.ListEpisodeStates(ctx, b.ID, f, 6)
			require.NoError(t, err)
			if len(want) > 3 {
				want = want[3:]
			} else {
				want = []EpisodeState{}
			}
			got, total, next, err = r.EpisodeLogInWindow(ctx, []string{b.ID}, since, until, f, next, 3)
			require.NoError(t, err)
			assert.Equal(t, want, got, "the next page")
			assert.Equal(t, wantTotal, total)
			assert.Equal(t, int64(0), next, "nothing follows")
		})
	}
}

// readRows is what one read of the log answered, in seq order — a waiting
// note of ann's at each time — built without a server.
func readRows(t *testing.T, rows ...[2]int64) []Row {
	t.Helper()
	var raw strings.Builder
	raw.WriteByte('[')
	for i, row := range rows {
		if i > 0 {
			raw.WriteByte(',')
		}
		fmt.Fprintf(&raw, `{"seq": %d, "bundle_id": "b", "%s": "a note", "actor": "ann", "happened_at": %d, "pending": true}`,
			row[0], propContent, row[1])
	}
	raw.WriteByte(']')
	out, err := Rows(json.RawMessage(raw.String()))
	require.NoError(t, err)
	return out
}

// The window is by each row's own time, cut in Go over what one read
// answered — a unit test, no server. The seeks and the read are separate
// requests: an episode written after the upper seek, above until, is in the
// read when that seek found no ceiling to limit it, and after a step of the
// server's clock a row that happened before since stands above the floor.
// Neither is kept; a bound at a row's time keeps the row.
func TestStatesInWindowCutByTheRowsOwnTime(t *testing.T) {
	noon := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) int64 { return noon.Add(d).UnixMilli() }
	rows := readRows(t,
		[2]int64{1, at(0)},
		[2]int64{2, at(time.Hour)},
		[2]int64{3, at(-10 * time.Minute)}, // above seq 2, before noon
		[2]int64{4, at(5 * time.Hour)},
	)
	cases := []struct {
		name         string
		since, until time.Time
		want         []int64
	}{
		{"a row above until, though no ceiling was found", noon, noon.Add(2 * time.Hour), []int64{1, 2}},
		{"a row below since, above the floor", noon, noon.Add(6 * time.Hour), []int64{1, 2, 4}},
		{"only an end: the row before noon is inside", time.Time{}, noon.Add(2 * time.Hour), []int64{1, 2, 3}},
		{"only a start", noon, time.Time{}, []int64{1, 2, 4}},
		{"no bound", time.Time{}, time.Time{}, []int64{1, 2, 3, 4}},
		{"a bound at a row's time keeps it", noon.Add(time.Hour), noon.Add(5 * time.Hour), []int64{2, 4}},
		{"a start inside a row's millisecond keeps it: the engine compares milliseconds", noon.Add(time.Hour + 500*time.Microsecond), time.Time{}, []int64{2, 4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kept, err := statesInWindow(rows, []string{"b"}, tc.since, tc.until, EpisodeFilter{})
			require.NoError(t, err)
			assert.Equal(t, tc.want, logIDs(kept), "the window's rows, oldest first — the total is their count")
		})
	}
}

// A row that happened before the window but carries a seq above its floor —
// what a step of the server's clock leaves — is left out, as the route's own
// scan leaves it out: the two readings are equal there too.
func TestEpisodeLogInWindowLeavesOutARowBeforeItAboveItsFloor(t *testing.T) {
	ctx := t.Context()
	r, b, times := windowRepo(t)
	seedRow(ctx, t, r, helixdb.LabelEpisode, "happened_at", 7, times[0].Add(-time.Minute).UnixMilli(), helix.Props{
		helix.Prop("bundle_id", helix.ExprVal(b.ID)), helix.Prop(propContent, helix.ExprVal("a note")),
		helix.Prop("actor", helix.ExprVal("bob")), helix.Prop("pending", helix.ExprVal(true)),
	})
	since, until := times[0], times[5]
	want, wantTotal, err := r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{Since: since, Until: until}, 10)
	require.NoError(t, err)
	got, total, next, err := r.EpisodeLogInWindow(ctx, []string{b.ID}, since, until, EpisodeFilter{}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, want, got, "the route's scan and the window's reading")
	assert.Equal(t, wantTotal, total)
	assert.Equal(t, int64(0), next)
}

// steppedRepo seeds one bundle's log across a step of the server's clock:
// seq 1… at the milliseconds from noon given, out of order as the clock
// made them. Every row waits and is bob's, as windowRepo's.
func steppedRepo(t *testing.T, ms ...int64) (*Repo, *Bundle, time.Time) {
	t.Helper()
	ctx := t.Context()
	r := newRepo(t)
	b := seedBundle(t, r, slugOps)
	noon := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	for i, at := range ms {
		seedRow(ctx, t, r, helixdb.LabelEpisode, "happened_at", int64(i+1), noon.UnixMilli()+at, helix.Props{
			helix.Prop("bundle_id", helix.ExprVal(b.ID)), helix.Prop(propContent, helix.ExprVal("a note")),
			helix.Prop("actor", helix.ExprVal("bob")), helix.Prop("pending", helix.ExprVal(true)),
		})
	}
	return r, b, noon
}

// After a step of the server's clock the seek is not a whole read. This
// pins what the code answers today, not what it should (docs/helixdb.md,
// section 3, "What the read assumes"). The clock stood at noon + 20 ms,
// stepped back to noon + 5 ms and rose again: seq 1–4 at noon +
// [0, 20, 5, 30] ms. The window [noon, noon + 10 ms] holds two rows by their
// time, seq 1 and seq 3. The lower search lands on seq 1. The upper — the
// first row at or after noon + 11 ms — probes the middle first, seq 2 at
// 20 ms, and goes below it: it lands on seq 2, a row from before the step.
// So seq 3, written after the step, stands above the ceiling; the span is
// one row and the read reaches seq 1 alone — the page [1], the total 1,
// where the read from the head, complete at any cost, says [3, 1] and 2.
// The row a search lands on is always at or after its time; what stands on
// the wrong side of it is lost. What would move it: an index on the window's
// second bound — measured harmful to the admin route's own read, section 3
// of docs/helixdb.md — and that is not this test's to want.
//
// The same rows without `until` are read whole: the lower search lands on
// seq 1, and the row written after the step is above the floor.
func TestEpisodeLogInWindowAfterAClockStepMissesARowAboveTheCeiling(t *testing.T) {
	ctx := t.Context()
	r, b, noon := steppedRepo(t, 0, 20, 5, 30)
	ids := []string{b.ID}
	since, until := noon, noon.Add(10*time.Millisecond)
	got, total, next, err := r.EpisodeLogInWindow(ctx, ids, since, until, EpisodeFilter{}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{1}, logIDs(got), "the one row between the floor and the ceiling")
	assert.Equal(t, 1, total)
	assert.Equal(t, int64(0), next)

	want, wantTotal, err := r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{Since: since, Until: until}, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{3, 1}, logIDs(want), "the read from the head reaches seq 3")
	assert.Equal(t, 2, wantTotal)

	got, total, next, err = r.EpisodeLogInWindow(ctx, ids, since, time.Time{}, EpisodeFilter{}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{4, 3, 2, 1}, logIDs(got), "no `until`: every row of the window")
	assert.Equal(t, 4, total)
	assert.Equal(t, int64(0), next)
}

// The mirror of the test above, without `until`: a row inside the window
// below the floor, and what the code answers today. The clock stood at
// noon + 25 ms, stepped back to noon + 5 ms and rose again: seq 1–4 at
// noon + [25, 5, 10, 40] ms. The window runs from noon + 20 ms and holds
// seq 1 and seq 4 by their time. The search probes the middle first — seq 2
// at 5 ms, the first row after the step, before the window — and goes above
// it: to seq 3, before the window too, and so to seq 4. It lands on seq 4,
// the floor is 3, and the read never reaches seq 1, written before the step
// at a time inside the window — the page [4], the total 1, where the read
// from the head says [4, 1] and 2. A search goes below a probe only when the
// probe's row is at or after the time, so a row from before the step is lost
// whenever the middle of the log is a row from after it. What would move it
// is the index the test above names.
func TestEpisodeLogInWindowAfterAClockStepMissesARowBelowTheFloor(t *testing.T) {
	ctx := t.Context()
	r, b, noon := steppedRepo(t, 25, 5, 10, 40)
	since := noon.Add(20 * time.Millisecond)
	got, total, next, err := r.EpisodeLogInWindow(ctx, []string{b.ID}, since, time.Time{}, EpisodeFilter{}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{4}, logIDs(got), "the one row above the floor")
	assert.Equal(t, 1, total)
	assert.Equal(t, int64(0), next)

	want, wantTotal, err := r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{Since: since}, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{4, 1}, logIDs(want), "the read from the head reaches seq 1")
	assert.Equal(t, 2, wantTotal)
}

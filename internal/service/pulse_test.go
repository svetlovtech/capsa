package service

import (
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// pulseFixture stores two notes in each of two bundles, under two actors.
func pulseFixture(t *testing.T, svc *Service) {
	t.Helper()
	for _, actor := range []string{fixtureAlice, "bob"} {
		writer := &store.Token{Name: actor, Scopes: []string{store.ScopeWrite}}
		for _, slug := range []string{"ops", fixtureBeta} {
			_, _, err := svc.PutConcept(t.Context(), writer, slug, "notes/"+actor, "---\ntype: Note\n---\n# Title\n\nThe body of the note.\n")
			require.NoError(t, err, slug)
		}
	}
}

// A bundle outside the token's list is in no count — in the change feed's days and in the query
// log's hours alike — and no count carries a body or a query's text. A restricted token's query
// count names its bundles' searches alone: a search of every bundle is in none of them.
func TestPulseCountsInsideTheTokensBundles(t *testing.T) {
	svc := New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	pulseFixture(t, svc)
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	ids := map[string]string{}
	for _, b := range bundles {
		ids[b.Slug] = b.ID
	}
	const secret = "zzzquux"
	// The first search of ops comes back empty, the others with one hit; the
	// latencies span 10 to 300 ms.
	for i, q := range []struct {
		bundle           string
		results, latency int
	}{
		{ids["ops"], 0, 10}, {ids["ops"], 1, 20}, {ids["ops"], 1, 300},
		{ids[fixtureBeta], 1, 40}, {ids[fixtureBeta], 1, 50}, {"", 1, 60},
	} {
		require.NoError(t, svc.repo.QueryLog(t.Context(), "", "memory_search", secret+string(rune('a'+i)), q.bundle, "vector",
			time.Duration(q.latency)*time.Millisecond, q.results, nil, nil, nil))
	}

	free := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeAdmin}}
	restricted := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeAdmin}, BundleIDs: []string{ids["ops"]}}

	days, err := svc.ChangesByDay(t.Context(), restricted, 7, time.Now())
	require.NoError(t, err)
	require.Len(t, days.Days, 7)
	assert.Equal(t, 2, days.Rows, "only its own bundle's writes")
	assert.Equal(t, 2, days.Days[len(days.Days)-1].Total)
	assert.Equal(t, []string{auditConceptPut}, days.Kinds)
	assert.ElementsMatch(t, []ActorCount{{Actor: fixtureAlice, Changes: 1}, {Actor: "bob", Changes: 1}}, days.Actors)
	assert.False(t, days.Cut)

	hours, err := svc.QueriesByHour(t.Context(), restricted, 7, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 3, hours.Rows, "only its own bundle's searches; the one of every bundle is in none")
	sum := 0
	for _, c := range hours.Cells {
		sum += c.Queries
	}
	assert.Equal(t, 3, sum, "a search falls in one cell")
	assert.Equal(t, 1, sumHours(hours, func(l HourLine) int { return l.Empty }), "the empty answer is counted")
	assert.Equal(t, 20, hours.P50Ms, "the window's: the nearest rank over its three searches — 10, 20, 300")
	assert.Equal(t, 300, hours.P95Ms)

	// An unrestricted token sees every bundle. A line's p50 and p95 are the
	// nearest rank of its hour's latencies: between the smallest and the
	// largest the fixture wrote, and in order.
	days, err = svc.ChangesByDay(t.Context(), free, 0, time.Now())
	require.NoError(t, err)
	assert.Len(t, days.Days, DefaultPulseDays)
	assert.Equal(t, 4, days.Rows)
	hours, err = svc.QueriesByHour(t.Context(), free, 0, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 6, hours.Rows)
	assert.Equal(t, 6, sumHours(hours, func(l HourLine) int { return l.Queries }))
	assert.Equal(t, 1, sumHours(hours, func(l HourLine) int { return l.Empty }))
	assert.Equal(t, 40, hours.P50Ms, "10, 20, 40, 50, 60, 300: ceil(0.5·6) is the third")
	assert.Equal(t, 300, hours.P95Ms)
	for _, l := range hours.Hours {
		if l.Queries == 0 {
			assert.Equal(t, HourLine{Hour: l.Hour}, l, "an hour nothing fell in is zero")
			continue
		}
		assert.GreaterOrEqual(t, l.P50Ms, 10)
		assert.LessOrEqual(t, l.P95Ms, 300)
		assert.LessOrEqual(t, l.P50Ms, l.P95Ms)
	}
	assert.Len(t, hours.Cells, 7*24, "every weekday and hour is a cell, the empty ones among them")

	_, err = svc.ChangesByDay(t.Context(), nil, 0, time.Now())
	require.ErrorIs(t, err, ErrForbidden, "no token is no count")
	_, err = svc.QueriesByHour(t.Context(), nil, 0, time.Now())
	assert.ErrorIs(t, err, ErrForbidden)
}

// The window's p50 and p95 are the nearest rank over every search of the window together — whatever
// day or hour it fell in, an empty one among them — and no hour's own figures: the sample is 10, 40,
// 50, 60, 70, 80, 900 over three days, so ceil(0.5·7) is the fourth (60, where hour 10 alone says 10
// and hour 14 says 50) and ceil(0.95·7) the seventh (900 — an empty search's latency).
func TestPulseWindowLatencyIsTheNearestRankOverEverySearch(t *testing.T) {
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	sample := []struct{ day, hour, latency, results int }{
		{0, 10, 10, 5}, {0, 10, 900, 0},
		{1, 14, 40, 3}, {1, 14, 50, 0}, {1, 14, 60, 2},
		{2, 23, 70, 1}, {2, 23, 80, 0},
	}
	ticks := make([]store.QueryTick, 0, len(sample))
	for _, q := range sample {
		ticks = append(ticks, store.QueryTick{At: since.AddDate(0, 0, q.day).Add(time.Duration(q.hour) * time.Hour), LatencyMs: q.latency, Results: q.results})
	}

	hours := countQueries(ticks, since, false)
	require.Equal(t, 7, hours.Rows)
	assert.Equal(t, 60, hours.P50Ms)
	assert.Equal(t, 900, hours.P95Ms)
	assert.Equal(t, 7, sumHours(hours, func(l HourLine) int { return l.Queries }), "every search is in an hour, and in the window once")
	assert.Equal(t, 3, sumHours(hours, func(l HourLine) int { return l.Empty }))
	for h, want := range map[int]HourLine{
		10: {Hour: 10, Queries: 2, Empty: 1, P50Ms: 10, P95Ms: 900},
		14: {Hour: 14, Queries: 3, Empty: 1, P50Ms: 50, P95Ms: 60},
		23: {Hour: 23, Queries: 2, Empty: 1, P50Ms: 70, P95Ms: 80},
	} {
		assert.Equal(t, want, hours.Hours[h], "the hour's own figures, which the window's are not")
	}
	assert.Equal(t, HourLine{Hour: 0}, hours.Hours[0], "an hour nothing fell in is zero")

	none := countQueries(nil, since, false)
	assert.Equal(t, &QueryHours{From: since.Format(pulseDay), Cells: none.Cells, Hours: none.Hours}, none,
		"no search: the two at zero, and the count says why")
}

// On a server of the test's own: the window holds more searches than a page of the listing (1,000)
// — the newest of them quick, the oldest slow — and its p50 and p95 are the nearest rank over all of
// them, as the hours hold them together, where the listing's page alone would have said otherwise.
func TestPulseWindowLatencyHoldsBeyondTheListingsPage(t *testing.T) {
	svc := New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	const slow, quick, page = 900, 10, 1000
	const older = 53 // 5 % of the window past the page's 1,000: the p95's tail
	for i := range older + page {
		latency, results := quick, 1
		if i < older {
			latency, results = slow, 0 // the oldest: empty, and slow
		}
		// Unawaited, as a search is logged; the last one awaited makes the
		// rows before it durable.
		opts := []store.SendOption{store.Unawaited()}
		if i == older+page-1 {
			opts = nil
		}
		require.NoError(t, svc.repo.QueryLog(t.Context(), "", "memory_search", "q"+strconv.Itoa(i), "", "vector",
			time.Duration(latency)*time.Millisecond, results, nil, nil, nil, opts...))
	}
	rows, err := svc.repo.RecentQueries(t.Context(), 2*page)
	require.NoError(t, err)
	require.Len(t, rows, older+page)

	hours, err := svc.QueriesByHour(t.Context(), &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeAdmin}}, 0, time.Now())
	require.NoError(t, err)
	require.Equal(t, older+page, hours.Rows)
	assert.Equal(t, quick, hours.P50Ms)
	assert.Equal(t, slow, hours.P95Ms, "the slow searches past the page are in the window's figure")

	// The same rows, read by the listing: the newest page alone says
	// otherwise; the whole window says what the pulse says.
	newest, every := make([]int, 0, page), make([]int, 0, len(rows))
	byHour := map[int][]int{}
	empties := map[int]int{}
	for i, row := range rows {
		every = append(every, row.LatencyMs)
		if i < page {
			newest = append(newest, row.LatencyMs)
		}
		h := row.CreatedAt.UTC().Hour()
		byHour[h] = append(byHour[h], row.LatencyMs)
		if row.Results == 0 {
			empties[h]++
		}
	}
	slices.Sort(newest)
	assert.Equal(t, quick, nearestRank(newest, 0.95), "the listing's page would have said 10")
	slices.Sort(every)
	assert.Equal(t, nearestRank(every, 0.50), hours.P50Ms)
	assert.Equal(t, nearestRank(every, 0.95), hours.P95Ms)
	for _, line := range hours.Hours {
		sample := byHour[line.Hour]
		if len(sample) == 0 {
			assert.Equal(t, HourLine{Hour: line.Hour}, line)
			continue
		}
		slices.Sort(sample)
		assert.Equal(t, HourLine{Hour: line.Hour, Queries: len(sample), Empty: empties[line.Hour], P50Ms: nearestRank(sample, 0.50), P95Ms: nearestRank(sample, 0.95)}, line,
			"an hour's line is the nearest rank over its own searches")
	}
}

// sumHours adds one figure of the 24 lines up.
func sumHours(hours *QueryHours, f func(HourLine) int) int {
	sum := 0
	for _, l := range hours.Hours {
		sum += f(l)
	}
	return sum
}

// The nearest rank: the value at ceil(p·n), the first one for a single row.
func TestNearestRank(t *testing.T) {
	sample := []int{10, 20, 30, 40, 50, 60}
	assert.Equal(t, 30, nearestRank(sample, 0.50), "ceil(0.5·6) is 3: the third")
	assert.Equal(t, 60, nearestRank(sample, 0.95), "ceil(0.95·6) is 6")
	assert.Equal(t, 5, nearestRank([]int{5}, 0.50))
	assert.Equal(t, 5, nearestRank([]int{5}, 0.95))
	assert.Equal(t, 0, nearestRank(nil, 0.50))
	assert.Equal(t, 50, nearestRank([]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20,
		21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48, 49, 50,
		51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 79, 80,
		81, 82, 83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95, 96, 97, 98, 99, 100}, 0.50))
}

// aDayApart is a fixed zone whose calendar is a day away from UTC's at the
// instant given: behind it in the forenoon, ahead of it in the afternoon.
func aDayApart(utc time.Time) *time.Location {
	if utc.Hour() < 12 {
		return time.FixedZone("behind", -(utc.Hour()+1)*3600) // 23:00 yesterday at the latest
	}
	return time.FixedZone("ahead", (24-utc.Hour())*3600) // 00:00 tomorrow at the earliest
}

// The window's first day is the UTC calendar's whatever zone the server keeps: read from a zone
// whose date is a day away, the window still starts on UTC's yesterday and spans the days asked.
func TestPulseWindowIsTheUTCCalendar(t *testing.T) {
	tok := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeAdmin}}
	utc := time.Now().UTC()
	local := utc.In(aDayApart(utc))
	assert.NotEqual(t, utc.Format(pulseDay), local.Format(pulseDay), "the zone's calendar is a day away")

	bundles, since, n, err := pulseWindow(tok, 2, local)
	require.NoError(t, err)
	assert.Nil(t, bundles)
	assert.Equal(t, 2, n)
	assert.Equal(t, utc.AddDate(0, 0, -1).Format(pulseDay), since.Format(pulseDay))
	_, since, n, err = pulseWindow(tok, 999999, local)
	require.NoError(t, err)
	assert.Equal(t, MaxPulseDays, n)
	assert.Equal(t, utc.AddDate(0, 0, -(MaxPulseDays-1)).Format(pulseDay), since.Format(pulseDay))
	_, since, n, err = pulseWindow(tok, 0, local)
	require.NoError(t, err)
	assert.Equal(t, DefaultPulseDays, n)
	assert.Equal(t, utc.AddDate(0, 0, -(DefaultPulseDays-1)).Format(pulseDay), since.Format(pulseDay))
}

// ticksOfWalk is what the walk k answers: the cap, the tick i at (3i + k) seconds — three walks interleave without a tie.
func ticksOfWalk(since time.Time, k int) []store.ChangeTick {
	ticks := make([]store.ChangeTick, MaxPulseRows)
	for i := range ticks {
		ticks[i] = store.ChangeTick{At: since.Add(time.Duration(3*i+k) * time.Second), Kind: "concept.put", Actor: fmt.Sprintf("actor-%d", k)}
	}
	return ticks
}

// newestFirst says the ticks run from the newest, a tie in any order.
func newestFirst(ticks []store.ChangeTick) bool {
	return slices.IsSortedFunc(ticks, func(a, b store.ChangeTick) int { return b.At.Compare(a.At) })
}

// The merge of the feed's walks keeps the cap as each walk folds in: every walk answers the cap, and the merged window
// is never more than MaxPulseRows after a fold — not every walk's rows together, sorted and cut at the end. Cut is
// true, since a fold discarded rows.
func TestMergeTicksKeepsTheCapAsEachWalkFoldsIn(t *testing.T) {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var ticks []store.ChangeTick
	cut := false
	for k := range 3 {
		ticks, cut = mergeTicks(ticks, ticksOfWalk(since, k), cut, false)
		assert.LessOrEqual(t, len(ticks), MaxPulseRows, "the merged window holds no more than the cap after walk %d", k)
	}
	assert.True(t, cut)
	require.Len(t, ticks, MaxPulseRows)
	assert.True(t, newestFirst(ticks))
	// Of the 3 × MaxPulseRows ticks, numbered 0 to 3·MaxPulseRows − 1 by time, the newest MaxPulseRows stand.
	assert.Equal(t, since.Add(time.Duration(3*(MaxPulseRows-1)+2)*time.Second), ticks[0].At, "the newest of every walk is first")
	assert.Equal(t, since.Add(time.Duration(2*MaxPulseRows)*time.Second), ticks[MaxPulseRows-1].At, "and the oldest kept is the cap's last by time")
}

// The pulse over several databases counts the newest rows of the window whole: three walks answering the cap each merge
// into one window of the cap, cut, newest first.
func TestThePulseCountsTheNewestRowsOfEveryDatabaseWithinTheCap(t *testing.T) {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rows := make([]store.Bundle, 0, 3)
	for k := range 3 {
		rows = append(rows, store.Bundle{ID: fmt.Sprintf("id-%d", k), Slug: fmt.Sprintf("base-%d", k), Database: fmt.Sprintf("b_%d_da1b528", k)})
	}
	f := everyBaseOf(t, rows...)
	f.new = func(database string) *baseStore {
		return &baseStore{ticks: ticksOfWalk(since, int(database[2]-'0'))}
	}
	tok := &store.Token{ID: "tok", Name: "root", Scopes: []string{store.ScopeAdmin}}

	ticks, cut, err := f.svc.changeTicks(t.Context(), tok, nil, since)
	require.NoError(t, err)
	assert.True(t, cut)
	require.Len(t, ticks, MaxPulseRows)
	assert.True(t, newestFirst(ticks))
	assert.Equal(t, since.Add(time.Duration(3*(MaxPulseRows-1)+2)*time.Second), ticks[0].At)
	assert.Equal(t, since.Add(time.Duration(2*MaxPulseRows)*time.Second), ticks[MaxPulseRows-1].At)
	assert.Len(t, f.made, 3, "every database was asked once")
}

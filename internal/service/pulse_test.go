package service

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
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

// A bundle outside the token's list is in no count — in the change feed's
// days and in the query log's hours alike — and no count carries a body or a
// query's text. A restricted token's query count names its bundles' searches
// alone: a search of every bundle is in none of them.
func TestPulseCountsInsideTheTokensBundles(t *testing.T) {
	svc := New(store.New(testdb.New(t)), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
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
			time.Duration(q.latency)*time.Millisecond, q.results, nil))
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

// The window's first day is the UTC calendar's whatever zone the server
// keeps: read from a zone whose date is a day away, the window still starts
// on UTC's yesterday and spans the days asked, clamped.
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

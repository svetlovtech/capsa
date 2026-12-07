package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The funnel counts a bundle's queue and that bundle's alone: a bundle
// outside the token's list is in no count — it answers not found, like an
// unknown one — and its marks are not in another bundle's outcomes. The
// outcomes are the episodes the marks took out, a mark's audit row one mark;
// the ages are against the clock the caller names.
func TestQueueFunnelCountsInsideTheTokensBundles(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	one := remember(t, svc, writer, "kb", harborNote)
	two := remember(t, svc, writer, "kb", rentNote)
	_ = remember(t, svc, writer, "kb", ansibleNote)
	foreign := remember(t, svc, writer, "other", harborNote)
	_, _, err := svc.PutConcept(ctx, writer, "kb", beaconX, "---\ntype: Service\n---\n"+harborNote+"\n", DerivedFrom([]int64{one}))
	require.NoError(t, err)
	_, err = svc.TaskCreate(ctx, writer, "kb", TaskInput{Path: "tasks/review-rent", Title: "review the rent note"})
	require.NoError(t, err)
	_, err = svc.Consolidate(ctx, writer, "kb", []int64{one}, OutcomeApplied, []string{beaconX}, "")
	require.NoError(t, err)
	_, err = svc.Consolidate(ctx, writer, "kb", []int64{two}, OutcomeReview, nil, "tasks/review-rent")
	require.NoError(t, err)
	_, err = svc.Consolidate(ctx, writer, "other", []int64{foreign}, OutcomeNoop, nil, "")
	require.NoError(t, err)
	bundles, err := svc.ListBundles(ctx)
	require.NoError(t, err)
	ids := map[string]string{}
	for _, b := range bundles {
		ids[b.Slug] = b.ID
	}
	restricted := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeAdmin}, BundleIDs: []string{ids["kb"]}}
	free := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeAdmin}}
	now := time.Now()

	fun, err := svc.QueueFunnel(ctx, restricted, "kb", 0, now)
	require.NoError(t, err)
	assert.Equal(t, "kb", fun.Bundle)
	assert.Equal(t, 1, fun.Waiting, "the episode still waiting")
	require.NotNil(t, fun.OldestAt)
	assert.Equal(t, []AgeCount{{Age: fixtureUnderADay, Count: 1}, {Age: fixtureDayToWeek}, {Age: fixtureWeekToMonth}, {Age: fixtureOverAMonth}}, fun.Ages)
	assert.Equal(t, map[string]int{OutcomeApplied: 1, OutcomeReview: 1}, fun.Outcomes, "the other bundle's noop is in no count")
	assert.Equal(t, 2, fun.Marks)
	assert.Len(t, fun.Days, DefaultFunnelDays)
	assert.Equal(t, 2, sumFunnelDays(fun), "every episode that came out is on one day of the window")
	held := funnelDayHolding(fun)
	require.NotNil(t, held)
	assert.Equal(t, map[string]int{OutcomeApplied: 1, OutcomeReview: 1}, held.Outcomes)
	assert.False(t, fun.Cut)

	// The same queue three days on — a window of seven days still holds the
	// marks — the episode is a day to a week old; forty days on, over a
	// month, and the marks fell out of a window of thirty days.
	for _, c := range []struct {
		days, window, marks int
		want                []AgeCount
	}{
		{3, 7, 2, []AgeCount{{Age: fixtureUnderADay}, {Age: fixtureDayToWeek, Count: 1}, {Age: fixtureWeekToMonth}, {Age: fixtureOverAMonth}}},
		{40, 30, 0, []AgeCount{{Age: fixtureUnderADay}, {Age: fixtureDayToWeek}, {Age: fixtureWeekToMonth}, {Age: fixtureOverAMonth, Count: 1}}},
	} {
		fun, err := svc.QueueFunnel(ctx, restricted, "kb", c.window, now.AddDate(0, 0, c.days))
		require.NoError(t, err)
		assert.Equal(t, c.want, fun.Ages, "%d days on", c.days)
		assert.Len(t, fun.Days, c.window)
		assert.Equal(t, c.marks, fun.Marks)
		assert.Equal(t, c.marks, sumFunnelDays(fun))
		if c.marks == 0 {
			assert.Empty(t, fun.Outcomes, "the marks are older than the window")
		}
	}

	_, err = svc.QueueFunnel(ctx, restricted, "other", 0, now)
	require.ErrorIs(t, err, ErrNoBundle, "a bundle outside the token's list is in no count")
	_, err = svc.QueueFunnel(ctx, free, "missing", 0, now)
	require.ErrorIs(t, err, ErrNoBundle, "like an unknown one")

	fun, err = svc.QueueFunnel(ctx, free, "other", 0, now)
	require.NoError(t, err)
	assert.Equal(t, 0, fun.Waiting, "its one episode came out")
	assert.Nil(t, fun.OldestAt)
	assert.Equal(t, map[string]int{OutcomeNoop: 1}, fun.Outcomes, "its own count, and kb's marks in none of it")
	assert.Equal(t, 1, fun.Marks)
}

// funnelDayHolding is the one day of the window the episodes came out on,
// nil when every day is empty.
func funnelDayHolding(fun *QueueFunnel) *OutcomeDay {
	var held *OutcomeDay
	for i := range fun.Days {
		if fun.Days[i].Total > 0 {
			held = &fun.Days[i]
		}
	}
	return held
}

// sumFunnelDays adds the days' totals up.
func sumFunnelDays(fun *QueueFunnel) int {
	sum := 0
	for _, d := range fun.Days {
		sum += d.Total
	}
	return sum
}

// An age falls in the first class it is under: a day, a week, a month; then
// over a month. A negative age — a clock ahead of the server's — is of the
// first class.
func TestAgeClass(t *testing.T) {
	day := 24 * time.Hour
	for _, c := range []struct {
		age  time.Duration
		want int
	}{
		{-time.Hour, 0}, {0, 0}, {day - time.Second, 0},
		{day, 1}, {6 * day, 1},
		{7 * day, 2}, {29*day + time.Hour, 2},
		{30 * day, 3}, {3650 * day, 3},
	} {
		assert.Equal(t, c.want, ageClass(c.age), "an age of %s", c.age)
	}
}

// The window's days are the UTC calendar's whatever zone the server keeps:
// read from a zone whose date is a day away, the window is UTC's yesterday
// and today, and the mark is on today.
func TestQueueFunnelCountsTheUTCDay(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	one := remember(t, svc, writer, "kb", harborNote)
	_, err := svc.Consolidate(ctx, writer, "kb", []int64{one}, OutcomeNoop, nil, "")
	require.NoError(t, err)
	utc := time.Now().UTC()
	local := utc.In(aDayApart(utc))
	assert.NotEqual(t, utc.Format(funnelDay), local.Format(funnelDay), "the zone's calendar is a day away")

	fun, err := svc.QueueFunnel(ctx, writer, "kb", 2, local)
	require.NoError(t, err)
	assert.Equal(t, utc.AddDate(0, 0, -1).Format(funnelDay), fun.From, "the window starts on UTC's yesterday")
	require.Len(t, fun.Days, 2)
	assert.Equal(t, utc.Format(funnelDay), fun.Days[1].Day, "and ends on UTC's today")
	assert.Equal(t, 1, fun.Marks)
	assert.Equal(t, fun.Marks, sumFunnelDays(fun), "the mark is on a day of the window")
}

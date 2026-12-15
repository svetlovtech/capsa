package service

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// TestMissesCursorIsOfOneWindow: a cursor is read only in a window of its days — its ends exactly as many days
// apart — and only for a day. Anything else is refused with the remedy, as an invalid window: a cursor is
// untrusted input, and one written by hand names no window it likes.
func TestMissesCursorIsOfOneWindow(t *testing.T) {
	now := time.Date(2026, 12, 12, 21, 0, 0, 500000000, time.UTC)
	day := 24 * time.Hour
	made := func(days int, from, until time.Time) string {
		t.Helper()
		raw, err := json.Marshal(queryMissCursor{Days: days, From: from, Until: until, After: store.QueryMissCursor{Empty: true, Times: 3}})
		require.NoError(t, err)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	live := made(7, now.Add(-8*day), now.Add(-day))

	for _, tc := range []struct {
		name   string
		cursor string
		days   int
		read   bool
	}{
		{name: "made a day ago, to the instant", cursor: live, days: 7, read: true},
		{name: "made a nanosecond more than a day ago", cursor: made(7, now.Add(-8*day-time.Nanosecond), now.Add(-day-time.Nanosecond)), days: 7},
		{name: "made now", cursor: made(7, now.Add(-7*day), now), days: 7, read: true},
		{name: "whose end is later than now", cursor: made(7, now.Add(-7*day+time.Minute), now.Add(time.Minute)), days: 7},
		{name: "from 2000, with no end", cursor: theReviewsOwn, days: 7},
		{name: "from 2000, seven days long", cursor: made(7, time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2000, 1, 8, 0, 0, 0, 0, time.UTC)), days: 7},
		{name: "six days long, asked as seven", cursor: made(7, now.Add(-6*day), now), days: 7},
		{name: "eight days long, asked as seven", cursor: made(7, now.Add(-8*day), now), days: 7},
		{name: "of seven days, asked as three", cursor: live, days: 3},
		{name: "of thirty days, asked as thirty but seven long", cursor: made(30, now.Add(-7*day), now), days: 30},
		{name: "whose ends are swapped", cursor: made(7, now, now.Add(-7*day)), days: 7},
		{name: "not base64", cursor: "a*==", days: 7},
		{name: "not JSON", cursor: base64.RawURLEncoding.EncodeToString([]byte("[]")), days: 7},
		{name: "empty JSON", cursor: base64.RawURLEncoding.EncodeToString([]byte("{}")), days: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after, window, err := missesCursor(tc.cursor, tc.days, now)
			if !tc.read {
				require.ErrorIs(t, err, ErrInvalidMissesDays)
				assert.Contains(t, err.Error(), "start again without it", "the remedy is said")
				assert.Nil(t, after)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, store.QueryMissCursor{Empty: true, Times: 3}, *after)
			assert.True(t, window.of(tc.days))
			assert.Equal(t, tc.days, int(window.Until.Sub(window.From)/day))
		})
	}

	after, window, err := missesCursor("", 7, now)
	require.NoError(t, err)
	assert.Nil(t, after, "no cursor is the first page")
	assert.Equal(t, missWindow{}, window)
}

// TestMissEndIsTheReadsInstantRoundedUp: the window's end is the read's instant rounded up to the log's
// millisecond — every search logged before the read is inside the window.
func TestMissEndIsTheReadsInstantRoundedUp(t *testing.T) {
	millisecond := time.Millisecond
	for _, tc := range []struct {
		now, end time.Time
	}{
		{now: time.Date(2026, 12, 12, 21, 0, 0, 0, time.UTC), end: time.Date(2026, 12, 12, 21, 0, 0, 0, time.UTC)},
		{now: time.Date(2026, 12, 12, 21, 0, 0, 1, time.UTC), end: time.Date(2026, 12, 12, 21, 0, 0, 0, time.UTC).Add(millisecond)},
		{now: time.Date(2026, 12, 12, 21, 0, 0, 999999999, time.UTC), end: time.Date(2026, 12, 12, 21, 0, 1, 0, time.UTC)},
	} {
		assert.Equal(t, tc.end, missEnd(tc.now.In(time.FixedZone("ahead", 3600))), tc.now)
	}
	end := missEnd(time.Date(2026, 12, 12, 21, 0, 0, 999500000, time.UTC))
	assert.Zero(t, end.Nanosecond()%int(millisecond), "an instant on the log's millisecond")
}

// TestAttemptsOf: the counts by attempt with their shares — at three decimals, and zero over a denominator of
// zero — and the signal named as what weak is. The counts come from the store: here a sequence of one key is
// what the store answers for it.
func TestAttemptsOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   store.QueryAttempts
		want QueryAttempts
	}{
		{name: "empty, then hits: one empty ask, one recovery", in: store.QueryAttempts{Searches: 2, Empty: 1, Recovered: 1},
			want: QueryAttempts{Searches: 2, Empty: 1, EmptyRate: 0.5, Recovered: 1, WeakBy: weakBySignal}},
		{name: "hits, then empty: the same empty ask, no recovery", in: store.QueryAttempts{Searches: 2, Empty: 1},
			want: QueryAttempts{Searches: 2, Empty: 1, EmptyRate: 0.5, WeakBy: weakBySignal}},
		{name: "empty twice", in: store.QueryAttempts{Searches: 2, Empty: 2},
			want: QueryAttempts{Searches: 2, Empty: 2, EmptyRate: 1, WeakBy: weakBySignal}},
		{name: "hits twice", in: store.QueryAttempts{Searches: 2}, want: QueryAttempts{Searches: 2, WeakBy: weakBySignal}},
		{name: "a weak ask: the share is rounded to three decimals", in: store.QueryAttempts{Searches: 6, Empty: 5, Weak: 1},
			want: QueryAttempts{Searches: 6, Empty: 5, Weak: 1, EmptyRate: 0.833, WeakRate: 0.167, WeakBy: weakBySignal}},
		{name: "an empty window: every count and every share zero", in: store.QueryAttempts{}, want: QueryAttempts{WeakBy: weakBySignal}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, attemptsOf(tc.in))
		})
	}
	assert.Zero(t, shareOf(3, 0), "no denominator is no share, never a division")
	assert.Equal(t, 0.333, shareOf(1, 3))
}

// theReviewsOwn is the cursor the review of the route made by hand: a window that begins in 2000 and has no
// end, with a row no line stands after.
const theReviewsOwn = "eyJkYXlzIjo3LCJmcm9tIjoiMjAwMC0wMS0wMVQwMDowMDowMFoiLCJhZnRlciI6eyJlbXB0eSI6dHJ1ZSwidGltZXMiOjIxNDc0ODM2NDd9fQ"

package service

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/store"
)

// feedBase is the first stamp of the made-up logs: a row's stamp is its number of milliseconds after it.
var feedBase = time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

// feedRowOf is a row of a made-up log: the number, stamped at its own count of milliseconds — or at
// that less the offset given, for a log far behind the others.
func feedRowOf(bundle string, n int64, behind time.Duration) store.Change {
	return store.Change{Cursor: n, At: feedBase.Add(time.Duration(n)*time.Millisecond - behind), Bundle: bundle, Kind: "concept.put"}
}

// feedLogs are made-up logs by name: each its rows, in the order of their numbers.
type feedLogs map[string][]store.Change

// feedStep is one page of the logs from a position, as the feed reads them: every log not left out
// answers limit+1 rows after its entry; the union is cut once, the entries move. It answers the rows
// shown, whether more follows and the position after the page.
func feedStep(logs feedLogs, p FeedPosition, limit int, leftOut ...string) ([]store.Change, bool, FeedPosition) {
	var lists []feedList
	for _, log := range slices.Sorted(maps.Keys(logs)) {
		if slices.Contains(leftOut, log) {
			continue
		}
		var rows []store.Change
		for i := range logs[log] {
			if c := logs[log][i]; c.Cursor > p.after(log) && len(rows) < limit+1 {
				rows = append(rows, c)
			}
		}
		lists = append(lists, feedList{log: log, rows: rows})
	}
	shown, hasMore := feedChange.cut(lists, limit)
	feedChange.advance(&p, lists, shown)
	return feedRowsOf(lists, shown), hasMore || len(leftOut) > 0, p
}

// feedEvery is what paging the logs from a position shows, and whether their end was reached: a page that
// moved nothing ends the walk — the end, or a log left out that keeps the page from being the last.
func feedEvery(logs feedLogs, p FeedPosition, limit int) ([]store.Change, bool) {
	var seen []store.Change
	for range 1000 {
		rows, hasMore, next := feedStep(logs, p, limit)
		if len(rows) == 0 {
			return seen, !hasMore
		}
		seen = append(seen, rows...)
		p = next
		if !hasMore {
			return seen, true
		}
	}
	return seen, false
}

// feedSorted is the union of the logs as the feed orders it: by the stamp, ties by the log and the number.
func feedSorted(logs feedLogs) []store.Change {
	var all []store.Change
	for _, log := range slices.Sorted(maps.Keys(logs)) {
		for i := range logs[log] {
			c := logs[log][i]
			c.Log = log // a row as the feed answers it over several logs: with its log
			all = append(all, c)
		}
	}
	slices.SortStableFunc(all, func(a, b store.Change) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return cmp.Or(strings.Compare(a.Bundle, b.Bundle), cmp.Compare(a.Cursor, b.Cursor))
	})
	return all
}

// threeLogs is three made-up logs over one range of stamps, their rows interleaved.
func threeLogs() feedLogs {
	return feedLogs{
		"":      {feedRowOf("home", 410, 0), feedRowOf("home", 414, 0), feedRowOf("home", 419, 0)},
		"b_one": {feedRowOf("one", 57, 0), feedRowOf("one", 411, 0), feedRowOf("one", 415, 0), feedRowOf("one", 420, 0)},
		"b_two": {feedRowOf("two", 412, 0), feedRowOf("two", 413, 0), feedRowOf("two", 416, 0), feedRowOf("two", 418, 0), feedRowOf("two", 421, 0)},
	}
}

func TestFeedPagesLoseAndRepeatNothing(t *testing.T) {
	at := feedBase.Add(time.Minute)
	ties := feedLogs{
		"":      {{Cursor: 1, At: at, Bundle: "home"}, {Cursor: 2, At: at, Bundle: "home"}, {Cursor: 3, At: at, Bundle: "home"}},
		"b_one": {{Cursor: 1, At: at, Bundle: "one"}, {Cursor: 2, At: at, Bundle: "one"}, {Cursor: 3, At: at, Bundle: "one"}},
		"b_two": {{Cursor: 1, At: at, Bundle: "two"}, {Cursor: 2, At: at, Bundle: "two"}, {Cursor: 3, At: at, Bundle: "two"}},
	}
	for _, rows := range ties {
		for i := range rows {
			rows[i].Kind = "concept.put"
		}
	}
	cases := []struct {
		name  string
		logs  feedLogs
		limit int
	}{
		{"three logs, a page of two", threeLogs(), 2},
		{"three logs, a page of five", threeLogs(), 5},
		{"three logs, a page of a hundred", threeLogs(), 100},
		{"a log far behind the others", feedLogs{
			"":      {feedRowOf("home", 900, 0), feedRowOf("home", 901, 0)},
			"b_old": {feedRowOf("old", 3, time.Hour), feedRowOf("old", 4, time.Hour), feedRowOf("old", 5, time.Hour), feedRowOf("old", 6, time.Hour)},
			"b_new": {feedRowOf("new", 700, 0), feedRowOf("new", 701, 0)},
		}, 3},
		{"ties of one stamp: by the log and the number", ties, 4},
		{"one log alone", feedLogs{"b_one": {feedRowOf("one", 7, 0)}}, 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seen, ended := feedEvery(tc.logs, FeedPosition{}, tc.limit)
			require.True(t, ended, "the logs are paged to their end")
			assert.Equal(t, feedSorted(tc.logs), seen)
		})
	}
	seen, ended := feedEvery(feedLogs{"": nil, "b_one": nil}, FeedPosition{}, 10)
	require.True(t, ended)
	assert.Empty(t, seen)
}

func TestFeedPageSaysMoreFollows(t *testing.T) {
	rows, hasMore, next := feedStep(threeLogs(), FeedPosition{}, 4)
	require.Len(t, rows, 4)
	assert.True(t, hasMore)
	assert.Equal(t, int64(410), next.after(""), "the home's entry: its last row shown")
	assert.Equal(t, int64(411), next.after("b_one"))
	assert.Equal(t, int64(412), next.after("b_two"))

	// A log whose rows were all cut keeps its entry: they are read again on the next page.
	rows, hasMore, next = feedStep(threeLogs(), FeedPosition{}, 2)
	require.Len(t, rows, 2)
	assert.True(t, hasMore)
	assert.Equal(t, int64(410), next.after(""))
	assert.Equal(t, int64(57), next.after("b_one"))
	assert.Equal(t, int64(0), next.after("b_two"))

	rows, hasMore, _ = feedStep(feedLogs{"": {feedRowOf("home", 1, 0)}}, FeedPosition{}, 4)
	require.Len(t, rows, 1)
	assert.False(t, hasMore)
}

func TestFeedLogUnknownToThePosition(t *testing.T) {
	logs := threeLogs()
	home := FeedPosition{}
	home.set("", 414) // the position was cut before the base's log was known
	seen, ended := feedEvery(logs, home, 3)
	require.True(t, ended)
	// The home resumes after its entry; the other logs are read from their beginnings.
	var want []store.Change
	for _, c := range feedSorted(logs) {
		if c.Bundle != "home" || c.Cursor > 414 {
			want = append(want, c)
		}
	}
	assert.Equal(t, want, seen)
}

func TestFeedLeftOutLogKeepsItsEntryAndMoreFollows(t *testing.T) {
	logs := threeLogs()
	start := FeedPosition{}
	start.set("b_one", 57)
	rows, hasMore, next := feedStep(logs, start, 100, "b_one")
	assert.Equal(t, feedSorted(feedLogs{"": logs[""], "b_two": logs["b_two"]}), rows, "the page shows the logs it could open")
	assert.True(t, hasMore, "a log left out makes more follow")
	assert.Equal(t, int64(57), next.after("b_one"), "its entry stands: the client meets the log again")

	// The logs it could open are at their end, and the page is still not the last: the log left out waits.
	rows, hasMore, after := feedStep(logs, next, 100, "b_one")
	assert.Empty(t, rows)
	assert.True(t, hasMore)
	assert.Equal(t, next, after)

	// The log opens again: its rows past the entry it kept are shown, and the end is reached.
	seen, ended := feedEvery(logs, after, 100)
	require.True(t, ended)
	require.Len(t, seen, 3)
	for _, c := range seen {
		assert.Equal(t, "one", c.Bundle)
		assert.Greater(t, c.Cursor, int64(57))
	}
}

func TestOpenFeedRefusesABareInteger(t *testing.T) {
	five, zero, minus := int64(5), int64(0), int64(-1)
	pos := FeedPosition{}
	pos.set("", 410)
	pos.set("b_ops_9f1c2e3", 57)
	encoded, err := pos.encode()
	require.NoError(t, err)

	cases := []struct {
		name   string
		since  *int64
		cursor string
		want   error         // nil: opened
		at     *FeedPosition // nil: the baseline
	}{
		{"a bare number names no log", &five, "", ErrFeedBareSince, nil},
		{"a negative number names no log", &minus, "", ErrFeedBareSince, nil},
		{"since beside cursor", &five, encoded, ErrFeedTwoCursors, nil},
		{"a cursor that does not decode", nil, "bm90LWEtcG9zaXRpb24=", ErrBadFeedCursor, nil},
		{"a cursor of another listing", nil, feedCursorText(`{"l":"list","p":[["",410]]}`), ErrBadFeedCursor, nil},
		{"a cursor past its bound", nil, string(make([]byte, MaxFeedCursorBytes+1)), ErrBadFeedCursor, nil},
		{"0 is the beginning of every log", &zero, "", nil, &FeedPosition{}},
		{"a position", nil, encoded, nil, &pos},
		{"neither: the baseline at every head", nil, "", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := openFeed(tc.since, tc.cursor)
			require.ErrorIs(t, err, tc.want)
			if tc.at == nil {
				assert.Nil(t, p)
				return
			}
			require.NotNil(t, p)
			assert.Equal(t, *tc.at, *p)
		})
	}
}

// feedCursorText is a JSON document as the cursors travel.
func feedCursorText(doc string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(doc))
}

func TestFeedPositionTravels(t *testing.T) {
	var pos FeedPosition
	pos.set("b_ops_9f1c2e3", 57)
	pos.set("", 410)
	encoded, err := pos.encode()
	require.NoError(t, err)
	// The listing, and the entries by name — the home first.
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	require.NoError(t, err)
	assert.JSONEq(t, `{"l":"feed","p":[["",410],["b_ops_9f1c2e3",57]]}`, string(raw))

	back, err := decodeFeedPosition(encoded)
	require.NoError(t, err)
	assert.Equal(t, pos, back)
	assert.Equal(t, int64(410), back.after(""))
	assert.Equal(t, int64(0), back.after("b_never_seen"))
	empty := FeedPosition{}
	assert.True(t, empty.isZero())
	assert.False(t, back.isZero())

	for name, text := range map[string]string{
		"not base64url":          "not a cursor",
		"not an object":          feedCursorText(`[1,2]`),
		"a negative number":      feedCursorText(`{"l":"feed","p":[["",-1]]}`),
		"a pair of one":          feedCursorText(`{"l":"feed","p":[[""]]}`),
		"a fraction":             feedCursorText(`{"l":"feed","p":[["",1.5]]}`),
		"a log that is a number": feedCursorText(`{"l":"feed","p":[[7,1]]}`),
		"the listing missing":    feedCursorText(`{"p":[["",410]]}`),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decodeFeedPosition(text)
			require.ErrorIs(t, err, ErrBadFeedCursor)
		})
	}
	// A name twice: the last entry stands.
	twice, err := decodeFeedPosition(feedCursorText(`{"l":"feed","p":[["",410],["",57]]}`))
	require.NoError(t, err)
	assert.Equal(t, int64(57), twice.after(""))
}

func TestChangePageWritesOneLogAsItAlwaysDid(t *testing.T) {
	raw, err := json.Marshal(&ChangePage{Changes: []Change{}, Next: 410})
	require.NoError(t, err)
	assert.Equal(t, `{"changes":[],"next":410,"has_more":false}`, string(raw))

	raw, err = json.Marshal(&ChangePage{Changes: []Change{}, Next: 0, HasMore: true})
	require.NoError(t, err)
	assert.Equal(t, `{"changes":[],"next":0,"has_more":true}`, string(raw), "a head of 0 is written")

	// Over several logs the position leaves in next_cursor, and next — the number of no one log — is not written.
	pos := FeedPosition{}
	pos.set("", 410)
	page, err := feedCursorOf(&ChangePage{Changes: []Change{{Cursor: 57, Bundle: "one"}}, HasMore: true}, pos)
	require.NoError(t, err)
	raw, err = json.Marshal(page)
	require.NoError(t, err)
	assert.Regexp(t, `^\{"changes":\[\{"cursor":57,.*\}],"next_cursor":"[A-Za-z0-9_-]+","has_more":true\}$`, string(raw))
	assert.NotContains(t, string(raw), `"next":`)
}

// The encoder and the decoder share one bound: a position of so many logs that its cursor would stand past
// MaxFeedCursorBytes is refused by the encoder, naming the bound and the count of the logs — never answered for
// the decoder to refuse on the next call.
func TestAPositionPastTheCursorBoundIsRefusedByTheEncoder(t *testing.T) {
	p := FeedPosition{}
	for i := range 150 {
		p.set(strings.Repeat("d", 31)+strconv.Itoa(i), int64(1000+i))
	}
	cursor, err := p.encode()
	require.ErrorIs(t, err, ErrFeedCursorBound)
	assert.ErrorIs(t, err, ErrFeedRefusal, "a usage error on every door")
	assert.Empty(t, cursor)
	assert.ErrorContains(t, err, strconv.Itoa(MaxFeedCursorBytes)+" bytes")
	assert.ErrorContains(t, err, "150 logs")

	// Under the bound the cursor travels both ways.
	p = FeedPosition{}
	for i := range 100 {
		p.set("db"+strconv.Itoa(i), int64(i))
	}
	cursor, err = p.encode()
	require.NoError(t, err)
	assert.LessOrEqual(t, len(cursor), MaxFeedCursorBytes)
	back, err := decodeFeedPosition(cursor)
	require.NoError(t, err)
	assert.Equal(t, p.places, back.places)
}

// A clock that steps back: in one log a later row is stamped before an earlier one. The page is cut by the stamps
// across the logs, but a row enters it only once every row of its log before it was shown: a page of one row shows
// the first of the log, the next page the other, and none is missed or read twice.
func TestAStepBackOfTheClockLosesNoRow(t *testing.T) {
	const ms = time.Millisecond
	// By the stamp: home/2, one/1, home/3, home/1, home/4, two/1, home/5 — the home's rows by their numbers: 1..5.
	logs := feedLogs{
		"":      {feedRowOf("home", 1, 0), feedRowOf("home", 2, 4*ms), feedRowOf("home", 3, ms), feedRowOf("home", 4, 0), feedRowOf("home", 5, 4*ms)},
		"b_one": {feedRowOf("one", 1, 2*ms)},
		"b_two": {feedRowOf("two", 1, 0)},
	}
	places := func(rows []store.Change) []string {
		out := make([]string, 0, len(rows))
		for _, c := range rows {
			out = append(out, c.Bundle+"/"+strconv.FormatInt(c.Cursor, 10))
		}
		return out
	}
	every := []string{"home/1", "home/2", "home/3", "home/4", "home/5", "one/1", "two/1"}
	for _, limit := range []int{1, 2, 3, 4, 7, 100} {
		t.Run("a page of "+strconv.Itoa(limit), func(t *testing.T) {
			seen, ended := feedEvery(logs, FeedPosition{}, limit)
			require.True(t, ended, "the logs are paged to their end")
			assert.ElementsMatch(t, every, places(seen), "every row once")
		})
	}
	seen, _ := feedEvery(logs, FeedPosition{}, 1)
	assert.Equal(t, []string{"one/1", "home/1", "home/2", "two/1", "home/3", "home/4", "home/5"}, places(seen))
}

// A door that cuts a page by its byte budget asks where the feed stands after a longer prefix and then after a
// shorter one: the search for the longest prefix that fits, and once more for the one kept. CursorAfter moves a
// copy of the page's position. The entries move in place: over the page's own, a log whose rows all stand past
// the shorter prefix would keep the longer's entry in the shorter's cursor, and the rows between would be skipped.
func TestCursorAfterMovesACopyOfThePagesPosition(t *testing.T) {
	// By the stamp: one/58, one/59, home/411, home/414, two/415, two/416 — the third log's rows are the last two.
	logs := feedLogs{
		"":      {feedRowOf("home", 411, 0), feedRowOf("home", 414, 0)},
		"b_one": {feedRowOf("one", 58, 0), feedRowOf("one", 59, 0)},
		"b_two": {feedRowOf("two", 415, 0), feedRowOf("two", 416, 0)},
	}
	from := FeedPosition{}
	from.set("", 410)
	from.set("b_one", 57)
	from.set("b_two", 414)
	opened := slices.Clone(from.places)
	lists := make([]feedList, 0, len(logs))
	for _, log := range slices.Sorted(maps.Keys(logs)) {
		var rows []store.Change
		for _, c := range logs[log] {
			if c.Cursor > from.after(log) {
				rows = append(rows, c)
			}
		}
		lists = append(lists, feedList{log: log, rows: rows})
	}
	shown, hasMore := feedChange.cut(lists, 6)
	require.False(t, hasMore)
	page := &ChangePage{Changes: feedRowsOf(lists, shown), NextCursor: "a position", from: from, logs: lists, shown: shown}
	// The entries after the first rows: a log's last row among them, or its opening entry when it has none there.
	want := map[int][3]int64{
		0: {410, 57, 414}, 1: {410, 58, 414}, 2: {410, 59, 414}, 3: {411, 59, 414},
		4: {414, 59, 414}, 5: {414, 59, 415}, 6: {414, 59, 416},
	}
	for _, order := range [][]int{{6, 5, 4, 3, 2, 1, 0}, {0, 1, 2, 3, 4, 5, 6}, {6, 0, 5, 3}} {
		for _, n := range order {
			after, err := page.CursorAfter(n)
			require.NoError(t, err)
			p, err := decodeFeedPosition(after)
			require.NoError(t, err)
			assert.Equal(t, want[n], [3]int64{p.after(""), p.after("b_one"), p.after("b_two")}, "%d rows: the home, one, two", n)
			rest, ended := feedEvery(logs, p, 6)
			require.True(t, ended, "%d rows: the end is reached from the position", n)
			if n == len(page.Changes) {
				assert.Empty(t, rest, "%d rows: nothing follows", n)
			} else {
				assert.Equal(t, page.Changes[n:], rest, "%d rows: the rest follows once from the position", n)
			}
		}
	}
	assert.Equal(t, opened, page.from.places, "the page's own position stays where it opened")
}

func TestOneLogSinceReadsACursorAsTheLogsNumber(t *testing.T) {
	five := int64(5)
	pos := FeedPosition{}
	pos.set("", 410)
	pos.set("b_ops_9f1c2e3", 57)
	encoded, err := pos.encode()
	require.NoError(t, err)

	since, err := oneLogSince(&five, "")
	require.NoError(t, err)
	require.NotNil(t, since)
	assert.Equal(t, int64(5), *since, "a number is the log's")

	since, err = oneLogSince(nil, encoded)
	require.NoError(t, err)
	require.NotNil(t, since)
	assert.Equal(t, int64(410), *since, "the home's entry; the other logs' are not this log's")

	since, err = oneLogSince(nil, "")
	require.NoError(t, err)
	assert.Nil(t, since)

	_, err = oneLogSince(&five, encoded)
	require.ErrorIs(t, err, ErrFeedTwoCursors)
	_, err = oneLogSince(nil, "bm90LWEtcG9zaXRpb24")
	require.ErrorIs(t, err, ErrBadFeedCursor)
}

// A page over several logs carries each row's log — the database's name — beside its number, which is its own
// log's: two logs number a row alike and are told apart. The home's row carries none, as a row over one log
// does, and over one log nothing is written: a row's bytes are as they always were.
func TestARowOfAFeedOverSeveralLogsCarriesItsLog(t *testing.T) {
	logs := feedLogs{"": {feedRowOf("home", 57, 0)}, "b_ops": {feedRowOf("ops", 57, 0)}}
	rows, hasMore, _ := feedStep(logs, FeedPosition{}, 3)
	require.False(t, hasMore)
	require.Len(t, rows, 2) // a tie of stamps: by the log's name, the home's first
	assert.Empty(t, rows[0].Log)
	assert.Equal(t, "b_ops", rows[1].Log)

	raw, err := json.Marshal(&ChangePage{Changes: rows, NextCursor: "c"})
	require.NoError(t, err)
	assert.Equal(t, `{"changes":[{"cursor":57,"at":"2026-12-13T05:00:00.057Z","kind":"concept.put","bundle":"home"},`+
		`{"cursor":57,"at":"2026-12-13T05:00:00.057Z","kind":"concept.put","bundle":"ops","log":"b_ops"}],"next_cursor":"c","has_more":false}`, string(raw))

	one, err := json.Marshal(feedRowOf("home", 57, 0))
	require.NoError(t, err)
	assert.Equal(t, `{"cursor":57,"at":"2026-12-13T05:00:00.057Z","kind":"concept.put","bundle":"home"}`, string(one))
}

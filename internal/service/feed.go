package service

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

const (
	// MaxFeedCursorBytes bounds the text of a position over several logs: 8 KiB, about a hundred logs.
	MaxFeedCursorBytes = 8 * 1024
	// feedListing names the feed's position among the listings' cursors, in the house style of the MCP
	// doors' cursors.
	feedListing = "feed"
)

var (
	// ErrBadFeedCursor: the cursor is not a position this server issued — it does not decode, is of another
	// listing or stands past its bound.
	ErrBadFeedCursor = errors.New("capsa: the cursor is not one this server issued")
	// ErrFeedTwoCursors: since and cursor are both given — one opens the feed.
	ErrFeedTwoCursors = errors.New("capsa: since and cursor are both given: one opens the feed")
	// ErrFeedBareSince: over several logs a number other than 0 says not which log it is of.
	ErrFeedBareSince = errors.New("capsa: over several logs since is 0 or absent — the page's own position leaves in cursor")
)

// feedPlace is one log's entry in a position over several logs: the log, named by its database — "" the
// home —, and the number after the last row of it a page showed. It is written a pair, the name and the number.
type feedPlace struct {
	Log   string
	After int64
}

func (p feedPlace) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]any{p.Log, p.After})
}

func (p *feedPlace) UnmarshalJSON(raw []byte) error {
	var pair []json.RawMessage
	if err := json.Unmarshal(raw, &pair); err != nil || len(pair) != 2 {
		return ErrBadFeedCursor
	}
	var place feedPlace
	if err := json.Unmarshal(pair[0], &place.Log); err != nil {
		return ErrBadFeedCursor
	}
	if err := json.Unmarshal(pair[1], &place.After); err != nil || place.After < 0 {
		return ErrBadFeedCursor
	}
	*p = place
	return nil
}

// feedCursorJSON is a position as it travels: the listing and its entries, a pair a log.
type feedCursorJSON struct {
	Listing string      `json:"l"`
	Places  []feedPlace `json:"p"`
}

// FeedPosition is where a page over several logs stopped: a number a log — the number after the last row of
// that log the page showed —, a log named by its database, "" the home. It is not signed and grants nothing:
// every read applies the token's restriction. A log it does not know — a base made, moved or granted after
// the page — is read from its beginning, so no row of it is missed.
type FeedPosition struct {
	places []feedPlace // by the log's name, ascending: one encoding for one position
}

func (p FeedPosition) search(log string) (int, bool) {
	return slices.BinarySearchFunc(p.places, log, func(a feedPlace, log string) int { return strings.Compare(a.Log, log) })
}

// after is the number a log's page is read after: 0 for a log the position does not know.
func (p FeedPosition) after(log string) int64 {
	if i, found := p.search(log); found {
		return p.places[i].After
	}
	return 0
}

// set moves a log's entry to a number, or makes its entry.
func (p *FeedPosition) set(log string, after int64) {
	if i, found := p.search(log); found {
		p.places[i].After = after
		return
	}
	i, _ := p.search(log)
	p.places = slices.Insert(p.places, i, feedPlace{Log: log, After: after})
}

// isZero says whether the position is the beginning of every log: no entry.
func (p FeedPosition) isZero() bool {
	return len(p.places) == 0
}

// encode is the position as a cursor: the base64url of a JSON object, not signed.
func (p FeedPosition) encode() (string, error) {
	raw, err := json.Marshal(feedCursorJSON{Listing: feedListing, Places: p.places})
	if err != nil {
		return "", errors.ErrUnsupported
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// decodeFeedPosition reads a cursor the feed issued: one that does not decode, is of another listing or
// stands past its bound is ErrBadFeedCursor, never read as a position.
func decodeFeedPosition(s string) (FeedPosition, error) {
	if len(s) > MaxFeedCursorBytes {
		return FeedPosition{}, ErrBadFeedCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return FeedPosition{}, ErrBadFeedCursor
	}
	var c feedCursorJSON
	if err := json.Unmarshal(bytes.TrimSpace(raw), &c); err != nil || c.Listing != feedListing {
		return FeedPosition{}, ErrBadFeedCursor
	}
	p := FeedPosition{}
	for _, place := range c.Places {
		p.set(place.Log, place.After)
	}
	return p, nil
}

// openFeed is where a page over several logs starts: the position a cursor names, the beginning of every log
// for 0, and nil — the baseline at every head — for neither. A number other than 0 names no log, and since
// beside cursor is two openings: both are refused, as a cursor that does not decode is.
func openFeed(since *int64, cursor string) (*FeedPosition, error) {
	switch {
	case since != nil && cursor != "":
		return nil, ErrFeedTwoCursors
	case cursor != "":
		p, err := decodeFeedPosition(cursor)
		if err != nil {
			return nil, err
		}
		return &p, nil
	case since != nil && *since != 0:
		return nil, ErrFeedBareSince
	case since != nil:
		p := FeedPosition{} // 0: the beginning of every log
		return &p, nil
	default:
		return nil, nil
	}
}

// feedList is one log's page over several logs: the rows the log answered — limit+1 at most, oldest first
// by its numbers —, the log, named by its database, and the head of the log.
type feedList struct {
	log  string
	rows []store.Change
	head int64
}

// feedRow is a row of one log's page at its place in the union.
type feedRow struct {
	list, row int
}

// cutFeed merges the logs' pages — by the stamp, ties by the log's name and the row's number — and cuts the
// union once to limit. More follows when the union stands over limit. In one log the stamps follow the numbers,
// so the union's order keeps every log's rows in the order of its page.
func cutFeed(lists []feedList, limit int) (shown []feedRow, hasMore bool) {
	union := make([]feedRow, 0, len(lists)*(limit+1))
	for i := range lists {
		for j := range lists[i].rows {
			union = append(union, feedRow{list: i, row: j})
		}
	}
	slices.SortStableFunc(union, func(a, b feedRow) int {
		x, y := lists[a.list].rows[a.row], lists[b.list].rows[b.row]
		if c := x.At.Compare(y.At); c != 0 {
			return c
		}
		if c := strings.Compare(lists[a.list].log, lists[b.list].log); c != 0 {
			return c
		}
		return cmp.Compare(x.Cursor, y.Cursor)
	})
	if len(union) > limit {
		return union[:limit], true
	}
	return union, false
}

// advanceFeed moves each log's entry to the number of its last row shown, and so past every row of it shown:
// no row stands between two pages, and none is read twice. A log whose rows were all cut keeps its entry —
// they are read again on the next page —, and a log that answered no rows keeps it too.
func advanceFeed(p *FeedPosition, lists []feedList, shown []feedRow) {
	last := make([]int, len(lists))
	for i := range last {
		last[i] = -1
	}
	for _, r := range shown {
		if r.row == last[r.list]+1 {
			last[r.list] = r.row
		}
	}
	for i := range lists {
		if last[i] >= 0 {
			p.set(lists[i].log, lists[i].rows[last[i]].Cursor)
		}
	}
}

// feedRowsOf answers the changes of the union, in its order.
func feedRowsOf(lists []feedList, union []feedRow) []store.Change {
	rows := make([]store.Change, 0, len(union))
	for _, r := range union {
		rows = append(rows, lists[r.list].rows[r.row])
	}
	return rows
}

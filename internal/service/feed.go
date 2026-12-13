package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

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
	// ErrFeedRefusal is the feed's refusal of the way a page was opened — a cursor, a number or a time that
	// opens none: a usage error on every door, 400 on the API. Each refusal wraps it with its own words.
	ErrFeedRefusal = errors.New("capsa: the feed cannot be opened so")
	// ErrBadFeedCursor: the cursor is not a position this server issued — it does not decode, is of another
	// listing or stands past its bound.
	ErrBadFeedCursor = fmt.Errorf("%w: the cursor is not one this server issued", ErrFeedRefusal)
	// ErrFeedTwoCursors: since and cursor are both given — one opens the feed.
	ErrFeedTwoCursors = fmt.Errorf("%w: since and cursor are both given — one opens the feed", ErrFeedRefusal)
	// ErrFeedBareSince: over several logs a number other than 0 says not which log it is of.
	ErrFeedBareSince = fmt.Errorf("%w: over several logs since is 0 or absent — the page's own position leaves in cursor", ErrFeedRefusal)
	// ErrFeedCursorBound: a position over several logs stands past MaxFeedCursorBytes — a cursor the decoder
	// would refuse is never answered.
	ErrFeedCursorBound = fmt.Errorf("%w: the position is past the bound of its cursor", ErrFeedRefusal)
)

// feedPlace is one log's entry in a position over several logs: the log, named by its database — "" the
// home —, and the number after the last row of it a page showed. It is written a pair, the name and the number.
type feedPlace struct {
	Log   string
	After int64
}

func (p feedPlace) MarshalJSON() ([]byte, error) {
	raw, err := json.Marshal([2]any{p.Log, p.After})
	if err != nil {
		return nil, fmt.Errorf("a position's entry: %w", err)
	}
	return raw, nil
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

func (p *FeedPosition) search(log string) (int, bool) {
	return slices.BinarySearchFunc(p.places, log, func(a feedPlace, log string) int { return strings.Compare(a.Log, log) })
}

// after is the number a log's page is read after: 0 for a log the position does not know.
func (p *FeedPosition) after(log string) int64 {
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
func (p *FeedPosition) isZero() bool {
	return len(p.places) == 0
}

// encode is the position as a cursor: the base64url of a JSON object, not signed. One constant bounds both
// ways: a position whose cursor stands past MaxFeedCursorBytes is refused here, by the count of its logs —
// never answered for the decoder to refuse.
func (p *FeedPosition) encode() (string, error) {
	raw, err := json.Marshal(feedCursorJSON{Listing: feedListing, Places: p.places})
	if err != nil {
		return "", errors.ErrUnsupported
	}
	cursor := base64.RawURLEncoding.EncodeToString(raw)
	if len(cursor) > MaxFeedCursorBytes {
		return "", fmt.Errorf("%w of %d bytes: %d logs stand in it; name a bundle — one log's page goes by a number", ErrFeedCursorBound, MaxFeedCursorBytes, len(p.places))
	}
	return cursor, nil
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

// logRows is one log's page over several logs — the feed's changes or the audit log's rows —: the rows the log
// answered, limit+1 at most, by its numbers, and the log, named by its database. The merge reads a row through
// a feedOf, by its number and its stamp alone: the administrator's log is one more reader of the machinery.
type logRows[R any] struct {
	log  string
	rows []R
}

// feedList is one log's page of the feed's changes over several logs.
type feedList = logRows[store.Change]

// feedOf is how the merge reads a row of a log's page: its number in its log and its stamp.
type feedOf[R any] struct {
	num func(R) int64
	at  func(R) time.Time
}

// feedChange reads the feed's changes; feedAudit reads the audit log's rows — the same machinery under each.
var (
	feedChange = feedOf[store.Change]{
		num: func(r store.Change) int64 { return r.Cursor },
		at:  func(r store.Change) time.Time { return r.At },
	}
	feedAudit = feedOf[store.AuditEntry]{
		num: func(r store.AuditEntry) int64 { return r.ID },
		at:  func(r store.AuditEntry) time.Time { return r.CreatedAt },
	}
)

// feedRow is a row of one log's page at its place in the union.
type feedRow struct {
	list, row int
}

// feedOrder places two rows of the logs' pages against each other.
type feedOrder[R any] func(lists []logRows[R], a, b feedRow) int

// oldestFirst is the feed's order: by the stamp, ties by the log's name and the row's number. The stamps of
// one log follow its numbers while the clock stands still; cut keeps a log's rows in the order of its page
// when they do not.
func (f feedOf[R]) oldestFirst(lists []logRows[R], a, b feedRow) int {
	x, y := lists[a.list].rows[a.row], lists[b.list].rows[b.row]
	if c := f.at(x).Compare(f.at(y)); c != 0 {
		return c
	}
	if c := strings.Compare(lists[a.list].log, lists[b.list].log); c != 0 {
		return c
	}
	return cmp.Compare(f.num(x), f.num(y))
}

// newestRowFirst is the newest page's order: the newest row first, ties as the feed's.
func (f feedOf[R]) newestRowFirst(lists []logRows[R], a, b feedRow) int {
	x, y := lists[a.list].rows[a.row], lists[b.list].rows[b.row]
	if c := f.at(y).Compare(f.at(x)); c != 0 {
		return c
	}
	if c := strings.Compare(lists[a.list].log, lists[b.list].log); c != 0 {
		return c
	}
	return cmp.Compare(f.num(y), f.num(x))
}

// sortedUnion is the logs' pages as one list in an order.
func sortedUnion[R any](lists []logRows[R], order feedOrder[R]) []feedRow {
	union := make([]feedRow, 0, countRows(lists))
	for i := range lists {
		for j := range lists[i].rows {
			union = append(union, feedRow{list: i, row: j})
		}
	}
	slices.SortStableFunc(union, func(a, b feedRow) int { return order(lists, a, b) })
	return union
}

// cut is a page's candidates, the oldest first, cut once to limit. In one log only a prefix of its rows is
// shown: a row enters the page once every row of its log before it was shown — here or on an earlier page —,
// whatever the stamps say. A log's stamps can step back, and a row sorted ahead of an earlier row of its log
// waits for the page that shows that row: so the entry's move to the last row shown loses nothing. More
// follows when a row of the union was left out.
func (f feedOf[R]) cut(lists []logRows[R], limit int) ([]feedRow, bool) {
	// The capacity is a constant, never the limit asked for: the page grows to the limit by append.
	shown := make([]feedRow, 0, DefaultChangesLimit)
	next := make([]int, len(lists)) // a log's rows shown: always the first of its page
	union := sortedUnion(lists, f.oldestFirst)
	for _, r := range union {
		if r.row != next[r.list] {
			continue
		}
		if len(shown) == limit {
			break
		}
		shown = append(shown, r)
		next[r.list]++
	}
	return shown, len(shown) < len(union)
}

// countRows is the rows of the logs' pages together.
func countRows[R any](lists []logRows[R]) int {
	n := 0
	for i := range lists {
		n += len(lists[i].rows)
	}
	return n
}

// cutNewest is the newest page: the newest rows first, ties as the feed's, the first limit of the union. The
// position after it is at every head, so no row of the window is left for a later page.
func (f feedOf[R]) cutNewest(lists []logRows[R], limit int) ([]feedRow, bool) {
	union := sortedUnion(lists, f.newestRowFirst)
	if len(union) > limit {
		return union[:limit], true
	}
	return union, false
}

// advance moves each log's entry to the number of its last row shown, and so past every row of it shown:
// no row stands between two pages, and none is read twice. A log whose rows were all cut keeps its entry —
// they are read again on the next page —, and a log that answered no rows keeps it too.
func (f feedOf[R]) advance(p *FeedPosition, lists []logRows[R], shown []feedRow) {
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
			p.set(lists[i].log, f.num(lists[i].rows[last[i]]))
		}
	}
}

// feedRowsOf answers the changes of the union, in its order, each with its log — the database's name, "" the
// home's —, which tells two logs' rows of one number apart.
func feedRowsOf(lists []feedList, union []feedRow) []store.Change {
	rows := make([]store.Change, 0, len(union))
	for _, r := range union {
		row := lists[r.list].rows[r.row]
		row.Log = lists[r.list].log
		rows = append(rows, row)
	}
	return rows
}

// feedSpan is the logs of a feed that names no base, and whether they are several. With the setting off every
// base is the home's: one log. With it on, the registry is read by its databases (storesOfEveryBase) — a
// database once, with a base of the caller's in it —, and the feed is over several logs when a base of the
// caller's lives outside the home: the home's log beside every database's. Every base in the home is one log,
// the home's, read as it always was.
func (s *Service) feedSpan(ctx context.Context, tok *store.Token) (everyBase, bool, error) {
	if s.baseStores == nil {
		return everyBase{}, false, nil
	}
	dbs, err := s.storesOfEveryBase(ctx, tok)
	if err != nil {
		return everyBase{}, false, err
	}
	for i := range dbs.rows {
		if dbs.rows[i].Database != "" {
			return dbs, true, nil
		}
	}
	return everyBase{}, false, nil
}

// feedWalk asks every log of the span, the home's first. Each batch of databases is opened and held — eight
// stores at a time, as a search holds them —, read one after another once the batch stands open, and let go.
// A database that cannot be opened is left out — holdRows names the base in the log — and its name is answered
// among the left-out: the page keeps the log's entry and is never the last while it waits. Another error of a
// read ends the walk with it, as one log's does.
func (s *Service) feedWalk(ctx context.Context, dbs *everyBase, ask func(log string, st store.Store) error) ([]string, error) {
	if err := ask("", s.repo); err != nil {
		return nil, err
	}
	var rows []store.BundleDatabase
	for i := range dbs.rows {
		if dbs.rows[i].Database != "" {
			rows = append(rows, dbs.rows[i])
		}
	}
	var left []string
	for start := 0; start < len(rows); start += maxHeldStores {
		part := rows[start:min(start+maxHeldStores, len(rows))]
		batch, err := s.holdRows(ctx, part, "feed")
		if err != nil {
			return nil, err
		}
		for i := range part {
			if !slices.ContainsFunc(batch.rows, func(b store.BundleDatabase) bool { return b.Database == part[i].Database }) {
				left = append(left, part[i].Database)
			}
		}
		for i, repo := range batch.repos {
			if err := ask(batch.rows[i].Database, repo); err != nil {
				batch.release()
				return nil, err
			}
		}
		batch.release()
	}
	return left, nil
}

// feedCursorOf answers the page with its position: over several logs the page's own position leaves in
// next_cursor, and next — a number of no one log — is not written.
func feedCursorOf(page *ChangePage, pos FeedPosition) (*ChangePage, error) {
	cursor, err := pos.encode()
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}
	page.NextCursor = cursor
	return page, nil
}

// feedPageOver is a page of the feed over several logs from a position: one read a log — the statement of one
// log, limit+1 rows after the log's entry —, the lists merged and cut once, and each log's entry moved to its
// last row shown. A log the position does not know is read from its beginning. More follows when the union
// stood over limit or a log was left out.
func (s *Service) feedPageOver(ctx context.Context, dbs *everyBase, bundleIDs []string, limit int, pos FeedPosition) (*ChangePage, error) {
	var lists []feedList
	left, err := s.feedWalk(ctx, dbs, func(log string, st store.Store) error {
		rows, _, err := feedRows(ctx, st, pos.after(log), limit+1, bundleIDs, "")
		if err != nil {
			return err
		}
		lists = append(lists, feedList{log: log, rows: rows})
		return nil
	})
	if err != nil {
		return nil, err
	}
	shown, hasMore := feedChange.cut(lists, limit)
	page := &ChangePage{Changes: feedRowsOf(lists, shown), HasMore: hasMore || len(left) > 0}
	page.from, page.logs, page.shown = FeedPosition{places: slices.Clone(pos.places)}, lists, shown
	feedChange.advance(&pos, lists, shown)
	return feedCursorOf(page, pos)
}

// feedBaselineOver is the baseline at every head: a position a log at its head, the home's first. The stores
// of a batch are opened before its heads are read, so the heads follow one another within milliseconds.
func (s *Service) feedBaselineOver(ctx context.Context, dbs *everyBase) (*ChangePage, error) {
	pos := FeedPosition{}
	left, err := s.feedWalk(ctx, dbs, func(log string, st store.Store) error {
		head, err := st.AuditHead(ctx)
		if err != nil {
			return fmt.Errorf("changes: %w", err)
		}
		pos.set(log, head)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return feedCursorOf(&ChangePage{Changes: []Change{}, HasMore: len(left) > 0}, pos)
}

// feedSeekOver is the feed from a time over several logs: the seek — the row before the first at or after the
// time, or the head where no row is — in every log, then the ordinary page from those entries. The head is
// read before the seek, as one log's path reads it: a write that lands after that read stands past the head,
// and is shown — the next page's, or this page's when the seek finds it.
func (s *Service) feedSeekOver(ctx context.Context, dbs *everyBase, at time.Time, bundleIDs []string, limit int) (*ChangePage, error) {
	pos := FeedPosition{}
	_, err := s.feedWalk(ctx, dbs, func(log string, st store.Store) error {
		head, err := st.AuditHead(ctx)
		if err != nil {
			return fmt.Errorf("changes: %w", err)
		}
		seq, ok, err := st.FirstChangeSince(ctx, millisAfter(at))
		if err != nil {
			return fmt.Errorf("changes: %w", err)
		}
		if !ok {
			pos.set(log, head)
			return nil
		}
		pos.set(log, seq-1)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.feedPageOver(ctx, dbs, bundleIDs, limit, pos)
}

// feedNewestOver is the newest page over several logs: the newest rows by the stamp across the logs, newest
// first, cut once to limit, and the position at every head after it.
func (s *Service) feedNewestOver(ctx context.Context, dbs *everyBase, bundleIDs []string, limit int) (*ChangePage, error) {
	pos := FeedPosition{}
	var lists []feedList
	left, err := s.feedWalk(ctx, dbs, func(log string, st store.Store) error {
		rows, head, err := st.RecentChanges(ctx, limit+1, bundleIDs)
		if err != nil {
			return fmt.Errorf("changes: %w", err)
		}
		lists = append(lists, feedList{log: log, rows: rows})
		pos.set(log, head)
		return nil
	})
	if err != nil {
		return nil, err
	}
	shown, hasMore := feedChange.cutNewest(lists, limit)
	page := &ChangePage{Changes: feedRowsOf(lists, shown), HasMore: hasMore || len(left) > 0}
	return feedCursorOf(page, pos)
}

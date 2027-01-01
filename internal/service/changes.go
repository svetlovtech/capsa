package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

const (
	DefaultChangesLimit = 100
	MaxChangesLimit     = 1000
)

// Change is one thing that happened to the knowledge a token may see.
type Change = store.Change

// ChangePage is one page of the change feed, oldest first. next is the cursor to resume after: the
// last change's when more follow, otherwise the head of the log. HasMore says whether another page follows.
// Over several logs — no base named and a base of the token's outside the home — NextCursor carries the
// page's own position instead: a position a log, and next is not written. The document names both, neither
// required: MarshalJSON writes one form or the other, and over one log next is written at 0 too.
type ChangePage struct {
	Changes    []Change `json:"changes"`
	Next       int64    `json:"next,omitempty"`
	HasMore    bool     `json:"has_more"`
	NextCursor string   `json:"next_cursor,omitempty"`
	// Over several logs: where the page opened, its logs' pages and the rows it showed — for CursorAfter.
	from  FeedPosition
	logs  []feedList
	shown []feedRow
}

// CursorAfter answers where the feed stands after the page's first n rows: a door that cuts a page by its
// byte budget resumes there, not where the whole page ended. Over several logs it is the position moved past
// the rows kept; over one log — where the nth row's number is the cursor — it is "". The page's own position
// stays where it opened, whatever was asked before: the entries move in place, and a door asks after a longer
// prefix and then after a shorter one — a log whose rows stand past the shorter keeps its opening entry there.
func (p *ChangePage) CursorAfter(n int) (string, error) {
	if p.NextCursor == "" {
		return "", nil
	}
	pos := FeedPosition{places: slices.Clone(p.from.places)}
	feedChange.advance(&pos, p.logs, p.shown[:min(max(n, 0), len(p.shown))])
	return pos.encode()
}

type changePageJSON struct {
	Changes []Change `json:"changes"`
	Next    int64    `json:"next"`
	HasMore bool     `json:"has_more"`
}

type changePageAtJSON struct {
	Changes    []Change `json:"changes"`
	NextCursor string   `json:"next_cursor"`
	HasMore    bool     `json:"has_more"`
}

// MarshalJSON writes one log's page as it always was, and a page over several logs with its position in
// next_cursor: next is the number of no one log there, and is not written.
func (p *ChangePage) MarshalJSON() ([]byte, error) {
	var (
		raw []byte
		err error
	)
	if p.NextCursor == "" {
		raw, err = json.Marshal(changePageJSON{Changes: p.Changes, Next: p.Next, HasMore: p.HasMore})
	} else {
		raw, err = json.Marshal(changePageAtJSON{Changes: p.Changes, NextCursor: p.NextCursor, HasMore: p.HasMore})
	}
	if err != nil {
		return nil, fmt.Errorf("a page of the feed: %w", err)
	}
	return raw, nil
}

// feedLimit is the page size asked for: 0 is a page of DefaultChangesLimit, anything else is
// clamped to 1..MaxChangesLimit.
func feedLimit(limit int) int {
	if limit == 0 {
		return DefaultChangesLimit
	}
	return min(max(limit, 1), MaxChangesLimit)
}

// feedPage is a page of the feed cut from rows — one more than the limit — with its cursor: the
// last change's when more follow, otherwise the head of the log, so that a client that polls moves past them.
func feedPage(rows []Change, head int64, limit int) *ChangePage {
	page := &ChangePage{Changes: []Change{}}
	if len(rows) > limit {
		rows, page.HasMore = rows[:limit], true
	}
	page.Changes = rows
	switch {
	case page.HasMore:
		page.Next = rows[len(rows)-1].Cursor // the next page starts right after the last change shown
	case len(rows) > 0:
		page.Next = max(head, rows[len(rows)-1].Cursor)
	default:
		page.Next = head // an empty page ends at the head: a cursor past it comes back with the head
	}
	return page
}

// Changes returns what changed after the cursor since — the audit log is the feed, and every write
// that changes knowledge commits with its row. since nil is a baseline at the head: no changes, and
// Next is the head; a client that wants recent history asks for since = head − N. limit 0 is a page
// of DefaultChangesLimit, at most MaxChangesLimit.
//
// bundle, when named, narrows the feed to that bundle, which the token must be allowed to read:
// another one answers ErrNoBundle like an unknown one. Each change carries the actor — a token's name, never content.
func (s *Service) Changes(ctx context.Context, tok *store.Token, since *int64, bundle string, limit int) (*ChangePage, error) {
	return s.feedFromCursor(ctx, tok, since, bundle, "", limit)
}

// errFeedPathNeedsBundle refuses a path with no bundle: a path is of one bundle.
var errFeedPathNeedsBundle = errors.New("capsa: a path narrows the feed to one bundle; name the bundle")

// ChangesOf is Changes narrowed to one concept of the bundle named: the rows of that path alone,
// oldest first. A path the bundle does not hold is an empty page — the feed never says whether a
// concept exists — and a bundle the token may not read answers ErrNoBundle. A path that
// normalizes to nothing (`/`, `.md`) names no concept and is refused: ErrInvalidPath.
func (s *Service) ChangesOf(ctx context.Context, tok *store.Token, since *int64, bundle, conceptPath string, limit int) (*ChangePage, error) {
	if bundle == "" {
		return nil, errFeedPathNeedsBundle
	}
	path := NormalizePath(conceptPath)
	if path == "" {
		return nil, fmt.Errorf("%w: %q names no concept", ErrInvalidPath, conceptPath)
	}
	return s.feedFromCursor(ctx, tok, since, bundle, path, limit)
}

// feedFromCursor is the feed after a cursor for Changes and ChangesOf: a path named keeps one concept's rows.
func (s *Service) feedFromCursor(ctx context.Context, tok *store.Token, since *int64, bundle, path string, limit int) (*ChangePage, error) {
	limit = feedLimit(limit)
	st, bundleIDs, err := s.feedLog(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	if since == nil {
		// The baseline is taken at the head of the log the feed reads: the cursor is the log's.
		head, err := st.AuditHead(ctx)
		if err != nil {
			return nil, fmt.Errorf("changes: %w", err)
		}
		return &ChangePage{Changes: []Change{}, Next: head}, nil
	}
	rows, head, err := feedRows(ctx, st, max(*since, 0), limit+1, bundleIDs, path)
	if err != nil {
		return nil, err
	}
	return feedPage(rows, head, limit), nil
}

// feedRows reads one page of the feed after the cursor from the store that holds its log: a path named
// is one concept's rows.
func feedRows(ctx context.Context, st store.AuditLog, since int64, limit int, bundleIDs []string, path string) (rows []Change, head int64, err error) {
	if path == "" {
		rows, head, err = st.Changes(ctx, since, limit, bundleIDs)
	} else {
		rows, head, err = st.ChangesOf(ctx, since, limit, bundleIDs, path)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("changes: %w", err)
	}
	return rows, head, nil
}

// ChangesAt returns what changed from a time on — the feed as a client that kept no cursor opens
// it: the page Changes answers from the row before the first audit row at or after at. A time before
// the first row opens the beginning; a time no row is at or after answers the baseline's page.
//
// The head is read before the seek: when no row is at or after the time, the page is the empty baseline
// and its cursor is the head the seek searched to — a row that commits after that read is the next page's.
func (s *Service) changesAt(ctx context.Context, tok *store.Token, at time.Time, bundle string, limit int) (*ChangePage, error) {
	return s.feedFromTime(ctx, tok, at, bundle, "", limit)
}

// ChangesAtOf is changesAt narrowed to one concept of the bundle named, as ChangesOf narrows Changes;
// a path that normalizes to nothing is refused, as ChangesOf refuses it.
func (s *Service) ChangesAtOf(ctx context.Context, tok *store.Token, at time.Time, bundle, conceptPath string, limit int) (*ChangePage, error) {
	if bundle == "" {
		return nil, errFeedPathNeedsBundle
	}
	path := NormalizePath(conceptPath)
	if path == "" {
		return nil, fmt.Errorf("%w: %q names no concept", ErrInvalidPath, conceptPath)
	}
	return s.feedFromTime(ctx, tok, at, bundle, path, limit)
}

// feedFromTime is the feed from a time for changesAt and ChangesAtOf: a path named keeps one concept's rows.
func (s *Service) feedFromTime(ctx context.Context, tok *store.Token, at time.Time, bundle, path string, limit int) (*ChangePage, error) {
	limit = feedLimit(limit)
	st, bundleIDs, err := s.feedLog(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	head, err := st.AuditHead(ctx)
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}
	seq, ok, err := st.FirstChangeSince(ctx, millisAfter(at))
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}
	if !ok {
		return &ChangePage{Changes: []Change{}, Next: head}, nil
	}
	rows, head, err := feedRows(ctx, st, seq-1, limit+1, bundleIDs, path)
	if err != nil {
		return nil, err
	}
	return feedPage(rows, head, limit), nil
}

// millisAfter is a time on the log's clock, where a row is stamped to the millisecond: a bound
// inside a millisecond is the next one, and one exactly on a millisecond stays, for the row at it.
func millisAfter(at time.Time) time.Time {
	if ns := at.Nanosecond() % int(time.Millisecond); ns != 0 {
		return at.Add(time.Duration(int(time.Millisecond) - ns))
	}
	return at
}

// RecentChanges returns the newest changes, newest first — the console's first page. The window
// is the bundles' own: the newest rows of the bundle named, or of the token's bundles when none is
// (a bundle the token may not, or one that is not there, answers ErrNoBundle). next is the head of the log read.
func (s *Service) recentChanges(ctx context.Context, tok *store.Token, bundle string, limit int) (*ChangePage, error) {
	limit = feedLimit(limit)
	st, bundleIDs, err := s.feedLog(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	rows, head, err := st.RecentChanges(ctx, limit+1, bundleIDs)
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}
	page := &ChangePage{Changes: []Change{}, Next: head}
	if len(rows) > limit {
		rows, page.HasMore = rows[:limit], true
	}
	page.Changes = rows
	return page, nil
}

// AuditPage is one page of the audit log. Over one log — every base in the home — it is as it always was: the
// first page, the newest rows newest first with next the newest row's number; or the page after a cursor, oldest
// first, with next the cursor to resume after and HasMore saying whether another page follows. Over several logs —
// the home's log beside a database's — a page carries its own position in NextCursor instead: next is the number
// of no one log, and is not written. MarshalJSON writes each shape.
type AuditPage struct {
	Audit      []store.AuditEntry `json:"audit"`
	Next       int64              `json:"next"`
	HasMore    bool               `json:"has_more"`
	NextCursor string             `json:"next_cursor,omitempty"`
	newest     bool
}

type auditPageJSON struct {
	Audit   []store.AuditEntry `json:"audit"`
	Next    int64              `json:"next"`
	HasMore bool               `json:"has_more"`
}

// auditFirstJSON is the first page of one log: the newest rows and the cursor a poll resumes after.
type auditFirstJSON struct {
	Audit []store.AuditEntry `json:"audit"`
	Next  int64              `json:"next"`
}

type auditPageAtJSON struct {
	Audit      []store.AuditEntry `json:"audit"`
	NextCursor string             `json:"next_cursor"`
	HasMore    bool               `json:"has_more"`
}

// MarshalJSON writes one log's pages as they always were, and a page over several logs with its position in
// next_cursor.
func (p *AuditPage) MarshalJSON() ([]byte, error) {
	var (
		raw []byte
		err error
	)
	switch {
	case p.NextCursor != "":
		raw, err = json.Marshal(auditPageAtJSON{Audit: p.Audit, NextCursor: p.NextCursor, HasMore: p.HasMore})
	case p.newest:
		raw, err = json.Marshal(auditFirstJSON{Audit: p.Audit, Next: p.Next})
	default:
		raw, err = json.Marshal(auditPageJSON{Audit: p.Audit, Next: p.Next, HasMore: p.HasMore})
	}
	if err != nil {
		return nil, fmt.Errorf("a page of the audit log: %w", err)
	}
	return raw, nil
}

// AuditSince returns the audit rows after the cursor since, oldest first, from the home's log: every row with the
// detail the store wrote (never a concept's body), and no bundle filter.
func (s *Service) AuditSince(ctx context.Context, since int64, limit int) (*AuditPage, error) {
	limit = feedLimit(limit)
	since = max(since, 0)
	rows, err := s.repo.AuditAfter(ctx, since, limit+1)
	if err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	page := &AuditPage{Audit: []store.AuditEntry{}, Next: since}
	if len(rows) > limit {
		rows, page.HasMore = rows[:limit], true
	}
	page.Audit = rows
	if len(rows) > 0 {
		page.Next = rows[len(rows)-1].ID
	}
	return page, nil
}

// AuditNewest is the first page of one log: the newest rows, newest first, with next the newest row's number —
// the cursor a poll resumes after, 0 before the first row.
func (s *Service) auditNewest(ctx context.Context, limit int) (*AuditPage, error) {
	rows, err := s.RecentAudit(ctx, limit)
	if err != nil {
		return nil, err
	}
	page := &AuditPage{Audit: rows, newest: true}
	if len(rows) > 0 {
		page.Next = rows[0].ID
	}
	return page, nil
}

// AuditCursor is the administrator's log as the route takes it — one more reader of the feed's machinery, over
// the logs of the whole installation: the home's and every database of the registry, under the one position.
// Over one log — every base in the home — a cursor is read as the log's number, the page is AuditSince's and the
// first page is auditNewest's: integers, exact, as they always were. Over several logs since absent is the
// baseline at every head, 0 the beginning of every log, and any other number is refused: it names no log; a
// cursor is the position a page answered in next_cursor, and since beside it is refused. The page's own position
// leaves in next_cursor. A database that cannot be opened is named in the log and left out, as the feed's is: it
// keeps its entry, and HasMore stands while it waits.
func (s *Service) AuditCursor(ctx context.Context, since *int64, cursor string, limit int) (*AuditPage, error) {
	// No token narrows the logs: the administrator's log is the whole installation's.
	dbs, several, err := s.feedSpan(ctx, &store.Token{})
	if err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	if !several {
		n, err := oneLogSince(since, cursor)
		if err != nil {
			return nil, err
		}
		if n == nil {
			return s.auditNewest(ctx, limit)
		}
		return s.AuditSince(ctx, *n, limit)
	}
	limit = feedLimit(limit)
	open, err := openFeed(since, cursor)
	if err != nil {
		return nil, err
	}
	if open == nil {
		return s.auditBaselineOver(ctx, &dbs)
	}
	return s.auditPageOver(ctx, &dbs, limit, *open)
}

// auditPageOver is a page of the administrator's log over several logs from a position: one read a log —
// AuditAfter, limit+1 rows after the log's entry —, the lists merged and cut once by the feed's machinery, and
// each log's entry moved to its last row shown. A log the position does not know is read from its beginning. More
// follows when the union stood over limit or a log was left out.
func (s *Service) auditPageOver(ctx context.Context, dbs *everyBase, limit int, pos FeedPosition) (*AuditPage, error) {
	var lists []logRows[store.AuditEntry]
	left, err := s.feedWalk(ctx, dbs, func(log string, st store.Store) error {
		rows, err := st.AuditAfter(ctx, pos.after(log), limit+1)
		if err != nil {
			return fmt.Errorf("audit: %w", err)
		}
		lists = append(lists, logRows[store.AuditEntry]{log: log, rows: rows})
		return nil
	})
	if err != nil {
		return nil, err
	}
	shown, hasMore := feedAudit.cut(lists, limit)
	page := &AuditPage{Audit: []store.AuditEntry{}, HasMore: hasMore || len(left) > 0}
	for _, r := range shown {
		page.Audit = append(page.Audit, lists[r.list].rows[r.row])
	}
	feedAudit.advance(&pos, lists, shown)
	if page.NextCursor, err = pos.encode(); err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	return page, nil
}

// auditBaselineOver is the administrator's baseline at every head: a position a log at its head, the home's first.
func (s *Service) auditBaselineOver(ctx context.Context, dbs *everyBase) (*AuditPage, error) {
	pos := FeedPosition{}
	left, err := s.feedWalk(ctx, dbs, func(log string, st store.Store) error {
		head, err := st.AuditHead(ctx)
		if err != nil {
			return fmt.Errorf("audit: %w", err)
		}
		pos.set(log, head)
		return nil
	})
	if err != nil {
		return nil, err
	}
	page := &AuditPage{Audit: []store.AuditEntry{}, HasMore: len(left) > 0}
	if page.NextCursor, err = pos.encode(); err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	return page, nil
}

// oneLogSince is the opening of one log's page: over one log a cursor is read as the number its position
// gives the log — the home's, the only one —, and since beside it is two openings.
func oneLogSince(since *int64, cursor string) (*int64, error) {
	if cursor == "" {
		return since, nil
	}
	if since != nil {
		return nil, errFeedTwoCursors
	}
	p, err := decodeFeedPosition(cursor)
	if err != nil {
		return nil, err
	}
	n := max(p.after(""), 0)
	return &n, nil
}

// ErrFeedPathCursor: a cursor beside a path. A cursor is a position of the feed that names no base; a path's
// rows open after since.
var ErrFeedPathCursor = fmt.Errorf("%w: a cursor is a position of the feed that names no base; a path's rows open after since", ErrFeedRefusal)

// feedPageOfBase is the page of a bundle named, opened by a cursor: the entry the page is read after is the
// log's the bundle is written to — the home's, or the database of its own —, never another log's of the same
// position; absent from the position, the log is read from its beginning. Over the home's log alone the
// answer is Changes' — integers, as it always was. Where the position knows more, or the log is not the
// home's, the page answers the position again in next_cursor: that entry moved to where the page ended, the
// others as they were.
func (s *Service) feedPageOfBase(ctx context.Context, tok *store.Token, since *int64, cursor, bundle string, limit int) (*ChangePage, error) {
	if since != nil {
		return nil, errFeedTwoCursors
	}
	pos, err := decodeFeedPosition(cursor)
	if err != nil {
		return nil, err
	}
	b, err := s.readableBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	rows, head, err := feedRows(ctx, st, pos.after(b.Database), limit+1, []string{b.ID}, "")
	if err != nil {
		return nil, err
	}
	page := feedPage(rows, head, limit)
	if b.Database == "" && len(pos.places) <= 1 {
		return page, nil
	}
	// One log's page, with what CursorAfter reads: a door that cuts it by its byte budget resumes after the rows it
	// kept — this log's entry moved to its last row kept, the others as the position had them.
	page.from = FeedPosition{places: slices.Clone(pos.places)}
	page.logs = []feedList{{log: b.Database, rows: page.Changes}}
	page.shown = make([]feedRow, len(page.Changes))
	for i := range page.shown {
		page.shown[i].row = i
	}
	pos.set(b.Database, page.Next)
	return feedCursorOf(page, pos)
}

// ChangesCursor is Changes opened by a cursor too — the way the doors take it. Over one log — a base named,
// wherever it lives, or every base of the feed in the home — the cursor is read as the log's number and the
// answer is Changes': integers, exact. Over several logs — no base named and a base of the token's outside the
// home — since absent is the baseline at every head, 0 the beginning of every log, and any other number is
// refused: it names no log. The page's own position leaves in next_cursor. A path needs the bundle, and is
// one log's; a cursor beside a path is refused, and so is since beside a cursor.
func (s *Service) ChangesCursor(ctx context.Context, tok *store.Token, since *int64, cursor, bundle, conceptPath string, limit int) (*ChangePage, error) {
	limit = feedLimit(limit)
	dbs, several := everyBase{}, false
	if bundle == "" {
		var err error
		if dbs, several, err = s.feedSpan(ctx, tok); err != nil {
			return nil, fmt.Errorf("changes: %w", err)
		}
	}
	if !several {
		switch {
		case conceptPath != "" && cursor != "":
			return nil, ErrFeedPathCursor
		case bundle == "" || cursor == "":
			// No base named, or no cursor: the feed is the home's log — a base's rows are the home's here —,
			// and a cursor is read as the log's number.
			since, err := oneLogSince(since, cursor)
			if err != nil {
				return nil, err
			}
			return s.feedFromCursor(ctx, tok, since, bundle, conceptPath, limit)
		default:
			return s.feedPageOfBase(ctx, tok, since, cursor, bundle, limit)
		}
	}
	open, err := openFeed(since, cursor)
	if err != nil {
		return nil, err
	}
	if open == nil {
		return s.feedBaselineOver(ctx, &dbs)
	}
	return s.feedPageOver(ctx, &dbs, tok.BundleIDs, limit, *open)
}

// ErrFeedTimeCursor: a cursor beside since_time — two openings of the feed.
var ErrFeedTimeCursor = fmt.Errorf("%w: since_time and cursor are both given — one opens the feed", ErrFeedRefusal)

// ErrFeedNewestCursor: the newest page is a read of its own, and goes without a cursor.
var errFeedNewestCursor = fmt.Errorf("%w: newest goes without a cursor", ErrFeedRefusal)

// ChangesAtCursor is changesAt opened by a cursor too. A cursor beside the time is refused: one opens the
// feed. Over several logs the seek — the row before the first at or after the time, or the head where no
// row is — runs in every log, then the page from those entries answers with its position.
func (s *Service) ChangesAtCursor(ctx context.Context, tok *store.Token, at time.Time, cursor, bundle, conceptPath string, limit int) (*ChangePage, error) {
	if cursor != "" {
		return nil, ErrFeedTimeCursor
	}
	limit = feedLimit(limit)
	dbs, several := everyBase{}, false
	if bundle == "" {
		var err error
		if dbs, several, err = s.feedSpan(ctx, tok); err != nil {
			return nil, fmt.Errorf("changes: %w", err)
		}
	}
	if !several {
		return s.feedFromTime(ctx, tok, at, bundle, conceptPath, limit)
	}
	return s.feedSeekOver(ctx, &dbs, at, tok.BundleIDs, limit)
}

// RecentChangesCursor is recentChanges as the doors take it: the newest page, which goes without a cursor.
// Over several logs the newest rows by the stamp across the logs answer, newest first, and the position at
// every head after them leaves in next_cursor.
func (s *Service) RecentChangesCursor(ctx context.Context, tok *store.Token, cursor, bundle string, limit int) (*ChangePage, error) {
	if cursor != "" {
		return nil, errFeedNewestCursor
	}
	dbs, several := everyBase{}, false
	if bundle == "" {
		var err error
		if dbs, several, err = s.feedSpan(ctx, tok); err != nil {
			return nil, fmt.Errorf("changes: %w", err)
		}
	}
	if !several {
		return s.recentChanges(ctx, tok, bundle, limit)
	}
	return s.feedNewestOver(ctx, &dbs, tok.BundleIDs, feedLimit(limit))
}

// feedBundle is the bundle filter of the feed: the named bundle, which the token must be allowed
// to read (ErrNoBundle otherwise), or the token's own restriction when none is named.
func (s *Service) feedBundle(ctx context.Context, tok *store.Token, bundle string) ([]string, error) {
	if bundle == "" {
		return tok.BundleIDs, nil
	}
	b, err := s.readableBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	return []string{b.ID}, nil
}

// readableBundle is the bundle a name stands for, which the token must be allowed to read: another one
// answers ErrNoBundle like an unknown one.
func (s *Service) readableBundle(ctx context.Context, tok *store.Token, bundle string) (*store.Bundle, error) {
	b, err := s.bundle(ctx, bundle)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	return b, nil
}

// feedLog is the log the feed reads and the feed's bundle filter. A bundle named is read in the store that
// serves it — the home's, or the database of its own, where its changes are written: the page, the baseline,
// the seek and the newest answer its rows from the first, and a database that cannot be opened answers
// ErrBaseDatabase, never a page that lacks the base's rows. With none named the feed is the home's.
func (s *Service) feedLog(ctx context.Context, tok *store.Token, bundle string) (st store.Store, bundleIDs []string, err error) {
	if bundle == "" {
		return s.repo, tok.BundleIDs, nil
	}
	b, err := s.readableBundle(ctx, tok, bundle)
	if err != nil {
		return nil, nil, err
	}
	st, err = s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, err
	}
	return st, []string{b.ID}, nil
}

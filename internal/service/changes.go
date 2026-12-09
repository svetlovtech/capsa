package service

// The change feed: what changed in the knowledge a token may see, in order, from a cursor.

import (
	"context"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Page sizes of the change feed.
const (
	DefaultChangesLimit = 100
	MaxChangesLimit     = 1000
)

// Change is one thing that happened to the knowledge a token may see.
type Change = store.Change

// ChangePage is one page of the change feed, oldest first. Next is the
// cursor to resume after: the last change's when more follow, otherwise the
// head of the log. HasMore says whether another page follows.
type ChangePage struct {
	Changes []Change `json:"changes"`
	Next    int64    `json:"next"`
	HasMore bool     `json:"has_more"`
}

// feedLimit is the page size asked for: 0 is a page of DefaultChangesLimit,
// anything else is clamped to 1..MaxChangesLimit.
func feedLimit(limit int) int {
	if limit == 0 {
		return DefaultChangesLimit
	}
	return min(max(limit, 1), MaxChangesLimit)
}

// feedPage is a page of the feed cut from rows — one more than the limit —
// with its cursor: the last change's when more follow, otherwise the head of
// the log, so that a client that polls moves past the rows the feed does not show.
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

// Changes returns what changed after the cursor since — the audit log is the
// feed, and every write that changes knowledge commits with its row. since
// nil is a baseline at the head: no changes, and Next is the head; a client
// that wants recent history asks for since = head − N. limit 0 is a page of
// DefaultChangesLimit, at most MaxChangesLimit.
//
// bundle, when named, narrows the feed to that bundle, which the token must
// be allowed to read: another one answers ErrNoBundle like an unknown one.
// Each change carries the actor — a token's name, never content — so that a
// client can skip its own writes.
func (s *Service) Changes(ctx context.Context, tok *store.Token, since *int64, bundle string, limit int) (*ChangePage, error) {
	limit = feedLimit(limit)
	if since == nil {
		// The baseline is taken at the head of the whole log: the cursor is the log's.
		head, err := s.repo.AuditHead(ctx)
		if err != nil {
			return nil, fmt.Errorf("changes: %w", err)
		}
		if _, err := s.feedBundle(ctx, tok, bundle); err != nil {
			return nil, err
		}
		return &ChangePage{Changes: []Change{}, Next: head}, nil
	}
	bundleIDs, err := s.feedBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	rows, head, err := s.repo.Changes(ctx, max(*since, 0), limit+1, bundleIDs)
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}
	return feedPage(rows, head, limit), nil
}

// ChangesAt returns what changed from a time on — the feed as a client that
// kept no cursor opens it: the page Changes answers from the row before the
// first audit row at or after at (a seek over the log's counter, no index).
// A time before the first row opens the beginning. A time no row is at or
// after answers the baseline's page.
//
// The head is read before the seek: when no row is at or after the time,
// the page is the empty baseline and its cursor is the head the seek
// searched to — a row that commits after that read is the next page's.
// bundle and limit as on Changes.
func (s *Service) ChangesAt(ctx context.Context, tok *store.Token, at time.Time, bundle string, limit int) (*ChangePage, error) {
	limit = feedLimit(limit)
	bundleIDs, err := s.feedBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	head, err := s.repo.AuditHead(ctx)
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}
	seq, ok, err := s.repo.FirstChangeSince(ctx, millisAfter(at))
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}
	if !ok {
		return &ChangePage{Changes: []Change{}, Next: head}, nil
	}
	rows, head, err := s.repo.Changes(ctx, seq-1, limit+1, bundleIDs)
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}
	return feedPage(rows, head, limit), nil
}

// millisAfter is a time on the log's clock, where a row is stamped to the
// millisecond: a bound inside a millisecond is the next one, and one
// exactly on a millisecond stays, for the row at it.
func millisAfter(at time.Time) time.Time {
	if ns := at.Nanosecond() % int(time.Millisecond); ns != 0 {
		return at.Add(time.Duration(int(time.Millisecond) - ns))
	}
	return at
}

// RecentChanges returns the newest changes, newest first — the console's
// first page. The window is the bundles' own: the newest rows of the bundle
// named, or of the token's bundles when none is (a bundle the token may
// not, or one that is not there, answers ErrNoBundle). Next is the head of
// the whole log, where a poll resumes. limit as on the feed.
func (s *Service) RecentChanges(ctx context.Context, tok *store.Token, bundle string, limit int) (*ChangePage, error) {
	limit = feedLimit(limit)
	bundleIDs, err := s.feedBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	rows, head, err := s.repo.RecentChanges(ctx, limit+1, bundleIDs)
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

// AuditPage is one page of the audit log read from a cursor, oldest first:
// every row with its detail. Next is the cursor to resume after; HasMore says
// whether another page follows.
type AuditPage struct {
	Audit   []store.AuditEntry `json:"audit"`
	Next    int64              `json:"next"`
	HasMore bool               `json:"has_more"`
}

// AuditSince returns the audit rows after the cursor since, oldest first —
// a poll or a next page reads from where the last one stopped. It is the
// whole installation's log: every row, with the detail the store wrote
// (never a concept's body), and no bundle filter.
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

// feedBundle is the bundle filter of the feed: the named bundle, which the
// token must be allowed to read (ErrNoBundle otherwise), or the token's own
// restriction when none is named.
func (s *Service) feedBundle(ctx context.Context, tok *store.Token, bundle string) ([]string, error) {
	if bundle == "" {
		return tok.BundleIDs, nil
	}
	b, err := s.bundle(ctx, bundle)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	return []string{b.ID}, nil
}

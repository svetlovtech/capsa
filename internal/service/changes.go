package service

// The change feed: what changed in the knowledge a token may see, in order,
// from a cursor. "MCP must learn about updates."

import (
	"context"
	"fmt"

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
// head of the log — so a client that polls moves past the rows the feed
// does not show (a write that changed nothing, a token's). HasMore says
// whether another page follows.
type ChangePage struct {
	Changes []Change `json:"changes"`
	Next    int64    `json:"next"`
	HasMore bool     `json:"has_more"`
}

// Changes returns what changed after the cursor since — the audit log is the
// feed, and every write that changes knowledge commits with its row, so a
// change is never missing from it. since 0 starts at the beginning. limit 0
// is a page of DefaultChangesLimit, at most MaxChangesLimit. The token's
// bundle restriction holds as on every read: a change of a bundle it may not
// see never appears. The actions shown: concept.put, concept.edit,
// concept.deprecate, concept.delete, task.create, task.claim, task.complete,
// task.fail, task.release, skill.put, bundle.import, bundle.delete. A write
// that changed nothing is not a change. The feed opens no content: it reads
// the same on a sealed instance with or without a key.
func (s *Service) Changes(ctx context.Context, tok *store.Token, since int64, limit int) (*ChangePage, error) {
	if since < 0 {
		since = 0
	}
	switch limit {
	case 0:
		limit = DefaultChangesLimit
	default:
		limit = min(max(limit, 1), MaxChangesLimit)
	}
	rows, head, err := s.repo.Changes(ctx, since, limit+1, tok.BundleIDs)
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}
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
	return page, nil
}

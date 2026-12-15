package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The journal: one row a call, of an MCP tool or of a route of the API, with identifiers alone. The write is
// made after the call's work is done and never fails the call: its wait is bounded, and a row that is not
// written is counted and said at debug.

// journalWriteTimeout bounds one write the journal makes — a row, and a token's last use. The write stands
// outside the call's own transaction, on a context the call's end does not cancel, and a store that is slow
// holds the call this long at most.
const journalWriteTimeout = 2 * time.Second

// tokenUseInterval is how often a token's last use is written: on its first authenticated call, then at most
// one write a minute for a token, however many calls it makes.
const tokenUseInterval = time.Minute

// ErrInvalidJournalKind refuses a kind that is neither a tool's nor a route's.
var ErrInvalidJournalKind = errors.New("capsa: kind is tool or api")

// JournalPage is one page of the journal: the rows after the cursor, oldest first, where the next page
// starts, and whether older rows wait after this one.
type JournalPage struct {
	Journal []store.JournalEntry `json:"journal"`
	Next    int64                `json:"next"`
	HasMore bool                 `json:"has_more"`
}

// Journal writes one call's row. A row with no token is not written: a call refused before a token is known
// writes nothing. The service returns no error: the call was answered, and a row the store could not take is
// counted and one line at debug.
func (s *Service) Journal(ctx context.Context, e store.JournalEntry) { //nolint:gocritic // a row is passed on to the store as it was made
	if e.TokenID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalWriteTimeout)
	defer cancel()
	if err := s.repo.Journal(ctx, e); err != nil {
		s.journalLost.Add(1)
		s.logger.Debug("capsa: a row of the journal is not written", "kind", e.Kind, "error", err)
	}
}

// JournalLost is how many rows of the journal this process could not write.
func (s *Service) JournalLost() int64 { return s.journalLost.Load() }

// JournalTarget is the key of the concept a read found — `slug/path`, as the query log's hit keys spell it —
// for a tool or a route that reads one concept, and empty when the read found none: read from the view the
// service's read answered, never from a text a client sent. The bundle is the store's slug and the path the
// concept's as it is stored — a concept asked for under another spelling keeps the key it is stored under —
// and a read that found no concept answers no view: a concept that is not stored, a refused path and a bundle
// the token may not read write none. The one rule, read by the recorder of each door. The key is the concept's
// name as the store holds it, and nothing here judges a name by what it spells: a concept stored under a name
// that spells a token has that key — the `path` of the read's own answer.
func JournalTarget(v *ConceptView) string {
	if v == nil || !ValidSlug(v.Bundle) || v.Path == "" {
		return ""
	}
	return v.Bundle + "/" + v.Path
}

// journalPageIn reads one page through a filter and sets where the next one starts.
func (s *Service) journalPageIn(ctx context.Context, since *int64, limit int, f *store.JournalFilter) (*JournalPage, error) {
	limit = feedLimit(limit)
	if since == nil {
		_, head, _, err := s.repo.JournalPageIn(ctx, 0, 0, f)
		if err != nil {
			return nil, fmt.Errorf("journal: %w", err)
		}
		return &JournalPage{Journal: []store.JournalEntry{}, Next: head}, nil
	}
	rows, head, more, err := s.repo.JournalPageIn(ctx, max(*since, 0), limit, f)
	if err != nil {
		return nil, fmt.Errorf("journal: %w", err)
	}
	page := &JournalPage{Journal: rows, HasMore: more}
	switch {
	case more:
		page.Next = rows[len(rows)-1].Seq // the next page starts right after the last row shown
	case len(rows) > 0:
		page.Next = max(head, rows[len(rows)-1].Seq)
	default:
		page.Next = head // an empty page ends at the head: a cursor past it comes back with the head
	}
	return page, nil
}

// JournalPage is the journal after the cursor since — the calls, oldest first — of the kind, the token and the
// bundle named, each left out when empty: every row, an administrator's read. since nil is a baseline at the
// head: no rows, and Next the head, as the change feed's baseline is; 0 is the beginning. limit 0 is a page of
// DefaultChangesLimit, at most MaxChangesLimit. The token is named by its id.
func (s *Service) JournalPage(ctx context.Context, since *int64, kind, tokenID, bundle string, limit int) (*JournalPage, error) {
	if kind != "" && kind != store.JournalTool && kind != store.JournalAPI {
		return nil, ErrInvalidJournalKind
	}
	return s.journalPageIn(ctx, since, limit, &store.JournalFilter{Kind: kind, TokenID: tokenID, Bundle: bundle})
}

// JournalPageOf is the journal as a session reads it: the rows of the account's own calls — of its sessions and
// of the tokens made for it — and every row of the bases it owns; a member sees their own calls alone, and an
// administrator's session every row. kind and token narrow as for every caller. bundle narrows to one base given
// to the session, at any level; one not given is ErrNoBundle, as an unknown base is. The cursor and the limit are
// JournalPage's.
func (s *Service) JournalPageOf(ctx context.Context, sess *store.Session, since *int64, kind, tokenID, bundle string, limit int) (*JournalPage, error) {
	if kind != "" && kind != store.JournalTool && kind != store.JournalAPI {
		return nil, ErrInvalidJournalKind
	}
	if sess.Role == store.RoleAdmin {
		return s.JournalPage(ctx, since, kind, tokenID, bundle, limit)
	}
	f := store.JournalFilter{Kind: kind, TokenID: tokenID, Bundle: bundle, Account: sess.UserID}
	given := bundle == ""
	for _, g := range sess.Grants {
		given = given || g.Slug == bundle
		if g.Level == LevelOwner {
			f.Bundles = append(f.Bundles, g.Slug)
		}
	}
	if !given {
		return nil, fmt.Errorf("%w: %s", ErrNoBundle, bundle)
	}
	return s.journalPageIn(ctx, since, limit, &f)
}

// PruneJournal deletes the journal's rows older than before — pages of store.JournalPrunePage while one
// comes back full, at most prunePages — and returns how many it deleted, and whether the pass stopped at
// its cap with a page still full: rows older than before may still stand, and the caller goes on. The
// worker's retention.
func (s *Service) PruneJournal(ctx context.Context, before time.Time) (deleted int, more bool, err error) {
	for range prunePages {
		n, err := s.repo.PruneJournal(ctx, before, store.JournalPrunePage)
		if err != nil {
			return deleted, false, wrap("the journal's prune", err)
		}
		deleted += n
		if n < store.JournalPrunePage {
			return deleted, false, nil
		}
	}
	return deleted, true, nil
}

// TokenUsed notes an authenticated use of a token, on /mcp and on either door of the API: the token's
// last_used_at is written at most once a minute, by a clock the process keeps, so a call costs no write of
// its own. A write that fails is one line at debug, and the token's next call tries it again.
func (s *Service) TokenUsed(ctx context.Context, tok *store.Token) {
	if tok == nil || tok.ID == "" || tok.Prefix == "session" {
		return // a session is no row of the tokens: its use is the audit log's
	}
	now := time.Now()
	s.tokenUse.mu.Lock()
	last, seen := s.tokenUse.at[tok.ID]
	if seen && now.Sub(last) < tokenUseInterval {
		s.tokenUse.mu.Unlock()
		return
	}
	if s.tokenUse.at == nil {
		s.tokenUse.at = map[string]time.Time{}
	}
	s.tokenUse.at[tok.ID] = now
	s.tokenUse.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalWriteTimeout)
	defer cancel()
	if err := s.repo.TouchToken(ctx, tok.ID); err != nil {
		s.tokenUse.mu.Lock()
		if s.tokenUse.at[tok.ID].Equal(now) {
			delete(s.tokenUse.at, tok.ID) // not written: the next call tries again
		}
		s.tokenUse.mu.Unlock()
		s.logger.Debug("capsa: a token's last use is not written", "error", err)
	}
}

// tokenUse is when each token's last use was last written: the process's own, never a table.
type tokenUse struct {
	mu sync.Mutex
	at map[string]time.Time
}

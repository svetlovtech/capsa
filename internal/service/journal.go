package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The journal: one row a call, of an MCP tool or of a route of the API, with identifiers alone. The write is
// made after the call's work is done and never fails the call: its wait is bounded, and a row that is not
// written is counted and said at debug.

// journalWriteTimeout bounds one write the journal makes — a row, and a token's last use — and the
// best-effort audit row, the same concern (auditNote, Audit). The write stands outside the call's own
// transaction, on a context the call's end does not cancel, and a store that is slow holds the call this long
// at most. A variable, because the tests shorten it.
var journalWriteTimeout = 2 * time.Second

// tokenUseInterval is how often a token's last use is written: on its first authenticated call, then at most
// one write a minute for a token, however many calls it makes.
const tokenUseInterval = time.Minute

// ErrInvalidJournalKind refuses a kind that is neither a tool's nor a route's.
var ErrInvalidJournalKind = errors.New("capsa: kind is tool or api")

// JournalPage is one page of the journal: the rows after the cursor, oldest first, where the next page
// starts, and whether older rows wait after this one.
type journalPage struct {
	Journal []store.JournalEntry `json:"journal"`
	Next    int64                `json:"next"`
	HasMore bool                 `json:"has_more"`
}

// journal is the journal — a call's row and a token's last use. It holds what its seven methods read: the
// home's store, the logger and the journal's own two counters. Nothing of it is *Service, and no method of it
// crosses into another family: no setting and no interface.
type journal struct {
	repo   store.Store
	logger *slog.Logger
	// journalLost counts the rows of the journal this process could not write; JournalLost answers the count.
	journalLost atomic.Int64
	// tokenUse is when each token's last use was last written.
	tokenUse tokenUse
}

// newJournal makes the journal over the home's store and the logger: its two counters start at zero.
func newJournal(repo store.Store, logger *slog.Logger) *journal {
	return &journal{repo: repo, logger: logger}
}

// Journal writes one call's row. A row with no token is not written: a call refused before a token is known
// writes nothing. The service returns no error: the call was answered, and a row the store could not take is
// counted and one line at debug.
func (j *journal) Journal(ctx context.Context, e *store.JournalEntry) {
	if e.TokenID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalWriteTimeout)
	defer cancel()
	if err := j.repo.Journal(ctx, *e); err != nil {
		j.journalLost.Add(1)
		j.logger.Debug("capsa: a row of the journal is not written", "kind", e.Kind, "error", err)
	}
}

// Journal is the journal's method, reached through the service.
func (s *Service) Journal(ctx context.Context, e *store.JournalEntry) {
	s.journal.Journal(ctx, e)
}

// JournalLost is how many rows of the journal this process could not write.
func (j *journal) JournalLost() int64 { return j.journalLost.Load() }

// JournalLost is the journal's method, reached through the service.
func (s *Service) JournalLost() int64 { return s.journal.JournalLost() }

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
func (j *journal) journalPageIn(ctx context.Context, since *int64, limit int, f *store.JournalFilter) (*journalPage, error) {
	limit = feedLimit(limit)
	if since == nil {
		_, head, _, err := j.repo.JournalPageIn(ctx, 0, 0, f)
		if err != nil {
			return nil, fmt.Errorf("journal: %w", err)
		}
		return &journalPage{Journal: []store.JournalEntry{}, Next: head}, nil
	}
	rows, head, more, err := j.repo.JournalPageIn(ctx, max(*since, 0), limit, f)
	if err != nil {
		return nil, fmt.Errorf("journal: %w", err)
	}
	page := &journalPage{Journal: rows, HasMore: more}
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
// head: no rows, and next the head, as the change feed's baseline is; 0 is the beginning. limit 0 is a page of
// DefaultChangesLimit, at most MaxChangesLimit. The token is named by its id.
func (j *journal) JournalPage(ctx context.Context, since *int64, kind, tokenID, bundle string, limit int) (*journalPage, error) {
	if kind != "" && kind != store.JournalTool && kind != store.JournalAPI {
		return nil, ErrInvalidJournalKind
	}
	return j.journalPageIn(ctx, since, limit, &store.JournalFilter{Kind: kind, TokenID: tokenID, Bundle: bundle})
}

// JournalPage is the journal's method, reached through the service.
func (s *Service) JournalPage(ctx context.Context, since *int64, kind, tokenID, bundle string, limit int) (*journalPage, error) {
	return s.journal.JournalPage(ctx, since, kind, tokenID, bundle, limit)
}

// JournalPageOf is the journal as a session reads it: the rows of the account's own calls — of its sessions and
// of the tokens made for it — and every row of the bases it owns; a member sees their own calls alone, and an
// administrator's session every row. kind and token narrow as for every caller. bundle narrows to one base given
// to the session, at any level; one not given is ErrNoBundle, as an unknown base is. The cursor and the limit are
// JournalPage's.
func (j *journal) JournalPageOf(ctx context.Context, sess *store.Session, since *int64, kind, tokenID, bundle string, limit int) (*journalPage, error) {
	if kind != "" && kind != store.JournalTool && kind != store.JournalAPI {
		return nil, ErrInvalidJournalKind
	}
	if sess.Role == store.RoleAdmin {
		return j.JournalPage(ctx, since, kind, tokenID, bundle, limit)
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
	return j.journalPageIn(ctx, since, limit, &f)
}

// JournalPageOf is the journal's method, reached through the service.
func (s *Service) JournalPageOf(ctx context.Context, sess *store.Session, since *int64, kind, tokenID, bundle string, limit int) (*journalPage, error) {
	return s.journal.JournalPageOf(ctx, sess, since, kind, tokenID, bundle, limit)
}

// PruneJournal deletes the journal's rows older than before — pages of store.JournalPrunePage while one
// comes back full, at most prunePages — and returns how many it deleted, and whether the pass stopped at
// its cap with a page still full: rows older than before may still stand, and the caller goes on. The
// worker's retention.
func (j *journal) PruneJournal(ctx context.Context, before time.Time) (deleted int, more bool, err error) {
	for range prunePages {
		n, err := j.repo.PruneJournal(ctx, before, store.JournalPrunePage)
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

// PruneJournal is the journal's method, reached through the service.
func (s *Service) PruneJournal(ctx context.Context, before time.Time) (deleted int, more bool, err error) {
	return s.journal.PruneJournal(ctx, before)
}

// answerFoldPages bounds the fold AnswerBytes makes before it reads: pages of store.JournalFoldPage rows while one
// comes back full, at most this many — as Stats folds the query log. What stays unfolded is summed with the
// ledger's rows by the store's one statement, so the answer is one snapshot either way.
const answerFoldPages = 5

// FoldJournal is one pass of the journal's fold: at most limit of the journal's unfolded rows — the oldest after
// the watermark — go into the ledger of the answers' bytes, and how many were taken is answered. The worker's pass.
func (j *journal) FoldJournal(ctx context.Context, limit int) (int, error) {
	n, err := j.repo.FoldJournal(ctx, limit, time.Now())
	if err != nil {
		return 0, wrap("the journal's fold", err)
	}
	return n, nil
}

// FoldJournal is the journal's method, reached through the service.
func (s *Service) FoldJournal(ctx context.Context, limit int) (int, error) {
	return s.journal.FoldJournal(ctx, limit)
}

// AnswerCount is the calls of one window and the sum of their answers' encoded bytes.
type AnswerCount struct {
	Calls int64 `json:"calls"`
	Bytes int64 `json:"bytes"`
}

// AnswerTool is one line of the answers' bytes by a tool: the tool's name, and its calls and bytes over the day —
// to-day, in UTC — and over the week, the seven days the day ends. Counts alone, never a text.
type AnswerTool struct {
	Tool string      `json:"tool"`
	Day  AnswerCount `json:"day"`
	Week AnswerCount `json:"week"`
}

// AnswerBytes is the ledger of the answers' bytes by tool over to-day in UTC and the seven days it ends: a fold of
// at most answerFoldPages pages runs first, then the store sums the ledger's rows and the journal's unfolded ones
// in one statement. A token restricted by base reads its own calls alone, by its id; every other token the
// installation's. A tool that answered nothing in the week has no line; the lines stand the greatest week first,
// then by the tool's name. now is the caller's clock; its day is the UTC one, whatever zone it was read in.
func (j *journal) AnswerBytes(ctx context.Context, tok *store.Token, now time.Time) ([]AnswerTool, error) {
	now = now.UTC()
	for page := range answerFoldPages {
		n, err := j.repo.FoldJournal(ctx, store.JournalFoldPage, now)
		if err != nil {
			j.logger.Warn("capsa: the journal's fold failed", "page", page, "error", err)
			break // the rows unfolded are summed where they stand: the read goes on
		}
		if n < store.JournalFoldPage {
			break
		}
	}
	tokenID := ""
	if tok != nil && len(tok.BundleIDs) > 0 {
		tokenID = tok.ID
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	rows, err := j.repo.AnswerLedger(ctx, today.AddDate(0, 0, -6), tokenID, "")
	if err != nil {
		return nil, wrap("the ledger of the answers' bytes", err)
	}
	byTool := map[string]*AnswerTool{}
	for _, r := range rows {
		line := byTool[r.Tool]
		if line == nil {
			line = &AnswerTool{Tool: r.Tool}
			byTool[r.Tool] = line
		}
		line.Week.Calls += r.Calls
		line.Week.Bytes += r.Bytes
		if !r.Day.Before(today) {
			line.Day.Calls += r.Calls
			line.Day.Bytes += r.Bytes
		}
	}
	out := make([]AnswerTool, 0, len(byTool))
	for _, line := range byTool {
		out = append(out, *line)
	}
	slices.SortFunc(out, func(a, b AnswerTool) int {
		if a.Week.Bytes != b.Week.Bytes {
			return cmp.Compare(b.Week.Bytes, a.Week.Bytes)
		}
		return strings.Compare(a.Tool, b.Tool)
	})
	return out, nil
}

// AnswerBytes is the journal's method, reached through the service.
func (s *Service) AnswerBytes(ctx context.Context, tok *store.Token, now time.Time) ([]AnswerTool, error) {
	return s.journal.AnswerBytes(ctx, tok, now)
}

// TokenUsed notes an authenticated use of a token, on /mcp and on either door of the API: the token's
// last_used_at is written at most once a minute, by a clock the process keeps, so a call costs no write of
// its own. A write that fails is one line at debug, and the token's next call tries it again.
func (j *journal) TokenUsed(ctx context.Context, tok *store.Token) {
	if tok == nil || tok.ID == "" || tok.Prefix == "session" {
		return // a session is no row of the tokens: its use is the audit log's
	}
	now := time.Now()
	j.tokenUse.mu.Lock()
	last, seen := j.tokenUse.at[tok.ID]
	if seen && now.Sub(last) < tokenUseInterval {
		j.tokenUse.mu.Unlock()
		return
	}
	if j.tokenUse.at == nil {
		j.tokenUse.at = map[string]time.Time{}
	}
	j.tokenUse.at[tok.ID] = now
	j.tokenUse.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalWriteTimeout)
	defer cancel()
	if err := j.repo.TouchToken(ctx, tok.ID); err != nil {
		j.tokenUse.mu.Lock()
		if j.tokenUse.at[tok.ID].Equal(now) {
			delete(j.tokenUse.at, tok.ID) // not written: the next call tries again
		}
		j.tokenUse.mu.Unlock()
		j.logger.Debug("capsa: a token's last use is not written", "error", err)
	}
}

// TokenUsed is the journal's method, reached through the service.
func (s *Service) TokenUsed(ctx context.Context, tok *store.Token) {
	s.journal.TokenUsed(ctx, tok)
}

// tokenUse is when each token's last use was last written: the process's own, never a table.
type tokenUse struct {
	mu sync.Mutex
	at map[string]time.Time
}

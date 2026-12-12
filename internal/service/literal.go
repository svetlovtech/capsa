package service

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// The literal search (memory_grep): the lines of one bundle's concepts that
// hold a string as written. No ranking, no model and no query-log row — it
// is a lookup by a name, a number or an error code; memory_search is for meaning.

// ErrInvalidNeedle marks a needle that is not looked for: empty, longer
// than MaxNeedle characters, or holding a line break or another control
// character — a fragment of one line is what the tool finds.
var ErrInvalidNeedle = errors.New("capsa: the needle must be 1 to 256 characters on one line")

// ErrInvalidContext marks a context outside 0 to MaxGrepContext.
var ErrInvalidContext = errors.New("capsa: context is 0 to 5 lines")

// The bounds of a literal search, the tool's schema's: MaxNeedle characters
// in a needle, the context lines on each side of a match, and the lines a
// page answers (0 asks for the default).
const (
	MaxNeedle        = 256
	MaxGrepContext   = 5
	DefaultGrepLimit = 20
	MaxGrepLimit     = 100
)

// GrepQuery is one literal search.
type GrepQuery struct {
	// Needle is the string as written.
	Needle string `json:"needle"`
	// IgnoreCase folds the case of both sides.
	IgnoreCase bool `json:"ignore_case"`
	// Context is the lines before and after each match, 0 to MaxGrepContext.
	Context int `json:"context"`
	// Limit is the lines of a page, 1 to MaxGrepLimit; 0 is DefaultGrepLimit.
	Limit int `json:"limit"`
	// After continues from a page's position; nil is the start.
	After *store.LiteralPos `json:"after"`
	// PathPrefix narrows the search to the concepts whose path starts with it ("" — any).
	PathPrefix string `json:"path_prefix,omitempty"`
	// Stale keeps the lines of the stale concepts (StaleOnly), of the rest
	// (StaleExclude) or of both (StaleAny, the zero).
	Stale store.StaleFilter `json:"stale,omitempty"`
	// CreatedAfter and CreatedBefore narrow the search to the concepts first written at or after the one and at or
	// before the other, as in a search by meaning. The zero leaves that side open.
	CreatedAfter  time.Time `json:"created_after,omitzero"`
	CreatedBefore time.Time `json:"created_before,omitzero"`
}

// GrepPage is a literal search's answer: the lines — in the order of their
// concepts' keys and their chunks — and Next, where a next page continues:
// nil when nothing follows.
type GrepPage struct {
	Matches []store.LiteralMatch `json:"matches"`
	Next    *store.LiteralPos    `json:"next"`
	// Filtered is how many lines the stale filter took out of the page before
	// it was cut to the limit (Query.Stale).
	Filtered int `json:"filtered,omitempty"`
}

// Grep finds the lines of the bundle's concepts that hold the needle as
// written — current or not, a Task alike: a literal match has no status.
// The token's restriction holds as in every search: a bundle it may not
// read answers ErrNoBundle, like an unknown one. The needle is a parameter
// of the request: an error of the server carries its code, never its message.
func (s *Service) Grep(ctx context.Context, tok *store.Token, slug string, q *GrepQuery) (*GrepPage, error) {
	if err := ValidNeedle(q.Needle); err != nil {
		return nil, err
	}
	if q.Context < 0 || q.Context > MaxGrepContext {
		return nil, fmt.Errorf("%w, not %d", ErrInvalidContext, q.Context)
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit == 0 {
		limit = DefaultGrepLimit
	}
	if !q.Stale.Valid() {
		return nil, ErrInvalidStale
	}
	limit = min(max(limit, 1), MaxGrepLimit)
	var skip store.LiteralPos
	if q.After != nil {
		skip = *q.After
	}
	// A stale filter reads four times the limit, and never past MaxGrepLimit:
	// staleness is under no index, so a line is kept or dropped here.
	width := limit
	if !q.Stale.None() {
		width = min(limit*4, MaxGrepLimit)
	}
	page, err := repo.SearchLiteral(ctx, b.Slug, store.LiteralQuery{Needle: q.Needle, IgnoreCase: q.IgnoreCase, Context: q.Context},
		&store.Filter{BundleID: b.ID, BundleIDs: tok.BundleIDs, PathPrefix: q.PathPrefix, CreatedAfter: q.CreatedAfter, CreatedBefore: q.CreatedBefore},
		skip, width)
	if err != nil {
		return nil, wrap("literal search", err)
	}
	return keepStaleLines(page, q.Stale, limit, time.Now()), nil
}

// keepStaleLines applies the stale filter to a page the store cut at the
// wider width, then cuts it to the limit. A next page starts behind the last
// line kept; where none was, where the store's page ended.
func keepStaleLines(page *store.LiteralPage, keep store.StaleFilter, limit int, now time.Time) *GrepPage {
	res := &GrepPage{Matches: page.Matches, Next: page.Next}
	if keep.None() {
		return res
	}
	kept := make([]store.LiteralMatch, 0, len(page.Matches))
	for i := range page.Matches {
		if page.Matches[i].StaleAt(now) == (keep == store.StaleOnly) {
			kept = append(kept, page.Matches[i])
		}
	}
	res.Filtered = len(page.Matches) - len(kept)
	if len(kept) > limit {
		kept = kept[:limit]
		res.Next = &kept[len(kept)-1].Pos
	} else if len(kept) > 0 && page.Next != nil {
		res.Next = &kept[len(kept)-1].Pos
	}
	res.Matches = kept
	return res
}

// ValidNeedle reports whether a needle is looked for: 1 to MaxNeedle
// characters (runes, as the schema counts them), none a control character.
func ValidNeedle(needle string) error {
	n := utf8.RuneCountInString(needle)
	if n < 1 || n > MaxNeedle {
		return fmt.Errorf("%w, not %d", ErrInvalidNeedle, n)
	}
	for _, r := range needle {
		if unicode.IsControl(r) {
			return ErrInvalidNeedle
		}
	}
	return nil
}

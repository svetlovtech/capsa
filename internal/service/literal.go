package service

import (
	"context"
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// The literal search (memory_grep): the lines of one bundle's concepts that
// hold a string as written. No ranking, no model and no query-log row — it
// is a lookup by a name, a number, an error code or a setting, the way an
// agent jumps to a line with grep; memory_search is for meaning.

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
}

// GrepPage is a literal search's answer: the lines — in the order of their
// concepts' keys and their chunks, each with the position behind it
// (store.LiteralMatch.Pos) — and Next, where a next page continues: nil
// when the bundle was walked through and nothing follows.
type GrepPage struct {
	Matches []store.LiteralMatch `json:"matches"`
	Next    *store.LiteralPos    `json:"next"`
}

// Grep finds the lines of the bundle's concepts that hold the needle as
// written — current or not, a Task or a Skill alike: a literal match has no
// status. The needle's bounds are refused before any request. The token's
// restriction holds as in every search: a bundle it may not read answers
// ErrNoBundle, like an unknown one, and the store searches the bundle asked
// for only inside the restriction. The needle is a parameter of the request:
// an error of the server carries its code, never its message (rule 1).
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
	limit := q.Limit
	if limit == 0 {
		limit = DefaultGrepLimit
	}
	limit = min(max(limit, 1), MaxGrepLimit)
	var skip store.LiteralPos
	if q.After != nil {
		skip = *q.After
	}
	page, err := s.repo.SearchLiteral(ctx, b.Slug, store.LiteralQuery{Needle: q.Needle, IgnoreCase: q.IgnoreCase, Context: q.Context},
		&store.Filter{BundleID: b.ID, BundleIDs: tok.BundleIDs}, skip, limit)
	if err != nil {
		return nil, wrap("literal search", err)
	}
	return &GrepPage{Matches: page.Matches, Next: page.Next}, nil
}

// ValidNeedle reports whether a needle is looked for: 1 to MaxNeedle
// characters (runes, as the schema counts them), none a control character —
// a line break would match no line, since the lines are cut at theirs.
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

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// changesInput is the feed's arguments: since nil is a baseline at the head, 0 the beginning, n the
// cursor a page answered over one log; cursor is the cursor a page answered over several logs — the feed
// says which in next_cursor's type. Two ways of opening — since, cursor and since_time — are refused by
// the service: the schema cannot say that one property excludes another.
type changesInput struct {
	Since     *int64  `json:"since"`
	SinceTime *string `json:"since_time"`
	Cursor    string  `json:"cursor"`
	Limit     int     `json:"limit"`
	Bundle    string  `json:"bundle"`
	// Path narrows the feed to one concept of the bundle; empty is every concept's.
	Path string `json:"path"`
}

// feedNext is memory_changes' next_cursor: a log's number over one log, the position's text over several —
// the feed says which by its type, and the client passes a text back as cursor. A type that marshals itself
// derives no schema of its own: outputSchemas gives it one of the two.
type feedNext struct {
	number int64
	text   string
}

func (c feedNext) MarshalJSON() ([]byte, error) {
	raw, err := json.Marshal(c.number)
	if c.text != "" {
		raw, err = json.Marshal(c.text)
	}
	if err != nil {
		return nil, fmt.Errorf("the feed's cursor: %w", err)
	}
	return raw, nil
}

// changesOutput is a page of the feed, oldest first; a row is the store's Change, defined once.
// A page ends at the head of the log when nothing more follows, so a client that polls moves
// past the rows the feed does not show.
type changesOutput struct {
	Changes    []service.Change `json:"changes"`
	NextCursor feedNext         `json:"next_cursor"`
	HasMore    bool             `json:"has_more"`
}

// feedTime is the shape of since_time: an RFC 3339 stamp with its offset — a time without one is
// not a moment and is refused.
const feedTime = time.RFC3339

// openFeed is the page the arguments ask for: after a cursor or a position, from a time, or the baseline
// at the head. since and since_time together are refused here, as to-day; a cursor beside either, and a
// cursor that does not decode, are refused by the service. A since_time that is not a stamp with an
// offset is the tool's own refusal: the schema describes the shape and enforces none of it. since_time is
// a pointer: a string given, empty or not, is not an absent one. A path narrows either page to one
// concept; it needs the bundle, which the service refuses.
func (s *Server) openFeed(ctx context.Context, tok *store.Token, in changesInput) (*gomcp.CallToolResult, *service.ChangePage) {
	return s.openFeedAs(ctx, changesTool.Name, tok, in)
}

// openFeedAs is openFeed for a tool named: memory_digest opens the feed the same way and answers its refusals
// under its own name.
func (s *Server) openFeedAs(ctx context.Context, name string, tok *store.Token, in changesInput) (*gomcp.CallToolResult, *service.ChangePage) {
	if in.Since != nil && in.SinceTime != nil {
		return invalid(name, "since and since_time are both given: one opens the feed — a cursor or a time"), nil
	}
	if in.SinceTime == nil {
		page, res := s.feedFrom(ctx, name, tok, in, nil)
		return res, page
	}
	at, err := time.Parse(feedTime, *in.SinceTime)
	if err != nil {
		return invalid(name, "since_time must be a time in RFC 3339 with its offset, as 2026-01-02T15:04:05+03:00"), nil
	}
	page, res := s.feedFrom(ctx, name, tok, in, &at)
	return res, page
}

// feedFrom is the service's page — from a time when one is given, else after a cursor or a position or the
// baseline — or the tool's refusal. A path named is one concept's rows, and takes no cursor: a cursor is a
// position of the feed that names no base. A cursor beside since_time is refused on every branch, as beside
// since.
func (s *Server) feedFrom(ctx context.Context, name string, tok *store.Token, in changesInput, at *time.Time) (*service.ChangePage, *gomcp.CallToolResult) {
	var (
		page *service.ChangePage
		err  error
	)
	switch {
	case in.Path != "" && in.Cursor != "":
		err = service.ErrFeedPathCursor
	case at != nil && in.Cursor != "":
		err = service.ErrFeedTimeCursor
	case at != nil && in.Path != "":
		page, err = s.svc.ChangesAtOf(ctx, tok, *at, in.Bundle, in.Path, in.Limit)
	case at != nil:
		page, err = s.svc.ChangesAtCursor(ctx, tok, *at, in.Cursor, in.Bundle, "", in.Limit)
	case in.Path != "":
		page, err = s.svc.ChangesOf(ctx, tok, in.Since, in.Bundle, in.Path, in.Limit)
	default:
		page, err = s.svc.ChangesCursor(ctx, tok, in.Since, in.Cursor, in.Bundle, "", in.Limit)
	}
	if err != nil {
		if errors.Is(err, service.ErrInvalidPath) {
			// A path that names no concept is an argument the schema cannot refuse: it passes
			// minLength with `/`, `.md`, a space. The answer names no value — a path is the
			// client's text, and the answer is never as long as the argument was.
			return nil, invalid(name, "path names no concept; name a path a concept has, or leave path out")
		}
		return nil, fail(name, err)
	}
	return page, nil
}

// changes is the feed: a page after a cursor, from a time, or a baseline at the head, cut to the byte
// budget like any list. A budget that cannot hold one row is refused, not answered with an empty
// page a client would read as "nothing changed".
func (s *Server) changes(ctx context.Context, _ *gomcp.CallToolRequest, in changesInput) (*gomcp.CallToolResult, changesOutput, error) {
	var out changesOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	res, page := s.openFeed(ctx, tok, in)
	if res != nil {
		return res, out, nil
	}
	rows := page.Changes
	if rows == nil {
		rows = []service.Change{}
	}
	fitted, err := s.feedFitted(page, rows)
	if err != nil {
		return fail("memory_changes", err), out, nil
	}
	return nil, *fitted, nil
}

// feedFitted is the page as the byte budget holds it: whole when it fits, else the longest prefix of its rows
// that does. A prefix carries its own continuation, never the whole page's: over many logs the whole page's
// cursor outgrows the budget, and under it no row fits. A budget that cannot hold one row is an error, not an
// empty page a client would read as "nothing changed".
func (s *Server) feedFitted(page *service.ChangePage, rows []service.Change) (*changesOutput, error) {
	// The page as answered: the service's cursor and has_more for the rows shown — next_cursor a number
	// over one log, the position's text over several.
	next := feedNext{number: page.Next}
	if page.NextCursor != "" {
		next = feedNext{text: page.NextCursor}
	}
	whole := changesOutput{NextCursor: next, HasMore: page.HasMore}
	// An error of a continuation is answered before the page is cut — nothing is fitted on a cursor that was
	// not made.
	var buildErr error
	build := func(rows []service.Change) any {
		out, err := feedPrefix(page, whole, rows)
		if err != nil {
			buildErr = err
		}
		return out
	}
	kept := fitRows(s, rows, build)
	if buildErr != nil {
		return nil, buildErr
	}
	if len(kept) == 0 && len(rows) > 0 {
		return nil, fmt.Errorf("the byte budget (%d bytes) cannot hold one change's row; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes)
	}
	return build(kept).(*changesOutput), nil
}

// feedPrefix is the page as an answer for its first rows: whole — the service's own cursor and has_more; a
// prefix of it — its own continuation, the number of its last row over one log and the position advanced
// through its rows over several, with has_more true.
func feedPrefix(page *service.ChangePage, whole changesOutput, rows []service.Change) (*changesOutput, error) {
	out := whole
	out.Changes = rows
	if len(rows) == len(page.Changes) || len(rows) == 0 {
		return &out, nil
	}
	// Cut by the budget: the next page starts right after the last row
	// kept, not where the whole page ended, and more follows. Over several
	// logs that is the position moved past the rows kept.
	out.NextCursor, out.HasMore = feedNext{number: rows[len(rows)-1].Cursor}, true
	after, err := page.CursorAfter(len(rows))
	if err != nil {
		return nil, fmt.Errorf("memory_changes: the page's continuation: %w", err)
	}
	if after != "" {
		out.NextCursor = feedNext{text: after}
	}
	return &out, nil
}

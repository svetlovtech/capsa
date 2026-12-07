package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// memory_grep is the literal search: the lines of a bundle that hold a
// string as written, with their context — the way an agent jumps to a line
// with grep. It is the one tool of the `literal` group, which is off by
// default (server.go): CAPSA_TOOLS names it to turn it on.
var grepTool = &gomcp.Tool{
	Name: "memory_grep",
	Description: "Find the lines that hold a string exactly as written — a name, a number, an error code, a setting — in a concept's stored file, frontmatter and body, with context and line numbers. " +
		"For meaning, memory_search. A literal, never a pattern: a.b, ( and * match themselves. Follow next_cursor.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(grepSchema),
}

// ---------------------------------------------------------------------------
// Input and output
// ---------------------------------------------------------------------------

// grepInput is memory_grep's arguments. ignore_case and context are pointers:
// absent is the default (true and 2), and a context of 0 — no context — is
// asked for on its own.
type grepInput struct {
	Bundle     string `json:"bundle"`
	Needle     string `json:"needle"`
	IgnoreCase *bool  `json:"ignore_case"`
	Context    *int   `json:"context"`
	Limit      int    `json:"limit"`
	Cursor     string `json:"cursor"`
}

// The defaults of the arguments the schema describes: two lines of context,
// the case folded.
const defaultGrepContext = 2

func (in grepInput) ignoreCase() bool { return in.IgnoreCase == nil || *in.IgnoreCase }

func (in grepInput) context() int {
	if in.Context == nil {
		return defaultGrepContext
	}
	return *in.Context
}

// grepMatch is one line that holds the needle, with the lines around it.
// before and after are arrays — empty, never null.
type grepMatch struct {
	Path   string   `json:"path"`
	Line   int      `json:"line"`
	Text   string   `json:"text"`
	Before []string `json:"before"`
	After  []string `json:"after"`
}

// grepOutput is a page of a literal search. truncated says the byte budget
// cut the page; next_cursor — set whenever more follows, cut or not — is
// where the next page starts.
type grepOutput struct {
	Bundle     string      `json:"bundle"`
	Needle     string      `json:"needle"`
	Matches    []grepMatch `json:"matches"`
	Truncated  bool        `json:"truncated,omitempty"`
	NextCursor string      `json:"next_cursor,omitempty"`
}

// ---------------------------------------------------------------------------
// The cursor
// ---------------------------------------------------------------------------

// listingGrep names a literal search's page in a cursor.
const listingGrep = "grep"

// grepCursor is the cursor of a literal search's page: the position a next
// page continues from (the concept's key and the count of its matching
// lines shown), the bundle, and a digest of what the page was asked — so a
// cursor sent with another needle, or another folding, is refused rather
// than continued. The needle itself stays out of it.
func grepCursor(bundle, needle string, ignoreCase bool, pos *store.LiteralPos) *cursor {
	c := &cursor{Bundle: bundle, Listing: listingGrep, Of: grepOf(bundle, needle, ignoreCase)}
	if pos != nil {
		c.After, c.Lines = pos.Key, pos.Lines
	}
	return c
}

// grepOf binds a cursor to its search: the bundle, the needle and its
// folding, digested.
func grepOf(bundle, needle string, ignoreCase bool) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%t", bundle, needle, ignoreCase)))
	return hex.EncodeToString(sum[:8])
}

// ---------------------------------------------------------------------------
// Handler
// ---------------------------------------------------------------------------

// grep is one page of a literal search, cut to the byte budget like any
// list: the cursor follows the last line kept. A budget that cannot hold
// one line is refused, not answered with an empty page a client would read
// as "nothing holds it".
func (s *Server) grep(ctx context.Context, _ *gomcp.CallToolRequest, in grepInput) (*gomcp.CallToolResult, grepOutput, error) {
	var out grepOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	after, res := grepAfter(in)
	if res != nil {
		return res, out, nil
	}
	page, err := s.svc.Grep(ctx, tok, in.Bundle, &service.GrepQuery{
		Needle: in.Needle, IgnoreCase: in.ignoreCase(), Context: in.context(), Limit: in.Limit, After: after,
	})
	switch {
	case errors.Is(err, service.ErrInvalidNeedle), errors.Is(err, service.ErrInvalidContext):
		return invalid("memory_grep", "%v", err), out, nil
	case err != nil:
		return fail("memory_grep", err), out, nil
	}
	// The page as answered: the lines the budget keeps, and the cursor of
	// the last one kept.
	kept := fitRows(s, page.Matches, func(rows []store.LiteralMatch) any { return grepPage(in, page, rows) })
	if len(kept) == 0 && len(page.Matches) > 0 {
		return fail("memory_grep", fmt.Errorf("the byte budget (%d bytes) cannot hold one line; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes)), out, nil
	}
	out = *grepPage(in, page, kept)
	out.Truncated = len(kept) < len(page.Matches)
	return nil, out, nil
}

// grepAfter is where a page starts: the position its cursor names. A cursor
// of another search — another bundle, another needle, another folding — is
// refused, not continued; without a cursor the page starts at the beginning.
func grepAfter(in grepInput) (*store.LiteralPos, *gomcp.CallToolResult) {
	if in.Cursor == "" {
		return nil, nil
	}
	c, err := decodeCursor(in.Cursor)
	switch {
	case err != nil:
		return nil, invalid("memory_grep", "%w", err)
	case c.Listing != listingGrep || c.Bundle != in.Bundle || c.Of != grepOf(in.Bundle, in.Needle, in.ignoreCase()):
		return nil, invalid("memory_grep", "not a cursor of this search: a cursor goes with the bundle, the needle and the case it was answered for")
	}
	return &store.LiteralPos{Key: c.After, Lines: c.Lines}, nil
}

// grepPage is a page as answered: its lines, and the cursor of the last one
// kept — set whenever more follows, cut or not.
func grepPage(in grepInput, page *service.GrepPage, rows []store.LiteralMatch) *grepOutput {
	o := grepOutput{Bundle: in.Bundle, Needle: in.Needle, Matches: make([]grepMatch, 0, len(rows))}
	for i := range rows {
		o.Matches = append(o.Matches, matchOf(&rows[i]))
	}
	switch {
	case len(rows) == len(page.Matches) && page.Next != nil:
		// The whole page, and more follows: from where the store
		// stopped — behind a chunk that gave no line, if that is
		// where the page ended.
		o.NextCursor = encodeCursor(grepCursor(in.Bundle, in.Needle, in.ignoreCase(), page.Next))
	case len(rows) > 0 && (len(rows) < len(page.Matches) || page.Next != nil):
		// Cut by the budget, or the page was the end and lost
		// lines: right behind the last line kept.
		o.NextCursor = encodeCursor(grepCursor(in.Bundle, in.Needle, in.ignoreCase(), &rows[len(rows)-1].Pos))
	}
	return &o
}

// matchOf is a line as the answer carries it.
func matchOf(m *store.LiteralMatch) grepMatch {
	v := grepMatch{Path: m.Path, Line: m.Line, Text: m.Text, Before: m.Before, After: m.After}
	if v.Before == nil {
		v.Before = []string{}
	}
	if v.After == nil {
		v.After = []string{}
	}
	return v
}

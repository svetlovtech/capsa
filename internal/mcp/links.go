package mcp

// memory_links: the graph's door. What is linked to a concept, by title and id, both ways — the context a
// read of one concept has beside it, answered without its content and without counting a read: a link is
// neither a read of a concept nor a show of its text. One hop alone: a deeper walk is the agent's, which
// calls the tool again on a neighbour.

import (
	"context"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The way of a link as an answer names it, and the listing a cursor of this tool's belongs to.
const (
	directionOut = "out"
	directionIn  = "in"
	listingLinks = "links"
)

// defaultLinksPage is the page of a call that names no limit.
const defaultLinksPage = 20

// linksInput is memory_links' input: a concept by its bundle and path, the way of its links and a page.
type linksInput struct {
	Bundle    string `json:"bundle"`
	Path      string `json:"path"`
	Direction string `json:"direction"`
	Limit     int    `json:"limit"`
	Cursor    string `json:"cursor"`
}

// linkView is one link of memory_links' answer: the concept it leads to — its path, title and type — the
// kind of the link, and its way: out, a link that leaves the concept; in, one that reaches it.
type linkView struct {
	Path      string `json:"path"`
	Title     string `json:"title"`
	Type      string `json:"type"`
	Kind      string `json:"kind"`
	Direction string `json:"direction"`
}

// linksOutput is memory_links' answer: one page of what is linked to a concept, and how many the direction
// names before the page.
type linksOutput struct {
	Bundle string     `json:"bundle"`
	Path   string     `json:"path"`
	Links  []linkView `json:"links"`
	Total  int        `json:"total"`
	// NextCursor is where the next page starts; absent on the last page.
	NextCursor string `json:"next_cursor,omitempty"`
	// HasMore says a page follows.
	HasMore bool `json:"has_more"`
	// Truncated says the byte budget left links of the page out: the next page starts after the last
	// one kept, so none is lost.
	Truncated bool `json:"truncated,omitempty"`
}

func (s *Server) links(ctx context.Context, _ *gomcp.CallToolRequest, in linksInput) (*gomcp.CallToolResult, linksOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out linksOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	after, res := linksAfter(&in)
	if res != nil {
		return res, out, nil
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultLinksPage
	}
	page, err := s.svc.ConceptLinks(ctx, tok, in.Bundle, in.Path, store.LinkDirection(in.Direction), after, limit)
	if err != nil {
		return s.notFoundFailure(ctx, "memory_links", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err), out, nil
	}
	return nil, linksPage(s, &in, page), nil
}

// linksAfter is where the page starts: after the link its cursor names when the cursor is this call's
// own — the same bundle, concept and direction — and at the first link without a cursor. A cursor of
// another call is refused, not ignored.
func linksAfter(in *linksInput) (*store.LinkPos, *gomcp.CallToolResult) {
	if in.Cursor == "" {
		return nil, nil
	}
	c, err := decodeCursor(in.Cursor)
	same := err == nil && c.Listing == listingLinks && c.Bundle == in.Bundle && c.Concept == service.NormalizePath(in.Path) && c.Direction == in.Direction
	if !same {
		return nil, invalid("memory_links", "the cursor belongs to another call (another bundle, path or direction); start again without it")
	}
	return &store.LinkPos{Out: c.LinkOut, Kind: c.Kind, Path: c.After}, nil
}

// linksPage is the answer for the service's page: each link with a title never empty, cut to the byte
// budget with the cursor after the last one kept. The page is measured at its largest — a cursor in it
// and has_more — so what fits with them fits whole; a page that is the last says so.
func linksPage(s *Server, in *linksInput, page *service.LinksPage) linksOutput {
	rows := make([]linkView, 0, len(page.Links))
	for _, n := range page.Links {
		rows = append(rows, linkView{Path: n.Path, Title: titleOf(n.Title, n.Path), Type: n.Type, Kind: n.Kind, Direction: wayOf(n.Out)})
	}
	path := service.NormalizePath(in.Path)
	answer := func(rows []linkView) linksOutput {
		out := linksOutput{Bundle: in.Bundle, Path: path, Links: rows, Total: page.Total, HasMore: true, Truncated: true}
		if len(rows) > 0 {
			last := rows[len(rows)-1]
			out.NextCursor = encodeCursor(&cursor{Bundle: in.Bundle, Listing: listingLinks, Concept: path, Direction: in.Direction,
				After: last.Path, Kind: last.Kind, LinkOut: last.Direction == directionOut})
		}
		return out
	}
	kept := fitRows(s, rows, func(rows []linkView) any { return answer(rows) })
	out := answer(kept)
	if len(kept) == len(rows) && !page.HasMore {
		out.HasMore, out.NextCursor, out.Truncated = false, "", false
	}
	return out
}

// wayOf is a link's way as an answer names it.
func wayOf(out bool) string {
	if out {
		return directionOut
	}
	return directionIn
}

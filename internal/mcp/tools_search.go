package mcp

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/searchshape"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

type (
	searchOutput = searchshape.Output
	hitView      = searchshape.Hit
)

type searchInput struct {
	Query  string   `json:"query"`
	Bundle string   `json:"bundle"`
	Type   string   `json:"type"`
	Tags   []string `json:"tags"`
	// TagsMatch names how Tags keeps: all — every tag of the list; absent
	// or any — one of them is enough.
	TagsMatch         string `json:"tags_match"`
	Limit             int    `json:"limit"`
	IncludeDeprecated bool   `json:"include_deprecated"`
	// PathPrefix narrows the search to the concepts whose path starts with it; empty is every path.
	PathPrefix string `json:"path_prefix"`
	// Stale keeps the stale hits (only), leaves them out (exclude) or either (any, the default).
	Stale store.StaleFilter `json:"stale"`
	// Mode names the leg the search asks for: hybrid, the default, asks both and fuses
	// them; vector and word ask one. Empty is the default.
	Mode string `json:"mode"`
	// CreatedAfter and CreatedBefore narrow the search to the concepts first written in the store at or
	// after the one and at or before the other; absent is that side open.
	CreatedAfter  *string `json:"created_after"`
	CreatedBefore *string `json:"created_before"`
	// UpdatedAfter and UpdatedBefore narrow the search to the concepts last written in the store at
	// or after the one and at or before the other; absent is that side open.
	UpdatedAfter  *string `json:"updated_after"`
	UpdatedBefore *string `json:"updated_before"`
	// ExcludePathPrefixes keeps out the concepts whose path starts with any of them; with PathPrefix both
	// hold: inside the one and outside the others. Absent: nothing is excluded.
	ExcludePathPrefixes []string `json:"exclude_path_prefixes"`
	// Source keeps the concepts with a `sources` entry whose `resource` starts with it; absent is every source.
	Source *string `json:"source"`
	// GeneratedAfter and GeneratedBefore narrow the search to the documents whose frontmatter carries
	// `generated.at` at or after the one and at or before the other — the document's own date; absent is that side open.
	GeneratedAfter  *string `json:"generated_after"`
	GeneratedBefore *string `json:"generated_before"`
	// Where keeps the concepts whose frontmatter carries every named key with the value as its
	// scalar text; absent is no filter.
	Where map[string]string `json:"where"`
	// Fields projects each hit to the named keys; empty is the listing — the five keys of searchshape.DefaultKeys,
	// and the hit's bundle where the search named none.
	Fields []string `json:"fields"`
}

func (s *Server) search(ctx context.Context, _ *gomcp.CallToolRequest, in searchInput) (*gomcp.CallToolResult, searchOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out searchOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	q, res := searchQuery("memory_search", &in, searchLimit(in.Limit))
	if res != nil {
		return res, out, nil
	}
	r, err := s.svc.Search(ctx, tok, q)
	if err != nil {
		return fail("memory_search", err), out, nil
	}
	out = shapedSearch(r, in.Fields, in.Bundle)
	out.NearPrefixes = s.nearPrefixes(ctx, tok, in.Bundle, in.PathPrefix, len(out.Hits) == 0)
	// The projection shrinks each hit before the budget is applied: more
	// hits fit, and a hit cut by the budget keeps the keys it was asked for.
	s.fitSearch(&out)
	return nil, out, nil
}

// searchQuery is the search's choosing arguments as the service reads them — every bound asked again,
// as the schema describes the shapes and enforces none — the one reading of them: memory_search's and
// memory_context's, each with its own limit. A refusal names the tool given.
func searchQuery(tool string, in *searchInput, limit int) (*service.Query, *gomcp.CallToolResult) {
	after, before, updAfter, updBefore, res := createdRange(tool, in.CreatedAfter, in.CreatedBefore, in.UpdatedAfter, in.UpdatedBefore)
	if res != nil {
		return nil, res
	}
	if in.TagsMatch != "" && in.TagsMatch != "any" && in.TagsMatch != "all" {
		return nil, invalid(tool, "tags_match: any or all")
	}
	if res := whereRefused(tool, in.Where); res != nil {
		return nil, res
	}
	if res := pathAndSourceRefused(tool, in.ExcludePathPrefixes, in.Source); res != nil {
		return nil, res
	}
	generatedAfter, res := oneBound(tool, "generated_after", in.GeneratedAfter)
	if res != nil {
		return nil, res
	}
	generatedBefore, res := oneBound(tool, "generated_before", in.GeneratedBefore)
	if res != nil {
		return nil, res
	}
	return &service.Query{
		Door: service.DoorMCP, Text: in.Query, Bundle: in.Bundle, Type: in.Type, Tags: in.Tags, TagsAll: in.TagsMatch == "all",
		IncludeNotCurrent: in.IncludeDeprecated, Limit: limit, PathPrefix: in.PathPrefix, Stale: in.Stale,
		Mode: in.Mode, CreatedAfter: after, CreatedBefore: before, UpdatedAfter: updAfter, UpdatedBefore: updBefore,
		ExcludePathPrefixes: in.ExcludePathPrefixes, Source: sourceOf(in.Source), GeneratedAfter: generatedAfter, GeneratedBefore: generatedBefore,
		Where: in.Where,
	}, nil
}

// searchDefaultLimit is how many hits memory_search answers with no limit: the tool's own default. A
// search answers a listing, so the page is cut where nothing under it is lost: the page cut at its
// elbow moved no question at R@1 or at R@5 on the stand, and ten listing hits weigh half of twenty's
// live (docs/mcp.md §4); nothing under ten is measured. The service's default is the HTTP doors' and
// capsa eval names its own, and neither moves with this.
const searchDefaultLimit = 10

// searchLimit is the limit the service is asked with: the one given, or the tool's default when none is.
func searchLimit(given int) int {
	if given == 0 {
		return searchDefaultLimit
	}
	return given
}

// shapedSearch is the one shaping of a search's answer, the leaf's: no fields
// named is the listing — the leaf's five default keys, and the hit's bundle
// where the search named none — and every other key, the passage among them,
// comes when fields names it.
func shapedSearch(r *service.Result, fields []string, bundle string) searchOutput {
	return searchshape.Answer(r, fields, bundle)
}

// createdRange reads a search's four bounds, created_after, created_before, updated_after and
// updated_before. Absent is the zero — that side is open — and a string given, empty or not, is read
// or refused before anything is: the schema describes the shapes and enforces none of them.
func createdRange(tool string, after, before, updatedAfter, updatedBefore *string) (from, to, updFrom, updTo time.Time, refused *gomcp.CallToolResult) {
	for _, b := range []struct {
		name  string
		given *string
		at    *time.Time
	}{{"created_after", after, &from}, {"created_before", before, &to},
		{"updated_after", updatedAfter, &updFrom}, {"updated_before", updatedBefore, &updTo}} {
		if b.given == nil {
			continue
		}
		at, err := service.ParseTimeBound(*b.given)
		if err != nil {
			return from, to, updFrom, updTo, invalid(tool, "%s: %v", b.name, err)
		}
		*b.at = at
	}
	return from, to, updFrom, updTo, nil
}

// fitSearch brings a search answer within the byte budget: the hints of a wrong prefix go first, whole from
// the end; then every chunk text is shortened, all to the same number of bytes, so every hit stays with its
// path and score; then hits go from the end, counted in hits_dropped. A shortened text ends with a marker
// saying how many bytes were left out, so a cut is never read for the end of a chunk. A listing over the budget
// loses its snippets' length first — clipped, all to one cap of characters, never under one —; its hits go from
// the end when the listing alone is over it.
func (s *Server) fitSearch(out *searchOutput) {
	if s.fits(out) {
		return
	}
	out.Truncated = true
	// The hints are the answer's last part and its cheapest loss: a hit outranks a hint, and a folder's name is
	// never cut — the least similar go, one at a time, as a page loses its rows.
	if len(out.NearPrefixes) > 0 {
		out.NearPrefixes = fitRows(s, out.NearPrefixes, func(near []store.NearPrefix) any {
			c := *out
			c.NearPrefixes = near
			return &c
		})
		if s.fits(out) {
			return
		}
	}
	if carriesText(out.Hits) {
		longest := 0
		for i := range out.Hits {
			longest = max(longest, len(out.Hits[i].Text))
		}
		shortened := func(n int) *searchOutput {
			c := *out
			c.Hits = append([]hitView(nil), out.Hits...)
			for i := range c.Hits {
				if left := len(c.Hits[i].Text) - n; left > 0 {
					c.Hits[i].Text = cutMarker(left)
				}
			}
			return &c
		}
		// The longest cap that fits: the answer only grows with it.
		lo, hi := 0, longest
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if s.fits(shortened(mid)) {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		*out = *shortened(lo)
		if s.fits(out) {
			return
		}
	}
	// A listing over the budget loses its snippets' length before its hits: every snippet longer than one cap
	// in characters is clipped to it, all to the same cap — the longest that fits, so a hit that has room
	// keeps its two hundred — and a clipped snippet ends with an ellipsis, as a cut one does. The cap is never
	// under one character: a hit keeps its key.
	if carriesSnippet(out.Hits) {
		longest := 0
		for i := range out.Hits {
			longest = max(longest, utf8.RuneCountInString(out.Hits[i].Snippet))
		}
		shortened := func(n int) *searchOutput {
			c := *out
			c.Hits = append([]hitView(nil), out.Hits...)
			for i := range c.Hits {
				if utf8.RuneCountInString(c.Hits[i].Snippet) > n {
					c.Hits[i].Snippet = service.ClipSnippet(c.Hits[i].Snippet, n)
				}
			}
			return &c
		}
		// The longest cap that fits, read from the largest down to one: a clip's size does not grow with its
		// cap — a cut text ends in an ellipsis of three bytes and a whole one does not — so a search by halves
		// could step over the cap that fits and cut more than the budget asks. At most SnippetMaxRunes
		// candidates, and the first that fits ends the search.
		capThatFits := 1
		for n := longest; n >= 1; n-- {
			if s.fits(shortened(n)) {
				capThatFits = n
				break
			}
		}
		*out = *shortened(capThatFits)
		if s.fits(out) {
			return
		}
	}
	kept := fitRows(s, out.Hits, func(rows []hitView) any {
		c := *out
		c.Hits = rows
		return &c
	})
	out.HitsDropped = len(out.Hits) - len(kept)
	out.Hits = kept
}

// carriesSnippet says whether the answer's hits carry a snippet: a projection
// that keeps it, and a hit whose chunk gave one.
func carriesSnippet(hits []hitView) bool {
	for i := range hits {
		if hits[i].Keeps(fieldSnippet) && hits[i].Snippet != "" {
			return true
		}
	}
	return false
}

// carriesText says whether the answer's hits carry the passage: a projection
// that keeps text — or no projection at all, the whole hit.
func carriesText(hits []hitView) bool {
	for i := range hits {
		if hits[i].Keeps(fieldText) {
			return true
		}
	}
	return false
}

// cutMarker ends a shortened text, saying how many bytes were left out.
func cutMarker(left int) string { return fmt.Sprintf(" …(+%d bytes)", left) }

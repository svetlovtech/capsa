package mcp

import (
	"context"
	"fmt"
	"strings"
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
	Query string `json:"query"`
	// Queries is several searches in one call, one to five: the choosing arguments apply to each, and the
	// answer groups the hits by query. query and queries together is refused.
	Queries []string `json:"queries"`
	Bundle  string   `json:"bundle"`
	Type    string   `json:"type"`
	Tags    []string `json:"tags"`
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
	// Facets asks for the counts of the candidates by type and by the first folder of their path beside the hits.
	Facets bool `json:"facets"`
}

func (s *Server) search(ctx context.Context, _ *gomcp.CallToolRequest, in searchInput) (*gomcp.CallToolResult, searchOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out searchOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	if len(in.Queries) > 0 {
		if in.Query != "" {
			return invalid("memory_search", "query and queries: one of them, never both"), out, nil
		}
		res = s.searchGroups(ctx, tok, &in, &out)
		if res != nil {
			return res, out, nil
		}
		return nil, out, nil
	}
	if in.Query == "" {
		return invalid("memory_search", "query or queries: one of them"), out, nil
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
	// The projection shrinks each hit before the budget is applied: more
	// hits fit, and a hit cut by the budget keeps the keys it was asked for.
	s.fitSearch(&out)
	return nil, out, nil
}

// searchGroups answers several queries in one call: one search a query, the choosing arguments read once
// and applied to each; the groups stand in the queries' order, the budget cuts the last hits of the last
// groups first, and every query is a search of its own — its row in the query log, its count of a show.
// The answer's own hits are empty: each group carries what one search's answer carries. A refusal comes
// before any search is made.
func (s *Server) searchGroups(ctx context.Context, tok *store.Token, in *searchInput, out *searchOutput) *gomcp.CallToolResult {
	for _, text := range in.Queries {
		if strings.TrimSpace(text) == "" {
			return invalid("memory_search", "queries: a query is nothing but space")
		}
	}
	one := *in
	one.Query, one.Queries = in.Queries[0], nil
	q, res := searchQuery("memory_search", &one, searchLimit(in.Limit))
	if res != nil {
		return res
	}
	out.Hits = []hitView{}
	out.Groups = make([]searchshape.Group, 0, len(in.Queries))
	for _, text := range in.Queries {
		q.Text = text
		r, err := s.svc.Search(ctx, tok, q)
		if err != nil {
			return fail("memory_search", err)
		}
		one := shapedSearch(r, in.Fields, in.Bundle)
		out.Groups = append(out.Groups, searchshape.GroupOf(text, &one))
	}
	s.fitGroups(out)
	return nil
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
		Where: in.Where, Facets: in.Facets,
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

// fitSearch brings a one-query answer within the byte budget: its hits are fitted as one list (fitHitLists)
// inside the answer, and hits_dropped counts what went.
func (s *Server) fitSearch(out *searchOutput) {
	if s.fits(out) {
		return
	}
	out.Truncated = true
	whole := *out
	out.Hits = s.fitHitLists(out.Hits, func(hits []hitView) any {
		c := whole
		c.Hits = hits
		return &c
	})
	out.HitsDropped = len(whole.Hits) - len(out.Hits)
}

// fitHitLists fits a search's hits under the byte budget: build makes the answer around the hits it is
// given — the one answer of a search, or the groups of several — and is asked whether it fits. First
// every chunk text is shortened, all to the same number of bytes, so every hit stays with its path and
// score; then the snippets of a listing are clipped, all to one cap of characters, never under one; then
// hits go from the end. A shortened text ends with a marker saying how many bytes were left out, so a
// cut is never read for the end of a chunk.
func (s *Server) fitHitLists(hits []hitView, build func([]hitView) any) []hitView {
	fits := func(hits []hitView) bool { return s.fits(build(hits)) }
	if fits(hits) {
		return hits
	}
	if carriesText(hits) {
		longest := 0
		for i := range hits {
			longest = max(longest, len(hits[i].Text))
		}
		shortened := func(n int) []hitView {
			c := append([]hitView(nil), hits...)
			for i := range c {
				if left := len(c[i].Text) - n; left > 0 {
					c[i].Text = cutMarker(left)
				}
			}
			return c
		}
		// The longest cap that fits: the answer only grows with it.
		lo, hi := 0, longest
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if fits(shortened(mid)) {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		hits = shortened(lo)
		if fits(hits) {
			return hits
		}
	}
	// A listing over the budget loses its snippets' length before its hits: every snippet longer than one cap
	// in characters is clipped to it, all to the same cap — the longest that fits, so a hit that has room
	// keeps its two hundred — and a clipped snippet ends with an ellipsis, as a cut one does. The cap is never
	// under one character: a hit keeps its key.
	if carriesSnippet(hits) {
		longest := 0
		for i := range hits {
			longest = max(longest, utf8.RuneCountInString(hits[i].Snippet))
		}
		shortened := func(n int) []hitView {
			c := append([]hitView(nil), hits...)
			for i := range c {
				if utf8.RuneCountInString(c[i].Snippet) > n {
					c[i].Snippet = service.ClipSnippet(c[i].Snippet, n)
				}
			}
			return c
		}
		// The longest cap that fits, read from the largest down to one: a clip's size does not grow with its
		// cap — a cut text ends in an ellipsis of three bytes and a whole one does not — so a search by halves
		// could step over the cap that fits and cut more than the budget asks. At most SnippetMaxRunes
		// candidates, and the first that fits ends the search.
		capThatFits := 1
		for n := longest; n >= 1; n-- {
			if fits(shortened(n)) {
				capThatFits = n
				break
			}
		}
		hits = shortened(capThatFits)
		if fits(hits) {
			return hits
		}
	}
	return fitRows(s, hits, build)
}

// fitGroups brings an answer of several queries within one byte budget: every group's hits are fitted as
// one list, in the groups' order, so the last hits of the last groups go first and no group loses a hit
// while one behind it keeps one. Each group's own truncated and hits_dropped say what went of it.
func (s *Server) fitGroups(out *searchOutput) {
	if s.fits(out) {
		return
	}
	out.Truncated = true
	whole := make([][]hitView, len(out.Groups))
	flat := []hitView{}
	for g := range out.Groups {
		whole[g] = out.Groups[g].Hits
		flat = append(flat, out.Groups[g].Hits...)
	}
	// settle hands the hits back to the groups — each a prefix of its own, as long as what is left allows —
	// and says of each what went: the count of its dropped hits, and whether it was cut at all. It runs inside
	// the build the budget measures, so what it writes is within the budget too.
	settle := func(groups []searchshape.Group, hits []hitView) []searchshape.Group {
		for g := range groups {
			n := min(len(hits), len(whole[g]))
			groups[g].Hits, hits = hits[:n], hits[n:]
			groups[g].HitsDropped = len(whole[g]) - n
			groups[g].Truncated = groups[g].HitsDropped > 0 || shortenedHits(whole[g], groups[g].Hits)
		}
		return groups
	}
	kept := s.fitHitLists(flat, func(hits []hitView) any {
		c := *out
		c.Groups = settle(append([]searchshape.Group(nil), out.Groups...), hits)
		return &c
	})
	settle(out.Groups, kept)
}

// shortenedHits says whether the hits a group kept were cut shorter than they came: a text or a snippet
// of one differs from the original.
func shortenedHits(whole, kept []hitView) bool {
	for i := range kept {
		if kept[i].Text != whole[i].Text || kept[i].Snippet != whole[i].Snippet {
			return true
		}
	}
	return false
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

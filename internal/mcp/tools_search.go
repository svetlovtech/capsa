package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/searchshape"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

type hitView = searchshape.Hit

// searchOutput is memory_search's answer: the shaped search and, when open asked for them, the
// documents of its first hits — each what one call of memory_get answers for the path.
type searchOutput struct {
	searchshape.Output
	// Documents are the documents of the first hits, in the hits' order, as open asked for them: each
	// what memory_get answers for the path — whole, or from its start to open_bytes, then truncated
	// with next_offset — and one that could not be read with error, as an entry of memory_get's list
	// does. A hit whose document stands here carries opened. Absent when nothing was opened and when
	// the byte budget left no document.
	Documents []documentOutput `json:"documents,omitzero"`
	// docs are the reads behind Documents, one for one — a nil read behind an entry with an error —
	// and mark is where the journal's keys stood before the first was read: for the budget's cut and
	// the count of the openings. Never encoded.
	docs  []openDoc
	mark  int
	count bool // the documents were read: their openings wait for the answer to be final
}

// openDoc is a hit's document as open read it: the hit's place among the hits, and its read — nil
// when the document could not be read and the entry stands with error.
type openDoc struct {
	hit int
	d   *readDoc
}

// maxSearchOpen is how many hits memory_search opens at the most.
const maxSearchOpen = 5

// defaultOpenBytes is the most content bytes an opened document carries when open_bytes is not given.
const defaultOpenBytes = 4000

// minOpenBytes is the least a document is cut to before one is left out: when even this cap stands
// nowhere, the documents go from the end — the lowest-ranked opened hit's first. It is a floor
// under open_bytes alone: a call that asked for fewer bytes is never cut wider than it asked.
const minOpenBytes = 256

type searchInput struct {
	Query string `json:"query"`
	// Queries is several searches in one call, one to five: the choosing arguments apply to each, and the
	// answer groups the hits by query. query and queries together is refused, and open beside queries:
	// a group answers hits, never documents.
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
	// Open is how many of the first hits come with their documents, under documents: 0, the default,
	// none — the answer is the search's alone.
	Open int `json:"open"`
	// OpenBytes is the most content bytes an opened document carries, from its start; 0 is
	// defaultOpenBytes. A longer document is a window: truncated, with next_offset.
	OpenBytes int `json:"open_bytes"`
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
		// A group answers hits and no documents: open would be dropped here, not answered.
		if in.Open > 0 {
			return invalid("memory_search", "open stands with query alone, never with queries: a group answers hits and no documents — ask one query with open, or read the groups' paths with memory_get"), out, nil
		}
		res = s.searchGroups(ctx, tok, &in, &out)
		if res != nil {
			return res, out, nil
		}
		return nil, out, nil
	}
	if in.Open < 0 || in.Open > maxSearchOpen {
		return invalid("memory_search", "open: 0 to %d", maxSearchOpen), out, nil
	}
	if in.Query == "" {
		return invalid("memory_search", "query or queries: one of them"), out, nil
	}
	q, res := searchQuery("memory_search", &in, searchLimit(in.Limit))
	if res != nil {
		return res, out, nil
	}
	q.Unlogged = inspected(ctx)
	r, err := s.svc.Search(ctx, tok, q)
	if err != nil {
		return fail("memory_search", err), out, nil
	}
	out = shapedSearch(r, in.Fields, in.Bundle)
	out.NearPrefixes = s.nearPrefixes(ctx, tok, in.Bundle, in.PathPrefix, len(out.Hits) == 0)
	// The documents are read before the budget is applied, whole to open_bytes: the budget cuts them
	// after it has cut the passage and the snippets — a hit's own bytes go first, the best hits stay.
	if in.Open > 0 && len(out.Hits) > 0 {
		if res := s.openDocuments(ctx, tok, &out, &in); res != nil {
			return res, out, nil
		}
	}
	// The projection shrinks each hit before the budget is applied: more
	// hits fit, and a hit cut by the budget keeps the keys it was asked for.
	s.fitSearch(&out)
	s.countOpened(ctx, &out)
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
	q.Unlogged = inspected(ctx)
	out.Hits = []hitView{}
	out.Groups = make([]searchshape.Group, 0, len(in.Queries))
	// empty says no query found a path under the prefix: a hit proves the prefix, and the store would name
	// nothing then.
	empty := true
	for _, text := range in.Queries {
		q.Text = text
		r, err := s.svc.Search(ctx, tok, q)
		if err != nil {
			return fail("memory_search", err)
		}
		one := shapedSearch(r, in.Fields, in.Bundle)
		empty = empty && len(one.Hits) == 0
		out.Groups = append(out.Groups, searchshape.GroupOf(text, &one.Output))
	}
	// The hint is asked as one search asks it, and stands once at the answer's top: the prefix is the call's,
	// and every search read it.
	out.NearPrefixes = s.nearPrefixes(ctx, tok, in.Bundle, in.PathPrefix, empty)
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
	return searchOutput{Output: searchshape.Answer(r, fields, bundle)}
}

// openDocuments reads the first open hits' documents through the one reader of a document —
// memory_get's read, to the bytes open_bytes names — and stands them under documents, in the hits'
// order, each hit marked opened: an agent does not read the path again. A document that could not be
// read — gone between the search and the read — stands with error, as an entry of memory_get's list
// does, and its hit is not opened; an error of the bundle's or the server's is the call's. The
// openings are not counted here: countOpened counts them for the documents the budget leaves.
func (s *Server) openDocuments(ctx context.Context, tok *store.Token, out *searchOutput, in *searchInput) *gomcp.CallToolResult {
	n := min(in.Open, len(out.Hits))
	openBytes := in.OpenBytes
	if openBytes <= 0 {
		openBytes = defaultOpenBytes
	}
	out.Documents = make([]documentOutput, 0, n)
	out.docs = make([]openDoc, 0, n)
	out.mark, out.count = readMark(ctx), true
	for i := range n {
		h := &out.Hits[i]
		bundle := h.Bundle
		if bundle == "" {
			bundle = in.Bundle
		}
		mark := readMark(ctx)
		one := getInput{Bundle: bundle, Path: h.Path, Limit: openBytes, Inspect: inspected(ctx)}
		d, res, err := s.readDocument(ctx, tok, &one, false) // one call with the path and the limit: every key, as memory_get answers it
		if err != nil && !refusedRead(err) {
			return fail("memory_search", err)
		}
		if res != nil {
			readSince(ctx, mark) // an entry with an error and no document
			out.Documents = append(out.Documents, documentOutput{Bundle: bundle, Path: h.Path, Error: resText(res)})
			out.docs = append(out.docs, openDoc{hit: i})
			continue
		}
		s.measureRead(ctx, &one, d)
		whole := answer(s, s.opts.MaxResultBytes, d)
		out.Documents = append(out.Documents, newDocument(&whole))
		out.docs = append(out.docs, openDoc{hit: i, d: d})
		h.Opened = true
	}
	return nil
}

// countOpened counts the opening of every opened document the answer keeps, once the answer is
// final — as memory_get's list counts its entries: a document the budget left out counts nothing,
// and the journal's row names the documents the answer holds alone. Each document then answers its
// reads as its opening left them; measured as it will stand, they are never wider — but for an
// opening another call counted in between: then the reads are left out together, and the answer
// stands within its budget.
func (s *Server) countOpened(ctx context.Context, out *searchOutput) {
	if !out.count {
		return
	}
	standing := 0
	for _, doc := range out.docs {
		if doc.d != nil {
			standing++
		}
	}
	readSince(ctx, out.mark+standing)
	look := inspected(ctx) // a transport of a measurement's: the opening is counted nowhere, the bookkeeping ends the same
	for i, doc := range out.docs {
		if doc.d != nil {
			if !look {
				s.svc.Opened(ctx, doc.d.view)
			}
			out.Documents[i].Reads = doc.d.view.Reads
		}
	}
	if standing > 0 && !s.fits(out) {
		for i, doc := range out.docs {
			if doc.d != nil {
				out.Documents[i].Reads = nil
			}
		}
	}
	out.docs, out.mark, out.count = nil, 0, false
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

// fitSearch brings a one-query answer within the byte budget: the hints of a wrong prefix go first, whole from
// the end (fitNearPrefixes); then the passage texts, then the snippets — the two stages shortenHitLists runs —;
// then the opened documents give way before a hit does — the best hits stay —, and hits go from the end,
// counted in hits_dropped. A shortened text ends with a marker saying how many bytes were left out, so a cut
// is never read for the end of a chunk.
func (s *Server) fitSearch(out *searchOutput) {
	if s.fits(out) {
		return
	}
	out.Truncated = true
	if s.fitNearPrefixes(out) {
		return
	}
	hits, done := s.shortenHitLists(out.Hits, func(short []hitView) bool {
		c := *out
		c.Hits = short
		return s.fits(&c)
	})
	out.Hits = hits
	if done {
		return
	}
	// The opened documents give way before a hit does: the best hits stay.
	if len(out.Documents) > 0 {
		s.fitDocuments(out)
		if s.fits(out) {
			return
		}
	}
	kept := fitRows(s, out.Hits, func(rows []hitView) any {
		c := *out
		c.Hits = rows
		c.Documents, c.docs = documentsWithin(out.Documents, out.docs, len(rows))
		return &c
	})
	// A hit that went takes its document with it: opened is said of a document alone that stands in the answer.
	out.Documents, out.docs = documentsWithin(out.Documents, out.docs, len(kept))
	out.HitsDropped = len(out.Hits) - len(kept)
	out.Hits = kept
}

// fitHitLists fits a search's hits under the byte budget: build makes the answer around the hits it is
// given — the one answer of a search, or the groups of several — and is asked whether it fits. First
// every chunk text is shortened, all to the same number of bytes, so every hit stays with its path and
// score; then the snippets of a listing are clipped, all to one cap of characters, never under one; then
// hits go from the end. A shortened text ends with a marker saying how many bytes were left out, so a
// cut is never read for the end of a chunk.
func (s *Server) fitHitLists(hits []hitView, build func([]hitView) any) []hitView {
	fits := func(hits []hitView) bool { return s.fits(build(hits)) }
	hits, done := s.shortenHitLists(hits, fits)
	if done {
		return hits
	}
	return fitRows(s, hits, build)
}

// shortenHitLists makes a list of hits fit by the bytes of its own: every chunk text is shortened, all
// to one number of bytes, so every hit stays with its path and score; then the snippets of a listing are
// clipped, all to one cap of characters, never under one — a clipped snippet ends with an ellipsis, as a
// cut one does. It answers the list as it stands and whether it fits; false says the hits go next. The
// predicate is asked with a candidate; the list stands as it came when it fit already.
func (s *Server) shortenHitLists(hits []hitView, fits func([]hitView) bool) ([]hitView, bool) {
	if fits(hits) {
		return hits, true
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
			return hits, true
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
			return hits, true
		}
	}
	return hits, false
}

// fitGroups brings an answer of several queries within one byte budget: the hints of a wrong prefix go first,
// whole from the end (fitNearPrefixes); then every group's hits are fitted as one list, in the groups' order,
// so the last hits of the last groups go first and no group loses a hit while one behind it keeps one. Each
// group's own truncated and hits_dropped say what went of it.
func (s *Server) fitGroups(out *searchOutput) {
	if s.fits(out) {
		return
	}
	out.Truncated = true
	if s.fitNearPrefixes(out) {
		return
	}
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

// fitDocuments brings the opened documents within what the byte budget leaves, and nothing of a hit
// is given for them. They are cut first, all to one cap of content bytes — the longest that fits and
// never under minOpenBytes where open_bytes asked for more — so every opened hit keeps the start of
// its document with the way on (truncated, next_offset). The cap is never over open_bytes: a call
// that asked for less than minOpenBytes is cut no wider than it asked. When even that cap stands
// nowhere, the documents go from the end: the lowest-ranked opened hit's first, those that stay cut
// to that cap — and its hit is not opened. The measurements are made on copies: opened leaves a hit
// only once the answer is final.
func (s *Server) fitDocuments(out *searchOutput) {
	capped := func(n int) *searchOutput {
		c := *out
		c.Documents = slices.Clone(out.Documents)
		for i := range c.docs {
			if c.docs[i].d != nil {
				c.Documents[i] = s.cutDocument(c.docs[i].d, n)
			}
		}
		return &c
	}
	hi, ends := 0, []int{}
	for _, doc := range out.docs {
		if doc.d != nil {
			hi = max(hi, doc.d.limit)
			ends = append(ends, len(doc.d.text)-doc.d.offset)
		}
	}
	// The least cap: minOpenBytes, or open_bytes where the call asked for fewer bytes — every
	// document was opened to one limit, hi. The fitting only ever cuts.
	leastCap := min(minOpenBytes, hi)
	fits := func(n int) bool { return s.fits(capped(n)) }
	if best := longestCap(fits, leastCap, hi, ends); best > 0 {
		*out = *capped(best)
		return
	}
	least := capped(leastCap)
	// A hit whose document went is measured without its mark, as it will be answered: the candidate's
	// hits are a copy, and the marks are cleared for good once the list is final.
	kept := fitRows(s, least.Documents, func(rows []documentOutput) any {
		c := *least
		c.Documents = rows
		c.Hits = slices.Clone(out.Hits)
		unmarked(c.Hits, out.docs, len(rows))
		return &c
	})
	unmarked(out.Hits, out.docs, len(kept))
	out.Documents, out.docs = least.Documents[:len(kept)], out.docs[:len(kept)]
	if len(kept) == 0 {
		out.Documents, out.docs = nil, nil
	}
}

// unmarked takes opened off every hit whose read stands at or after keep among the docs: opened is
// said of a document alone that stands in the answer.
func unmarked(hits []hitView, docs []openDoc, keep int) {
	for i, doc := range docs {
		if doc.d != nil && i >= keep {
			hits[doc.hit].Opened = false
		}
	}
}

// longestCap is the longest cap from lo to hi under which the answer fits the byte budget — fits is
// the answer with every document cut to the cap — and 0 when none does. The answer's size grows with
// the cap but at one step: at a document's end its window's keys go (next_offset, content_bytes), and
// the answer is smaller there than a byte before. ends, the documents' lengths, part the range into
// stretches on which the size only grows: from lo to the first end less a byte, then from each end to
// the next one less a byte, the last to hi. They are searched from the longest cap down, and the
// first with a fitting cap holds the longest one.
func longestCap(fits func(n int) bool, lo, hi int, ends []int) int {
	slices.Sort(ends)
	top := hi
	for _, end := range slices.Backward(ends) {
		if end <= lo {
			break
		}
		if end > top {
			continue
		}
		if n := capWithin(fits, end, top); n > 0 {
			return n
		}
		top = end - 1
	}
	return capWithin(fits, lo, top)
}

// capWithin is the longest cap from lo to hi under which the answer fits — 0 when none does — on a
// stretch where its size only grows with the cap.
func capWithin(fits func(n int) bool, lo, hi int) int {
	best := 0
	for lo <= hi {
		mid := (lo + hi) / 2
		if fits(mid) {
			best, lo = mid, mid+1
		} else {
			hi = mid - 1
		}
	}
	return best
}

// cutDocument is a hit's document cut to n content bytes from its start, as one call of memory_get
// with that limit answers it.
func (s *Server) cutDocument(d *readDoc, n int) documentOutput {
	one := *d
	one.limit = n
	c := answer(s, s.opts.MaxResultBytes, &one)
	return newDocument(&c)
}

// documentsWithin is the documents — with their reads, one for one — that belong to a hit among the
// first hits of the answer.
func documentsWithin(documents []documentOutput, docs []openDoc, hits int) ([]documentOutput, []openDoc) {
	kept := make([]documentOutput, 0, len(documents))
	reads := make([]openDoc, 0, len(docs))
	for i, doc := range docs {
		if doc.hit < hits {
			kept = append(kept, documents[i])
			reads = append(reads, doc)
		}
	}
	if len(kept) == 0 {
		return nil, nil
	}
	return kept, reads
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

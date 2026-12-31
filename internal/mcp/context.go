package mcp

// memory_context: a context pack for a query. One call answers what an agent otherwise assembles from
// a search and a read of each hit — the hits in the search's order, each as the search's listing
// answers it with the passage the search matched, its keys chosen by fields — and, when hops asks,
// its neighbours along the links — within the byte budget asked for, bounded by the server's. The pack
// adds no model and no re-ranking of its own — a configured reranker orders the search's hits as it
// does for memory_search — and nothing in it is ranked again: a neighbour is listed, never searched.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The pack's own arguments and their bounds: the hits it holds, the bytes of a passage and the hops
// of the links. A hop holds at most maxPackNeighbors neighbours.
//
// The neighbours are asked for: five documents of a pack weighed more than twice a search of twenty
// listing hits, and the neighbours with the metadata were its weight, not the passages — so the
// default walks no link (2026-12-31; the kept answers of the pack, context_kept_test.go).
const (
	defaultContextLimit = 5
	maxContextLimit     = 20
	defaultPassageBytes = 800
	defaultContextHops  = 0
	maxContextHops      = 2
	maxPackNeighbors    = 20
)

var contextTool = &gomcp.Tool{
	Name:  "memory_context",
	Title: "Read a search's hits",
	Description: "When a search's hits must be read at once, answer a context pack: " +
		"each with its passage; fields picks the keys; hops the neighbours (none by default). " +
		"No model and no re-ranking of its own: a configured reranker orders the hits as for memory_search; a neighbour is listed, never searched.",
	Annotations: &readOnly,
	InputSchema: contextSchema(),
}

// contextInput is memory_context's input: the search's choosing arguments, embedded as memory_search
// takes them, and the pack's own. The pack's limit is its own — the hits it holds — and it shadows the
// search's. fields is the search's argument as the pack carries it: the listing's keys of each document,
// its default the search's own. passage_bytes and hops are pointers: 0 is asked of each, and absent is
// the default.
type contextInput struct {
	searchInput
	Limit        int  `json:"limit"`
	PassageBytes *int `json:"passage_bytes"`
	Hops         *int `json:"hops"`
	// Inspect is a look, not a use: no show is counted, the query log keeps no row and the journal
	// none.
	Inspect bool `json:"inspect"`
}

// packOptions is what a call asks of the pack: its limit, the bytes of a passage, the hops — each the
// default when absent — and the keys a document keeps.
type packOptions struct {
	limit, passageBytes, hops int
	keep                      map[string]bool
}

// options reads the call's four: a limit of 0 is the default (the schema refuses the others), and a
// passage of 0 bytes and 0 hops are asked, not defaulted.
func (in *contextInput) options() packOptions {
	o := packOptions{limit: in.Limit, passageBytes: defaultPassageBytes, hops: defaultContextHops, keep: packKeep(in.Fields, in.Bundle)}
	if o.limit <= 0 {
		o.limit = defaultContextLimit
	}
	if in.PassageBytes != nil {
		o.passageBytes = *in.PassageBytes
	}
	if in.Hops != nil {
		o.hops = *in.Hops
	}
	return o
}

// fieldBundle is a hit's base, as the search's answer carries it where the search named none.
const fieldBundle = "bundle"

// The pack's own two keys beside a document's listing's: fields names neither — the passage is by
// passage_bytes, the neighbours by hops — and a document keeps them always.
const (
	fieldPassage   = "passage"
	fieldNeighbors = "neighbors"
)

// packKeep is what a document keeps of a hit's keys: the listing's keys fields names, and none asked
// for, the search's default set — as a search's answer without fields, its bundle where the search
// named none — and beside them always the pack's own two.
func packKeep(fields []string, bundle string) map[string]bool {
	keep := projection(defaultKeys)
	if len(fields) > 0 {
		keep = projection(fields)
	} else if bundle == "" {
		keep[fieldBundle] = true
	}
	keep[fieldPassage], keep[fieldNeighbors] = true, true
	return keep
}

// documentView is one entry of a pack: a hit as the search's listing answers it — every key of the
// search's hit but the passage, in its order, those fields keeps written — beside the passage and the
// neighbours. The fields are declared here and not embedded: a document carries two keys of its own
// after the listing's.
type documentView struct {
	Bundle      string   `json:"bundle"`
	Path        string   `json:"path"`
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Status      string   `json:"status"`
	TrustTier   string   `json:"trust_tier"`
	Stale       bool     `json:"stale"`
	Heading     string   `json:"heading,omitempty"`
	Score       float32  `json:"score"`
	Version     int      `json:"version"`
	Snippet     string   `json:"snippet"`
	Links       int      `json:"links"`
	Tags        []string `json:"tags"`
	Updated     string   `json:"updated"`
	// Passage is the text of the chunk the search matched, to passage_bytes; a cut one ends with a
	// marker saying how many bytes of the chunk were left out. Absent when 0 was asked, when the chunk
	// is empty, or when the byte budget left it no byte.
	Passage string `json:"passage,omitzero"`
	// Neighbors are the concept's along the links, to the hops asked: the nearest first, as memory_links
	// orders them. Absent when 0 was asked; an empty list when the concept has none.
	Neighbors []packNeighbor `json:"neighbors,omitzero"`
	// keep is the projection of the listing's keys the document was asked for; nil keeps every key.
	keep map[string]bool
}

// packDocumentKeys is a document's keys as it is written: the listing's, then the pack's own two, in that
// order.
var packDocumentKeys = append(slices.Clone(listingKeys), fieldPassage, fieldNeighbors)

// MarshalJSON is the document whole — when no projection was asked — or only the listing's keys fields
// named, the passage and the neighbours always beside.
func (d documentView) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value, as the answer holds them
	return project(documentJSON(d), packDocumentKeys, d.keep)
}

// documentJSON is a documentView as encoding/json reads its fields: the same type without the
// MarshalJSON above, which would answer again.
type documentJSON documentView

// packNeighbor is a neighbour of a pack's document, as memory_get names one — its path, title and type,
// the link's kind and whether it leaves the document — with the hop it was reached by and, on the
// second, the path of the first-hop neighbour it was reached through.
type packNeighbor struct {
	neighborView
	Hops int    `json:"hops"`
	Via  string `json:"via,omitzero"`
}

// contextOutput is memory_context's answer: the documents in the search's order, the search's own words
// of its order, and the budget's — what was cut and what was dropped.
type contextOutput struct {
	Mode          string         `json:"mode"`
	Documents     []documentView `json:"documents"`
	LowConfidence bool           `json:"low_confidence"`
	Fallback      string         `json:"fallback_reason,omitempty"`
	Similar       string         `json:"fallback,omitempty"`
	Reranker      string         `json:"reranker,omitempty"`
	// Truncated says a passage was cut, a neighbour or an entry left out: anything the byte budget took.
	Truncated bool `json:"truncated,omitempty"`
	// Dropped is how many entries the byte budget left out, from the end of the search's order;
	// DroppedPaths names them in that order.
	Dropped      int      `json:"dropped,omitempty"`
	DroppedPaths []string `json:"dropped_paths,omitzero"`
	// Filtered is how many candidates the stale filter took out before the answer was chosen.
	Filtered int `json:"filtered,omitempty"`
	// QueryRunes is how many characters the query had when it was over the bound and was searched as
	// its first ones; absent when it was searched whole.
	QueryRunes int `json:"query_runes,omitempty"`
}

// pack is memory_context's handler: the search as memory_search makes it — the same arguments, the
// same order, its hits counted as its — and each hit read beside it, the passage from the hit and the
// neighbours from the links. An inspected call is a look: no show, no row anywhere — not even when its
// arguments are refused, a scope's refusal aside.
func (s *Server) pack(ctx context.Context, _ *gomcp.CallToolRequest, in contextInput) (*gomcp.CallToolResult, contextOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out contextOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	in.Inspect = in.Inspect || inspected(ctx) // a transport of a measurement's: every call is a look
	if in.Inspect {
		markUnjournaled(ctx) // after the scope's gate: its refusal is a row, an inspected call leaves none
	}
	o := in.options()
	q, res := searchQuery(contextTool.Name, &in.searchInput, o.limit)
	if res != nil {
		return res, out, nil
	}
	if in.Inspect {
		q.Unlogged = true
	}
	r, err := s.svc.Search(ctx, tok, q)
	if err != nil {
		return fail(contextTool.Name, err), out, nil
	}
	out, err = s.contextPack(ctx, tok, r, o)
	if err != nil {
		return fail(contextTool.Name, err), out, nil
	}
	s.fitContext(&out, chunkTexts(r.Hits), o.passageBytes)
	return nil, out, nil
}

// chunkTexts are the texts of the search's hits, in their order: what the pack's passages are cut from.
func chunkTexts(hits []service.Hit) []string {
	out := make([]string, 0, len(hits))
	for i := range hits {
		out = append(out, hits[i].Text)
	}
	return out
}

// contextPack is the pack as the service's answer makes it, before the byte budget: one entry per hit,
// in the search's order — the hit as the listing answers it, with its passage and its neighbours. A
// read of the links that fails, but for a concept that is gone, fails the call.
func (s *Server) contextPack(ctx context.Context, tok *store.Token, r *service.Result, o packOptions) (contextOutput, error) {
	out := contextOutput{Mode: r.Mode, Documents: make([]documentView, 0, len(r.Hits)), LowConfidence: r.LowConfidence,
		Fallback: r.Fallback, Similar: r.Similar, Reranker: r.Reranker, Filtered: r.Filtered, QueryRunes: r.QueryRunes}
	hits := hitViews(r.Hits, projection(listingKeys))
	for i := range hits {
		d := documentOf(&hits[i])
		d.keep = o.keep
		if o.passageBytes > 0 {
			d.Passage = packPassage(hits[i].Text, o.passageBytes)
		}
		if o.hops > 0 {
			neighbors, err := s.packNeighbors(ctx, tok, d.Bundle, d.Path, o.hops)
			if err != nil {
				return out, err
			}
			d.Neighbors = neighbors
		}
		out.Documents = append(out.Documents, d)
	}
	return out, nil
}

// documentOf is a hit as a pack's entry stands before its passage and its neighbours: the listing's
// keys, in the listing's order, as the search's answer encodes them.
func documentOf(h *hitView) documentView {
	return documentView{Bundle: h.Bundle, Path: h.Path, Type: h.Type, Title: h.Title, Description: h.Description, Status: h.Status,
		TrustTier: h.TrustTier, Stale: h.Stale, Heading: h.Heading, Score: h.Score, Version: h.Version, Snippet: h.Snippet,
		Links: h.Links, Tags: h.Tags, Updated: h.Updated}
}

// packPassage is a hit's passage to the bytes asked: the chunk's text from its start, at most limit
// bytes and never through a character; a cut one ends with the marker saying how many bytes were left
// out. No bytes asked (0): none.
func packPassage(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(text) <= limit {
		return text
	}
	end := limit
	for end > 0 && !utf8.ValidString(text[:end]) {
		end--
	}
	return text[:end] + cutMarker(len(text)-end)
}

// packNeighbors lists the neighbours of a concept to the hops asked: the first hop's — as
// memory_links reads them, both ways, the nearest first — then, through each of them in that order,
// the second hop's; none twice and none of the first hop again, and a hop holds at most
// maxPackNeighbors. A concept that is gone has no links to read: it is walked around, not an error.
func (s *Server) packNeighbors(ctx context.Context, tok *store.Token, bundle, path string, hops int) ([]packNeighbor, error) {
	first, err := s.packLinks(ctx, tok, bundle, path)
	if err != nil {
		return nil, err
	}
	out := make([]packNeighbor, 0, len(first))
	seen := map[string]bool{path: true}
	for _, n := range first {
		if !seen[n.Path] {
			seen[n.Path] = true
			out = append(out, packNeighbor{neighborView: n, Hops: 1})
		}
	}
	if hops < maxContextHops {
		return out, nil
	}
	second := make([]packNeighbor, 0, maxPackNeighbors)
	for _, via := range out {
		if len(second) == maxPackNeighbors {
			break
		}
		links, err := s.packLinks(ctx, tok, bundle, via.Path)
		if err != nil {
			return nil, err
		}
		for _, n := range links {
			if len(second) == maxPackNeighbors || seen[n.Path] {
				continue
			}
			seen[n.Path] = true
			second = append(second, packNeighbor{neighborView: n, Hops: maxContextHops, Via: via.Path})
		}
	}
	return append(out, second...), nil
}

// packLinks is one hop's links as memory_links reads them — both ways, from the first, to
// maxPackNeighbors — with a title never empty.
func (s *Server) packLinks(ctx context.Context, tok *store.Token, bundle, path string) ([]neighborView, error) {
	page, err := s.svc.ConceptLinks(ctx, tok, bundle, path, store.LinksBoth, nil, maxPackNeighbors)
	if errors.Is(err, service.ErrNotFound) {
		return nil, nil // in the trash, or gone between the search and this read: nothing to list
	}
	if err != nil {
		return nil, fmt.Errorf("the links of %s: %w", path, err)
	}
	out := make([]neighborView, 0, len(page.Links))
	for _, n := range page.Links {
		out = append(out, neighborView{Path: n.Path, Title: titleOf(n.Title, n.Path), Type: n.Type, Kind: n.Kind, Out: n.Out})
	}
	return out, nil
}

// fitContext brings a pack within the byte budget, and nothing in it changes the entries' order. texts
// are the chunks of the entries, in their order, and passageBytes the bound the pack cut them by: a
// passage is cut from its chunk, never from a passage already cut, so its marker is written once, from
// the prefix kept, and counts the bytes of the chunk left out. The passages are cut first — all to
// one number of bytes, the largest that fits —; then the neighbours go, the last entry's first; then
// the entries themselves, from the end, counted in dropped and named in dropped_paths. A pack says
// truncated when anything was cut or dropped. The search's own figures are the caller's: they are
// never cut.
func (s *Server) fitContext(out *contextOutput, texts []string, passageBytes int) {
	if s.fits(out) {
		return
	}
	out.Truncated = true
	// whole is an entry's passage whole: its chunk to passage_bytes — the largest cap that leaves it as
	// it is.
	whole := make([]int, len(out.Documents))
	longest := 0
	for i := range whole {
		whole[i] = min(len(texts[i]), passageBytes)
		longest = max(longest, whole[i])
	}
	cutTo := func(n int) contextOutput {
		c := *out
		c.Documents = slices.Clone(out.Documents)
		for i := range c.Documents {
			c.Documents[i].Passage = packPassage(texts[i], min(n, passageBytes))
		}
		return c
	}
	// The largest cap that fits. A passage's size does not grow with its cap — a cut one ends in a
	// marker and a whole one does not — so a search by halves alone could step over a cap that fits and
	// cut more than the budget asks. The breakpoints are tried from the largest down: every whole length
	// and the byte below it, zero the last. Between two of them the answer only grows with the cap, and
	// there it is found by halves.
	points := []int{0}
	for _, w := range whole {
		if w > 0 {
			points = append(points, w, w-1)
		}
	}
	slices.Sort(points)
	points = slices.Compact(points)
	above := longest + 1 // the smallest cap known not to fit: none, past the largest
	capThatFits := 0
	for _, p := range slices.Backward(points) {
		if !s.fits(cutTo(p)) {
			above = p
			continue
		}
		// p fits and above does not: the largest cap that fits stands between them.
		lo, hi := p, above-1
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if s.fits(cutTo(mid)) {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		capThatFits = lo
		break
	}
	*out = cutTo(capThatFits)
	if s.fits(out) {
		return
	}
	for i := len(out.Documents) - 1; i >= 0; i-- {
		out.Documents[i].Neighbors = nil
		if s.fits(out) {
			return
		}
	}
	for len(out.Documents) > 0 {
		last := out.Documents[len(out.Documents)-1]
		out.Documents = out.Documents[:len(out.Documents)-1]
		out.Dropped++
		out.DroppedPaths = append(out.DroppedPaths, last.Path)
		if s.fits(out) {
			break
		}
	}
	// The entries went from the end: their paths are named in the search's order, and — when not even
	// an empty pack fits — cut from the last of them, dropped still saying how many went.
	slices.Reverse(out.DroppedPaths)
	for len(out.DroppedPaths) > 0 && !s.fits(out) {
		out.DroppedPaths = out.DroppedPaths[:len(out.DroppedPaths)-1]
	}
}

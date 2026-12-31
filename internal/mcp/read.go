package mcp

// memory_read: the passage of each named document that best meets a question. One call answers what an
// agent otherwise assembles from a read of each document a search named — from each, one chunk, cut to
// the bytes asked, within the byte budget. The chunk is the search's own candidate: the nearest to the
// query's vector, or — without a provider, or with the breaker open — the first of the words' order over
// the document's chunks, and fallback_reason says so as memory_search does. The tool adds no model and
// no ranking of its own: the service chooses, the door cuts.

import (
	"context"
	"encoding/json"
	"slices"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

var readTool = &gomcp.Tool{
	Name:  "memory_read",
	Title: "Read each document's best passage",
	Description: "When the documents are known and one fact is wanted from each, answer the passage of each that best meets a question: " +
		"paths names up to 20, one chunk each, by the vectors or by the words (fallback_reason says). No search across documents.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(readSchema),
}

// readInput is memory_read's input. passage_bytes is a pointer: 0 is asked (no passage), absent is the default.
type readInput struct {
	Bundle       string   `json:"bundle"`
	Paths        []string `json:"paths"`
	Query        string   `json:"query"`
	PassageBytes *int     `json:"passage_bytes"`
	Section      string   `json:"section"`
	// Inspect is a look, not a use: no opening is counted, the journal keeps no row.
	Inspect bool `json:"inspect"`
}

// readOutput is memory_read's answer: the documents in the order asked, the mode their chunks were chosen
// by, and the budget's — what was cut and what was dropped.
type readOutput struct {
	Mode      string                 `json:"mode"`
	Documents []service.ReadDocument `json:"documents"`
	Fallback  string                 `json:"fallback_reason,omitempty"`
	// QueryRunes is how many characters the query had when it was over the bound and was read as its
	// first ones; absent when it was read whole.
	QueryRunes int `json:"query_runes,omitzero"`
	// Truncated says a passage was cut or a document left out: anything the byte budget took. Dropped is
	// how many documents went, from the end of the order asked; DroppedPaths names them.
	Truncated    bool     `json:"truncated,omitempty"`
	Dropped      int      `json:"dropped,omitempty"`
	DroppedPaths []string `json:"dropped_paths,omitzero"`
}

// read is memory_read's handler: the service chooses each document's chunk, the passages are cut to the
// bytes asked, and the answer is brought within the byte budget. The documents the answer keeps are the
// reads: each is named in the journal's row, and an uninspected call counts each an opening — one that
// stands with an error, or that the budget dropped, was no read of it. An inspected call is a look: no
// opening is counted and the journal keeps no row — not even when its arguments are refused, a scope's
// refusal aside.
func (s *Server) read(ctx context.Context, _ *gomcp.CallToolRequest, in readInput) (*gomcp.CallToolResult, readOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out readOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	if in.Inspect {
		markUnjournaled(ctx) // after the scope's gate: its refusal is a row, an inspected call leaves none
	}
	if in.Section != "" && !notBlank(in.Section) {
		return invalid(readTool.Name, "section is a heading of the documents, as it is written"), out, nil
	}
	passageBytes := defaultPassageBytes
	if in.PassageBytes != nil {
		passageBytes = *in.PassageBytes
	}
	r, err := s.svc.ReadPassages(ctx, tok, &service.ReadRequest{Bundle: in.Bundle, Paths: in.Paths, Query: in.Query,
		PassageBytes: passageBytes, Section: in.Section})
	if err != nil {
		return fail(readTool.Name, err), out, nil
	}
	out.Mode, out.Fallback, out.QueryRunes, out.Documents = r.Mode, r.Fallback, r.QueryRunes, r.Documents
	texts := make([]string, len(r.Documents))
	for i := range r.Documents {
		texts[i] = r.Documents[i].Passage
	}
	s.fitRead(&out, texts, passageBytes)
	for i := range out.Documents {
		if out.Documents[i].Error != "" || r.Views[i] == nil {
			continue
		}
		readFound(ctx, r.Views[i])
	}
	if !in.Inspect {
		for i := range out.Documents {
			if out.Documents[i].Error == "" && r.Views[i] != nil {
				s.svc.CountOpened(ctx, r.Views[i])
			}
		}
	}
	return nil, out, nil
}

// fitRead cuts the passages to the bytes asked and brings the answer within the byte budget. texts are the
// chunks the passages are cut from, in the documents' order, so a passage is cut from its chunk, never
// from a passage already cut. Over the budget, the passages are cut first — all to one number of bytes,
// the largest that fits —; then the documents go, from the end, counted in dropped and named in dropped_paths.
// The answer says truncated when anything was cut by the budget or dropped. A passage's size does not grow
// with the cap — a cut one ends in a marker and a whole one does not — so the largest cap that fits is
// found as a pack's is: the breakpoints are tried from the largest down, every whole length and the byte
// below it, and between two of them, where the answer only grows with the cap, by halves.
func (s *Server) fitRead(out *readOutput, texts []string, passageBytes int) {
	cutTo := func(n int) readOutput {
		c := *out
		c.Documents = slices.Clone(out.Documents)
		for i := range c.Documents {
			c.Documents[i].Passage = packPassage(texts[i], n)
		}
		return c
	}
	*out = cutTo(passageBytes)
	if s.fits(out) {
		return
	}
	out.Truncated = true
	// whole is a passage whole: its chunk to passage_bytes — the largest cap that leaves it as it is.
	whole := make([]int, len(texts))
	longest := 0
	for i := range whole {
		whole[i] = min(len(texts[i]), passageBytes)
		longest = max(longest, whole[i])
	}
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
	for len(out.Documents) > 0 && !s.fits(out) {
		last := out.Documents[len(out.Documents)-1]
		out.Documents = out.Documents[:len(out.Documents)-1]
		out.Dropped++
		out.DroppedPaths = append(out.DroppedPaths, last.Path)
	}
	slices.Reverse(out.DroppedPaths) // the documents went from the end: their paths are named in the order asked
	for len(out.DroppedPaths) > 0 && !s.fits(out) {
		out.DroppedPaths = out.DroppedPaths[:len(out.DroppedPaths)-1]
	}
}

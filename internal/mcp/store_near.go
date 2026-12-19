package mcp

import (
	"context"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// nearBytes is how much of the byte budget a create's answer spends on
// near (a bound of encoded bytes): three hits of a path and a title, and the
// warning beside them. Over it the farthest go first and the nearest stay —
// a hit is never shortened — and truncated says one was dropped.
const nearBytes = 600

// nearUnreadReason is what near says when it could not be read: the concept
// is stored, and an error would read as a write that failed.
const nearUnreadReason = "the nearest concepts could not be read"

// nearDuplicateScore is the bound of a near-duplicate: a hit of a create's near whose score stands at it or
// closer is warned of. Near keeps three concepts whatever their scores, and the search's low bound (0.3) says
// weak, not near; a near-duplicate is one a reader would call the same document. A default, measured on nothing
// yet: a figure to measure on the eval in a later step. The score is read as the answer carries it — a cosine in
// the vector mode alone, with the key-term boost the vector search adds (at most 0.06); in the other modes the
// score is not on its scale, and no warning stands there.
const nearDuplicateScore = 0.85

// rerankSuffix closes the mode of an answer a reranker ordered (the service's own, spelled here: the mirror
// asks for none, and a mode that carries it is still the vector mode's).
const rerankSuffix = "+rerank"

// nearView is the concepts nearest to a concept memory_store just created, as its answer carries them
// beside the lint: the mode of the search that answered and why it fell back. truncated says the byte
// budget dropped a hit.
type nearView struct {
	Mode      string    `json:"mode"`
	Fallback  string    `json:"fallback_reason,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
	Related   []nearHit `json:"related"`
}

// nearHit is a concept the search answered: a way in — memory_get, or
// memory_search with fields brings the text — never the answer itself: no
// text, no heading, no description.
type nearHit struct {
	Path      string  `json:"path"`
	Type      string  `json:"type"`
	Title     string  `json:"title"`
	Status    string  `json:"status"`
	TrustTier string  `json:"trust_tier"`
	Score     float32 `json:"score"`
}

// storeWarning is what a create's answer says when concepts of its near stand at the bound of a near-duplicate
// or closer: a warning, never a refusal — the write is stored as it was, and the reader decides.
type storeWarning struct {
	// NearDuplicate is the concepts at the bound or closer, the nearest first: a way in and its score, nothing
	// else.
	NearDuplicate []nearDuplicate `json:"near_duplicate"`
	// Text is the sentence the answer speaks: how many stand near and what to do about it.
	Text string `json:"text"`
}

// nearDuplicate is one concept a create nearly repeated, as the warning names it.
type nearDuplicate struct {
	Path  string  `json:"path"`
	Score float32 `json:"score"`
}

// nearParts is the mirror of a create as its answer carries it: the view and the warning beside it, fitted
// to one bound.
type nearParts struct {
	Near    *nearView     `json:"near,omitempty"`
	Warning *storeWarning `json:"warning,omitempty"`
}

// storeNear is the mirror of a create: read after the write and never
// inside its request, fitted to its bound. A read that failed is not a
// failed write — the concept is stored: near says so and names nothing.
// Nil when the bundle holds nothing near and there is nothing to say.
func (s *Server) storeNear(ctx context.Context, tok *store.Token, v *service.ConceptView) (*nearView, *storeWarning) {
	n, err := s.svc.NearOf(ctx, tok, v.Bundle, v.Path)
	if err != nil {
		s.opts.Logger.Warn("capsa: the nearest concepts of a create were not read", "bundle", v.Bundle, "path", v.Path, "error", err)
		return &nearView{Fallback: nearUnreadReason, Related: []nearHit{}}, nil
	}
	view := nearViewOf(n)
	out, warning := fitNear(view, nearWarningOf(view), min(nearBytes, s.opts.MaxResultBytes))
	if len(out.Related) == 0 && out.Fallback == "" && !out.Truncated {
		return nil, nil
	}
	return out, warning
}

// nearViewOf is the service's near as the answer carries it.
func nearViewOf(n *service.Near) *nearView {
	v := &nearView{Mode: n.Mode, Fallback: n.Fallback, Related: make([]nearHit, 0, len(n.Related))}
	for i := range n.Related {
		h := &n.Related[i]
		v.Related = append(v.Related, nearHit{Path: h.Path, Type: h.Type, Title: h.Title, Status: h.Status, TrustTier: h.TrustTier, Score: h.Score})
	}
	return v
}

// nearWarningOf is the warning of a near: the concepts at the bound or closer, in the order of related — the
// nearest first — as ids and scores. In the vector mode alone: its score is the one the bound is written on.
// In the word mode, in the hybrid and in the fallbacks the score is not a cosine, and the answer carries no
// warning: the mode near already carries says why. Nil when nothing stands at the bound.
func nearWarningOf(n *nearView) *storeWarning {
	if mode, _ := strings.CutSuffix(n.Mode, rerankSuffix); mode != service.ModeVector {
		return nil
	}
	var dup []nearDuplicate
	for i := range n.Related {
		if n.Related[i].Score >= nearDuplicateScore {
			dup = append(dup, nearDuplicate{Path: n.Related[i].Path, Score: n.Related[i].Score})
		}
	}
	if len(dup) == 0 {
		return nil
	}
	return &storeWarning{NearDuplicate: dup, Text: nearDuplicateText(len(dup))}
}

// nearDuplicateText is the warning's sentence for n concepts at the bound or closer.
func nearDuplicateText(n int) string {
	bound := strconv.FormatFloat(nearDuplicateScore, 'f', -1, 64)
	if n == 1 {
		return "1 concept stands near this one at " + bound + " or closer: read it and update it instead of keeping a copy"
	}
	return strconv.Itoa(n) + " concepts stand near this one at " + bound + " or closer: read them and update one instead of keeping a copy"
}

// fitNear brings near and its warning within bound encoded bytes and says so
// with truncated when it dropped anything: the farthest hits go first, a hit
// is never shortened; the warning's own list goes after them, from its
// farthest, and its sentence stays.
func fitNear(n *nearView, w *storeWarning, bound int) (*nearView, *storeWarning) {
	size := func() int { return jsonBytes(nearParts{Near: n, Warning: w}) }
	if size() <= bound {
		return n, w
	}
	n.Truncated = true
	for len(n.Related) > 0 && size() > bound {
		n.Related = n.Related[:len(n.Related)-1]
	}
	if w == nil {
		return n, nil
	}
	for len(w.NearDuplicate) > 0 && size() > bound {
		w.NearDuplicate = w.NearDuplicate[:len(w.NearDuplicate)-1]
	}
	return n, w
}

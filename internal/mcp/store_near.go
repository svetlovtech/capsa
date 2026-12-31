package mcp

import (
	"context"
	"strconv"

	"github.com/svetlovtech/capsa/internal/searchshape"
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
// closer is warned of. The bound is on the cosine: the mirror's mode is the vector search's (service.NearOf),
// and a hit the vector leg placed carries the cosine it measured — never the boosted or the fused score.
// Near keeps three concepts whatever their scores, and the search's low bound (0.3) says weak, not near; a
// near-duplicate is one a reader would call the same document. The figure is a default, measured on nothing
// yet: a figure to measure on the eval in a later step. A hit that carries no cosine is not the vector
// leg's, and nothing is warned of it.
const nearDuplicateScore = 0.85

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
	// Cosine is the cosine the vector leg measured for the hit, when it placed it: Score is then this
	// number, one for the list and for the warning; nil when another leg answered, and Score the leg's own.
	Cosine *float32 `json:"-"`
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

// nearViewOf is the service's near as the answer carries it. The score of a hit the vector leg placed is
// the cosine it measured — the key-term tweak may have ordered the list, the cosine is shown, never above 1;
// a hit of the word answer's fallback keeps the word search's score. The order of the list is the search's.
func nearViewOf(n *service.Near) *nearView {
	v := &nearView{Mode: n.Mode, Fallback: n.Fallback, Related: make([]nearHit, 0, len(n.Related))}
	for i := range n.Related {
		h := &n.Related[i]
		hit := nearHit{Path: h.Path, Type: h.Type, Title: h.Title, Status: h.Status, TrustTier: h.TrustTier, Score: searchshape.TwoDecimals(h.Score)}
		if h.Cosine != nil {
			cosine := min(*h.Cosine, 1)
			hit.Score, hit.Cosine = searchshape.TwoDecimals(cosine), &cosine
		}
		v.Related = append(v.Related, hit)
	}
	return v
}

// nearWarningOf is the warning of a near: the concepts at the bound or closer, in the order of related — the
// nearest first — as ids and scores. A hit that carries a cosine is the vector leg's: the bound is on the pure
// cosine, and the warning's score is the same number. A hit with no cosine is another leg's, whose score is
// not on the bound's scale, and nothing is warned of it — the mode near carries says which leg answered.
// Nil when nothing stands at the bound.
func nearWarningOf(n *nearView) *storeWarning {
	var dup []nearDuplicate
	for i := range n.Related {
		if c := n.Related[i].Cosine; c != nil && *c >= nearDuplicateScore {
			dup = append(dup, nearDuplicate{Path: n.Related[i].Path, Score: searchshape.TwoDecimals(*c)})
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

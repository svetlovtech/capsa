package mcp

// The mirror of a create: the concepts nearest to the concept memory_store
// created, as its answer carries them beside the lint.

import (
	"context"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// nearBytes is how much of the byte budget a create's answer spends on
// near (a bound of encoded bytes): three hits of a path and a title. Over
// it the farthest go first and the nearest stay — a hit is never shortened
// — and truncated says one was dropped.
const nearBytes = 600

// nearUnreadReason is what near says when it could not be read: the concept
// is stored, and an error would read as a write that failed.
const nearUnreadReason = "the nearest concepts could not be read"

// nearView is the mirror of a create as the answer carries it: the mode of
// the search that answered and why it fell back, and the concepts nearest
// to the new one. truncated says the byte budget dropped a hit.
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

// storeNear is the mirror of a create: read after the write and never
// inside its request, fitted to its bound. A read that failed is not a
// failed write — the concept is stored: near says so and names nothing.
// Nil when the bundle holds nothing near and there is nothing to say.
func (s *Server) storeNear(ctx context.Context, tok *store.Token, v *service.ConceptView) *nearView {
	n, err := s.svc.NearOf(ctx, tok, v.Bundle, v.Path)
	if err != nil {
		s.opts.Logger.Warn("capsa: the nearest concepts of a create were not read", "bundle", v.Bundle, "path", v.Path, "error", err)
		return &nearView{Fallback: nearUnreadReason, Related: []nearHit{}}
	}
	out := fitNear(nearViewOf(n), min(nearBytes, s.opts.MaxResultBytes))
	if len(out.Related) == 0 && out.Fallback == "" && !out.Truncated {
		return nil
	}
	return out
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

// fitNear brings near within bound encoded bytes and says so with truncated
// when it dropped anything: the farthest go first, a hit is never shortened.
func fitNear(n *nearView, bound int) *nearView {
	if jsonBytes(n) <= bound {
		return n
	}
	n.Truncated = true
	for len(n.Related) > 0 && jsonBytes(n) > bound {
		n.Related = n.Related[:len(n.Related)-1]
	}
	return n
}

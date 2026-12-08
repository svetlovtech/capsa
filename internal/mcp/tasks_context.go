package mcp

// The context of a claim: what the memory holds on the task — the concepts
// nearest to its title and its dependencies — as task_claim answers it with
// context:true, fitted to its bound of the byte budget.

import (
	"context"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// claimContextBytes is how much of the byte budget a claim's answer spends
// on the context (a bound of encoded bytes, as the notes' claimNotesBytes):
// `related` whole first — a hit is never shortened, and the farthest go only
// when the nearest alone cannot be held — then the lists of the dependencies
// cut from their end, blocked_by before depends_on (it is a part of it: the
// ones not done).
const claimContextBytes = 2000

// contextUnreadReason is what a context says when it could not be read: the
// claim is made and its lease stands, and an error would read as a claim
// that failed.
const contextUnreadReason = "the context could not be read"

// taskContextView is the context of a claim as the answer carries it: the
// mode of the search that answered and why it fell back, the concepts
// nearest to the task's title, and the task's dependencies — every one, and
// the ones not done yet. truncated says the byte budget cut something.
type taskContextView struct {
	Mode      string        `json:"mode"`
	Fallback  string        `json:"fallback_reason,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
	Related   []contextHit  `json:"related"`
	DependsOn []contextTask `json:"depends_on"`
	BlockedBy []contextTask `json:"blocked_by"`
}

// contextHit is a concept the search answered: a way in — memory_get or
// memory_search with fields brings the text — never the answer itself: no
// text, no heading.
type contextHit struct {
	Bundle      string  `json:"bundle"`
	Path        string  `json:"path"`
	Type        string  `json:"type"`
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	Status      string  `json:"status"`
	TrustTier   string  `json:"trust_tier"`
	Score       float32 `json:"score"`
}

// contextTask is a dependency of the task as the context names it.
type contextTask struct {
	Path   string `json:"path"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Ready  bool   `json:"ready"`
}

// claimContext is the context of a fresh claim, read after the claim and
// fitted to its bound. A context that could not be read is answered as one
// that says so: nothing of the title reaches the log — identifiers alone.
func (s *Server) claimContext(ctx context.Context, tok *store.Token, task *service.ClaimedTask) *taskContextView {
	c, err := s.svc.TaskContext(ctx, tok, task.Bundle, task.Path)
	if err != nil {
		s.opts.Logger.Warn("capsa: the context of a claim was not read", "bundle", task.Bundle, "path", task.Path, "error", err)
		return &taskContextView{Fallback: contextUnreadReason, Related: []contextHit{}, DependsOn: []contextTask{}, BlockedBy: []contextTask{}}
	}
	return fitContext(contextView(c))
}

// contextView is the service's context as the answer carries it.
func contextView(c *service.TaskContext) *taskContextView {
	v := &taskContextView{Mode: c.Mode, Fallback: c.Fallback, Related: make([]contextHit, 0, len(c.Related)),
		DependsOn: make([]contextTask, 0, len(c.DependsOn)), BlockedBy: make([]contextTask, 0, len(c.BlockedBy))}
	for i := range c.Related {
		h := &c.Related[i]
		v.Related = append(v.Related, contextHit{Bundle: h.Bundle, Path: h.Path, Type: h.Type, Title: h.Title, Description: h.Description,
			Status: h.Status, TrustTier: h.TrustTier, Score: h.Score})
	}
	for _, list := range []struct {
		from []service.TaskView
		into *[]contextTask
	}{{c.DependsOn, &v.DependsOn}, {c.BlockedBy, &v.BlockedBy}} {
		for i := range list.from {
			*list.into = append(*list.into, contextTask{Path: list.from[i].Path, Title: list.from[i].Title, Status: list.from[i].Status, Ready: list.from[i].Ready})
		}
	}
	return v
}

// fitContext brings a context within claimContextBytes encoded bytes and
// says so with truncated when it cut anything: `related` is kept whole —
// every hit as it is, the farthest dropped only while the nearest alone
// cannot be held — and the lists are then cut to what remains, each to its
// longest prefix that fits, blocked_by before depends_on. A context already
// within the bound is returned as it is.
func fitContext(c *taskContextView) *taskContextView {
	if jsonBytes(c) <= claimContextBytes {
		return c
	}
	c.Truncated = true
	for len(c.Related) > 0 && jsonBytes(c.head()) > claimContextBytes {
		c.Related = c.Related[:len(c.Related)-1]
	}
	for _, list := range []*[]contextTask{&c.BlockedBy, &c.DependsOn} {
		if jsonBytes(c) <= claimContextBytes {
			break
		}
		rows := *list
		// The longest prefix that fits: the answer only grows with the rows.
		lo, hi := 0, len(rows)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			*list = rows[:mid]
			if jsonBytes(c) <= claimContextBytes {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		*list = rows[:lo]
	}
	return c
}

// head is the context without its lists: what `related` costs alone.
func (c *taskContextView) head() *taskContextView {
	h := *c
	h.DependsOn, h.BlockedBy = nil, nil
	return &h
}

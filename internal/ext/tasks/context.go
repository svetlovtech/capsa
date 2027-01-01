package tasks

// The context of a claim: what the memory holds on the task — the concepts nearest to its title and its
// dependencies — as task_claim answers it with context:true.

import (
	"context"
	"slices"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/sdk"
)

// claimContextBytes is how much of the byte budget a claim's answer spends on the context (a bound of
// encoded bytes, as the notes' claimNotesBytes): `related` whole first — a hit is never shortened, and
// the farthest go only when the nearest alone cannot be held — then the lists of the dependencies cut
// from their end, blocked_by before depends_on (the ones not done).
const claimContextBytes = 2000

// claimPassageBytes is how much of the byte budget a claim's answer spends on the passages of its context,
// beside claimContextBytes: the chunk the search matched of each nearest concept, as memory_search's text.
// Whole when they all stand in it; else every passage is cut to one cap of bytes, the longest that fits, and
// ends with the marker of what was left out. The room is never more than the budget leaves over the context's
// other keys, the task's own fields and claimTaskFloor of its content.
const claimPassageBytes = 4000

// claimTaskFloor is what the task's content keeps of the budget whatever the context takes: the passages are
// cut before the work is.
const claimTaskFloor = 2000

// contextUnreadReason is what a context says when it could not be read: the
// claim is made and its lease stands, and an error would read as a claim
// that failed.
const contextUnreadReason = "the context could not be read"

// taskContextView is the context of a claim as the answer carries it: the
// mode of the search that answered and why it fell back, the concepts
// nearest to the task's title — each with the passage the search matched —,
// and the task's dependencies — every one, and the ones not done yet.
// truncated says the byte budget cut something.
type taskContextView struct {
	Mode      string        `json:"mode"`
	Fallback  string        `json:"fallback_reason,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
	Related   []contextHit  `json:"related"`
	DependsOn []contextTask `json:"depends_on"`
	BlockedBy []contextTask `json:"blocked_by"`
}

// contextHit is a concept the search answered: where it is, and the passage
// the search matched — the chunk's text, as memory_search's text, cut to the
// passages' room with the marker saying how many bytes were left out. Absent
// when the chunk is empty.
type contextHit struct {
	Bundle      string  `json:"bundle"`
	Path        string  `json:"path"`
	Type        string  `json:"type"`
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	Status      string  `json:"status"`
	TrustTier   string  `json:"trust_tier"`
	Score       float32 `json:"score"`
	Passage     string  `json:"passage,omitempty"`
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
func (t *tools) claimContext(ctx context.Context, tok *store.Token, task *service.ClaimedTask) *taskContextView {
	c, err := t.door.Service().TaskContext(ctx, tok, task.Bundle, task.Path)
	if err != nil {
		t.door.Log().Warn("capsa: the context of a claim was not read", "bundle", task.Bundle, "path", task.Path, "error", err)
		return &taskContextView{Fallback: contextUnreadReason, Related: []contextHit{}, DependsOn: []contextTask{}, BlockedBy: []contextTask{}}
	}
	// The passages come after the fit of the other keys: they are cut by their own rule, in the room the
	// answer leaves beside the task's own fields and its journal — claimedMetaBytes, as claimed() carries them.
	return t.withPassages(fitContext(contextView(c)), c.Related, claimedMetaBytes(task, noted(task.Notes, t.notesBound(task))))
}

// withPassages is the context carrying the passage of each of its concepts — the chunk the search matched,
// hits[i] being the hit the row i was made of (fitContext keeps the first rows). Whole when the block stands in
// the passages' room; else every passage longer than one cap is cut to it, all to the same cap — the longest
// that fits, never through a character — and ends with the marker of what was left out; truncated says so. A
// room that holds no marker leaves the passages out. meta is what the claim's answer carries beside the
// context and the content — the task's own fields and its journal, as claimed() measures them: the passages
// spend the budget that is theirs, and never the task's floor.
func (t *tools) withPassages(v *taskContextView, hits []service.Hit, meta int) *taskContextView {
	base := sdk.JSONBytes(v)
	texts := make([]string, len(v.Related))
	for i := range v.Related {
		texts[i] = hits[i].Text
		v.Related[i].Passage = texts[i]
	}
	// claimPassageBytes is the passages' own allowance beside the context's other keys; the answer's rest —
	// the task's fields, its journal, claimTaskFloor of the content — is reserved before it, and a budget
	// that leaves none is a room the base alone stands in, so the search below has a room at all.
	room := base + max(0, min(claimPassageBytes, t.door.MaxResultBytes()-meta-base-claimTaskFloor))
	if sdk.JSONBytes(v) <= room {
		return v
	}
	v.Truncated = true
	capped := func(n int) *taskContextView {
		c := *v
		c.Related = slices.Clone(v.Related)
		for i := range c.Related {
			if part := cutAt(texts[i], n); len(part) < len(texts[i]) {
				c.Related[i].Passage = part + mcp.CutMarker(len(texts[i])-len(part))
			}
		}
		return &c
	}
	// The longest cap that fits. The block's size is not monotone in the cap: a cap that reaches a passage's
	// length drops its marker, and the block can stand smaller at that cap than at a smaller one — a search
	// that halves over the whole range can land under it and cut every passage. The size changes at the
	// texts' lengths alone, and between two of them it grows with the cap — a byte more of text, the marker
	// a digit shorter at most —, so the lengths bound the search: every interval between them is halved,
	// and the lengths themselves are asked besides.
	bounds := []int{}
	for _, s := range texts {
		if n := len(s); n > 0 && !slices.Contains(bounds, n) {
			bounds = append(bounds, n)
		}
	}
	slices.Sort(bounds)
	best := -1
	from := 0
	for _, b := range bounds {
		lo, hi := from, b-1
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if sdk.JSONBytes(capped(mid)) <= room {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		if lo >= from && sdk.JSONBytes(capped(lo)) <= room && lo > best {
			best = lo
		}
		// The bound itself: at cap b the passages of length b stand whole, their markers gone — the sizes
		// on both sides of it say nothing of this one.
		if sdk.JSONBytes(capped(b)) <= room && b > best {
			best = b
		}
		from = b
	}
	if best < 0 {
		// Not even the markers stand in the room: the passages go, and the way in stays. The key of the
		// truncation goes with them where the room holds not even its bytes — the empty passages say it.
		for i := range v.Related {
			v.Related[i].Passage = ""
		}
		if sdk.JSONBytes(v) > room {
			v.Truncated = false
		}
		return v
	}
	*v = *capped(best)
	return v
}

// cutAt is the longest prefix of text that is at most n bytes and ends at a character's start.
func cutAt(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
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

// fitContext brings a context within claimContextBytes encoded bytes and says so with truncated when it
// cut anything: `related` is kept whole, and the lists are then cut to what remains, each to its
// longest prefix that fits, blocked_by before depends_on.
func fitContext(c *taskContextView) *taskContextView {
	if sdk.JSONBytes(c) <= claimContextBytes {
		return c
	}
	c.Truncated = true
	for len(c.Related) > 0 && sdk.JSONBytes(c.head()) > claimContextBytes {
		c.Related = c.Related[:len(c.Related)-1]
	}
	for _, list := range []*[]contextTask{&c.BlockedBy, &c.DependsOn} {
		if sdk.JSONBytes(c) <= claimContextBytes {
			break
		}
		rows := *list
		// The longest prefix that fits: the answer only grows with the rows.
		lo, hi := 0, len(rows)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			*list = rows[:mid]
			if sdk.JSONBytes(c) <= claimContextBytes {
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

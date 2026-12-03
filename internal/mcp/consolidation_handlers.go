//go:build consolidation_service_pending

// This file is written against the service's pinned contract — Inbox,
// InboxEpisode, Consolidate and DerivedFrom, of feat/consolidation — and
// compiles the day that branch lands on main: the build constraint above
// comes off with the merge that brings it, and the two tools register then
// (registerTools, server.go). Until then it is in the tree so the handlers
// are read whole, beside the schemas and the docs they answer to.

package mcp

import (
	"context"
	"errors"
	"strconv"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// listingEpisodes is the listing a memory_inbox cursor belongs to.
const listingEpisodes = "episodes"

// inboxOutput is memory_inbox's answer — one shape for its two forms: a
// page of the queue, the service's page as it serializes (docs/mcp.md §6)
// with this server's cursor in place of the service's, opaque and bound to
// the listing like every cursor here; or, with episode, that one episode
// under episode, the way task_claim nests its task.
type inboxOutput struct {
	*service.InboxPage
	NextCursor string                `json:"next_cursor,omitempty"`
	Episode    *service.InboxEpisode `json:"episode,omitempty"`
}

// inboxInput is memory_inbox's arguments: a page of the queue (Limit,
// Cursor) or one episode in a window (Episode, Offset, LimitBytes). Episode
// is 0 when absent; the schema refuses it there.
type inboxInput struct {
	Bundle     string `json:"bundle"`
	Limit      int    `json:"limit"`
	Cursor     string `json:"cursor"`
	Episode    int64  `json:"episode"`
	Offset     int    `json:"offset"`
	LimitBytes int    `json:"limit_bytes"`
}

// consolidateInput is memory_consolidate's arguments. No field is free
// text: the audit row carries the ids, the outcome, the paths and the task.
type consolidateInput struct {
	Bundle   string   `json:"bundle"`
	Episodes []int64  `json:"episodes"`
	Outcome  string   `json:"outcome"`
	Paths    []string `json:"paths"`
	Task     string   `json:"task"`
}

// errAnotherListing is a cursor of another listing: another bundle, or a
// page of memory_list or task_list.
var errAnotherListing = errors.New("the cursor belongs to another listing (another bundle, or a memory_list or task_list page)")

// inbox lists a bundle's unconsolidated episodes — oldest first, in groups
// of similar episodes with the concepts they are nearest to — or, with
// episode, one episode's text in a window.
func (s *Server) inbox(ctx context.Context, _ *gomcp.CallToolRequest, in inboxInput) (*gomcp.CallToolResult, inboxOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out inboxOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	switch {
	case in.Episode > 0 && in.Cursor != "":
		return invalid("memory_inbox", "episode reads one episode and cursor continues a listing: one of the two"), out, nil
	case in.Episode == 0 && (in.Offset > 0 || in.LimitBytes > 0):
		return invalid("memory_inbox", "offset and limit_bytes go with episode (an id from a listing)"), out, nil
	}
	if in.Episode > 0 {
		e, err := s.svc.InboxEpisode(ctx, tok, in.Bundle, in.Episode, in.Offset, in.LimitBytes)
		if err != nil {
			return fail("memory_inbox", err), out, nil
		}
		out.Episode = s.fitEpisode(e, in)
		return nil, out, nil
	}
	after := int64(0)
	if in.Cursor != "" {
		c, err := decodeCursor(in.Cursor)
		if err == nil && c.Listing == listingEpisodes && c.Bundle == in.Bundle {
			after, err = strconv.ParseInt(c.After, 10, 64)
		} else {
			err = errBadCursor
		}
		if err != nil || after < 0 {
			return invalid("memory_inbox", "%s; start again without it", errAnotherListing), out, nil
		}
	}
	page, err := s.svc.Inbox(ctx, tok, in.Bundle, after, in.Limit)
	if err != nil {
		return fail("memory_inbox", err), out, nil
	}
	out = inboxOutput{InboxPage: page}
	s.fitInbox(&out, in.Bundle)
	return nil, out, nil
}

// fitEpisode is one episode's text in a window, the way memory_get pages a
// file: the service windows an episode at 4 KiB, and a byte budget smaller
// than that cuts the window further — a copy of the row, the answer saying so.
func (s *Server) fitEpisode(e *service.InboxEpisode, in inboxInput) *service.InboxEpisode {
	if s.fits(&inboxOutput{Episode: e}) {
		return e
	}
	cut := *e
	cut.Text, cut.Truncated, cut.NextOffset = "", true, 1<<30
	w := s.cut(e.Text, 0, 0, s.opts.MaxResultBytes-jsonBytes(&inboxOutput{Episode: &cut}))
	if !w.more {
		return e
	}
	cut.Text, cut.Truncated, cut.NextOffset = w.part, true, in.Offset+w.next
	return &cut
}

// fitInbox fits a page to the byte budget. The page is cut to the longest
// prefix of its episodes, in id order, whose answer fits, so it ends on
// whole clusters: a cluster keeps the episodes of that prefix and goes when
// it has none, and the candidates are those a kept cluster names. The
// cursor follows the last episode kept — after the service's own cut too,
// which the page says with truncated. An episode that alone does not fit
// keeps its place with its text cut to the budget and no candidates: the
// rest through the episode form.
func (s *Server) fitInbox(out *inboxOutput, bundle string) {
	page := out.InboxPage
	cursorOf := func(k int) string {
		if k == 0 || k > len(page.Episodes) {
			return ""
		}
		return encodeCursor(&cursor{Bundle: bundle, After: strconv.FormatInt(page.Episodes[k-1].ID, 10), Listing: listingEpisodes})
	}
	if s.fits(out) {
		// Whole. When the service cut the page itself, the next page starts
		// after the last episode it kept.
		if page.Truncated {
			out.NextCursor = cursorOf(len(page.Episodes))
		}
		return
	}
	prefix := func(k int) *service.InboxPage {
		p := *page // a shallow copy: the service's slices are read, never written
		p.Episodes, p.Truncated = page.Episodes[:k:k], true
		inPage := make(map[int64]bool, k)
		for _, e := range p.Episodes {
			inPage[e.ID] = true
		}
		named := map[string]bool{}
		clusters := make([]service.Cluster, 0, len(page.Clusters))
		for _, c := range page.Clusters {
			ids := make([]int64, 0, len(c.Episodes))
			for _, id := range c.Episodes {
				if inPage[id] {
					ids = append(ids, id)
				}
			}
			if len(ids) == 0 {
				continue
			}
			for _, path := range c.Candidates {
				named[path] = true
			}
			c.Episodes = ids // c is a copy of the cluster
			clusters = append(clusters, c)
		}
		p.Clusters = clusters
		candidates := make([]service.Candidate, 0, len(page.Candidates))
		for _, c := range page.Candidates {
			if named[c.Path] {
				candidates = append(candidates, c)
			}
		}
		p.Candidates = candidates
		return &p
	}
	// The longest prefix that fits: the answer only grows with the episode count.
	lo, hi := 0, len(page.Episodes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if s.fits(&inboxOutput{InboxPage: prefix(mid), NextCursor: cursorOf(mid)}) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo > 0 {
		out.InboxPage, out.NextCursor = prefix(lo), cursorOf(lo)
		return
	}
	// Not one episode whole: the first stays, its text cut to what the
	// budget leaves, with no candidates; the cursor follows it.
	p := prefix(1)
	for i := range p.Clusters {
		p.Clusters[i].Candidates = nil
	}
	p.Candidates = nil
	first := p.Episodes[0] // a copy of the row
	first.Text, first.Truncated, first.NextOffset = "", true, 1<<30
	p.Episodes = []service.Episode{first}
	w := s.cut(page.Episodes[0].Text, 0, 0, s.opts.MaxResultBytes-jsonBytes(&inboxOutput{InboxPage: p, NextCursor: cursorOf(1)}))
	first.Text, first.NextOffset = w.part, w.next
	p.Episodes[0] = first
	out.InboxPage, out.NextCursor = p, cursorOf(1)
}

// consolidate marks episodes consolidated. The cross-field rules the schema
// cannot say are refused here, before the service is called; the service's
// own refusals — an id that is not an episode of the bundle, a path that is
// not a concept of it, a task that is not a task — are its answer.
func (s *Server) consolidate(ctx context.Context, _ *gomcp.CallToolRequest, in consolidateInput) (*gomcp.CallToolResult, *service.ConsolidateResult, error) {
	var out *service.ConsolidateResult
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	if msg, bad := consolidateRefusal(in); bad {
		return invalid("memory_consolidate", "%s", msg), out, nil
	}
	r, err := s.svc.Consolidate(ctx, tok, in.Bundle, in.Episodes, in.Outcome, in.Paths, in.Task)
	if err != nil {
		return fail("memory_consolidate", err), out, nil
	}
	return nil, r, nil
}

// consolidateRefusal says which cross-field rule a call breaks: applied
// names the concepts written, review names the task, noop names neither,
// and one call carries one outcome.
func consolidateRefusal(in consolidateInput) (string, bool) {
	switch in.Outcome {
	case "applied":
		switch {
		case len(in.Paths) == 0:
			return "applied names the concepts written: paths is required with applied (noop when nothing was written)", true
		case in.Task != "":
			return "task goes with review, one call per outcome: the episodes a task holds go in a review call", true
		}
	case "review":
		if in.Task == "" {
			return "review names the task that holds the episodes: task is required with review (the task's path)", true
		}
	case "noop":
		if len(in.Paths) > 0 || in.Task != "" {
			return "noop records that nothing was written: paths and task go with applied and review", true
		}
	}
	return "", false
}

// derivedFrom is a write's derived_from in the service's terms: no option
// when absent.
func derivedFrom(ids []int64) []service.WriteOption {
	if len(ids) == 0 {
		return nil
	}
	return []service.WriteOption{service.DerivedFrom(ids)}
}

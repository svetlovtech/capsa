package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// startTool is memory_start: a session's start in one call — memory_whoami's answer, the map of each bundle,
// the caller's queue and the embeddings provider's state — where a session's first turns were one call a part.
var startTool = &gomcp.Tool{
	Name:  "memory_start",
	Title: "Start a session",
	Description: "To open a session in one call: who this token is (as memory_whoami), the map of each bundle, my queue and the embeddings' breaker. " +
		"Read-only; nothing is counted. A cut answer loses maps, then health, then the queue — never whoami.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(startSchema),
}

type startInput struct {
	// Bundles names the bundles whose maps are answered; absent, every bundle the token reads, the first
	// startBundles of them.
	Bundles []string `json:"bundles"`
	Queue   bool     `json:"queue"`
	Health  bool     `json:"health"`
}

// startBundles is how many bundles an answer maps when none is named.
const startBundles = 5

// startQueueRows is how many tasks the queue answers at most.
const startQueueRows = 10

// startOutput is the tool's answer: the four parts, each cut by the byte budget before the one before it —
// maps, health, queue — and whoami never.
type startOutput struct {
	Whoami *whoamiOutput `json:"whoami"`
	// Maps is a bundle's layout, as memory_map answers it, a bundle of those named or of the first five.
	Maps []startMap `json:"maps,omitempty"`
	// Health is asked by health: the embeddings provider's state and the error counts of the bundles mapped.
	Health *startHealth `json:"health,omitempty"`
	// Queue is asked by queue: the caller's tasks and the counts of their scope.
	Queue *startQueue `json:"queue,omitempty"`
}

// startMap is one bundle's map: memory_map's page without its depth.
type startMap struct {
	Bundle  string      `json:"bundle"`
	Folders []mapFolder `json:"folders"`
	// Truncated says folders went — by the byte budget, the deepest first, or by the store's bound — and
	// RestIn names the tool that lists what is under one of them.
	Truncated bool   `json:"truncated,omitempty"`
	RestIn    string `json:"rest_in,omitempty"`
}

// startQueue is the caller's queue: the tasks addressed to the caller and the ready ones addressed to nobody,
// the first startQueueRows in path order, and the counts of the caller's scope.
type startQueue struct {
	Mine   []service.TaskView  `json:"mine"`
	Counts *service.TaskCounts `json:"counts"`
}

// startHealth is the state a session starts on: the embeddings provider's breaker and, a bundle with an error
// or a warning, its counts — never a path, a title or a line.
type startHealth struct {
	Embeddings *service.EmbeddingsHealth `json:"embeddings"`
	Alerts     []startAlert              `json:"alerts"`
}

// startAlert is one bundle's findings as counts: errors, warnings and stale documents.
type startAlert struct {
	Bundle   string `json:"bundle"`
	Errors   int    `json:"errors"`
	Warnings int    `json:"warnings"`
	Stale    int    `json:"stale"`
}

// start answers a session's start in one call. It is a look, as an inspected read: nothing is counted and the
// journal keeps no row. The parts are the groups' own — a catalog without the tasks answers no queue, one
// without the memory group no map — and a bundle the token may not read is refused as an unknown one, as on
// every read.
func (s *Server) start(ctx context.Context, _ *gomcp.CallToolRequest, in startInput) (*gomcp.CallToolResult, startOutput, error) {
	var out startOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	markUnjournaled(ctx)    // after the scope's gate: its refusal is a row, a look leaves none
	eff := s.effective(tok) //nolint:contextcheck // held in memory, as whoami's is: no plugin's state is read for a request
	if res := startAsked(in, eff); res != nil {
		return res, out, nil
	}
	who, err := s.whoamiAnswer(ctx, tok)
	if err != nil {
		return fail("memory_start", err), out, nil
	}
	out.Whoami = &who
	slugs, err := s.startSlugs(ctx, tok, in.Bundles)
	if err != nil {
		return fail("memory_start", err), out, nil
	}
	maps, flat, err := s.startMaps(ctx, tok, slugs)
	if err != nil {
		return fail("memory_start", err), out, nil
	}
	out.Maps = maps
	if in.Health {
		h, err := s.startHealth(ctx, tok, slugs)
		if err != nil {
			return fail("memory_start", err), out, nil
		}
		out.Health = h
	}
	if in.Queue {
		q, err := s.startQueue(ctx, tok)
		if err != nil {
			return fail("memory_start", err), out, nil
		}
		out.Queue = q
	}
	if res := out.fit(s, flat); res != nil {
		return res, startOutput{}, nil
	}
	return nil, out, nil
}

// startAsked refuses a part the token's catalog does not hold: the queue needs the tasks' tools, the health
// memory_health's. A call that asks nothing it lacks is answered as far as the catalog goes.
func startAsked(in startInput, eff groups) *gomcp.CallToolResult {
	switch {
	case in.Queue && !eff.has(plugin.GroupTasks):
		return invalid("memory_start", "queue: this token's catalog does not hold the task tools")
	case in.Health && !eff.has(groupLint):
		return invalid("memory_start", "health: this token's catalog does not hold memory_health")
	}
	return nil
}

// startSlugs is the bundles the answer maps: those named, or every bundle the token reads — the first
// startBundles in the order they are listed.
func (s *Server) startSlugs(ctx context.Context, tok *store.Token, named []string) ([]string, error) {
	if len(named) > 0 {
		return named, nil
	}
	slugs, err := s.whoamiBundles(ctx, tok)
	if err != nil {
		return nil, err
	}
	return slugs[:min(len(slugs), startBundles)], nil
}

// startMaps is the map of every bundle named, and their folders as one list in the answer's order — what the
// byte budget fits, a prefix of it losing the deepest folders of the last bundle first.
func (s *Server) startMaps(ctx context.Context, tok *store.Token, slugs []string) ([]startMap, []mapFolder, error) {
	maps := make([]startMap, 0, len(slugs))
	var flat []mapFolder
	for _, slug := range slugs {
		m, err := s.svc.BundleMap(ctx, tok, slug)
		if err != nil {
			return nil, nil, err //nolint:wrapcheck // as every handler here: the service's text is the answer's, fail names the tool
		}
		one := startMap{Bundle: slug, Folders: []mapFolder{}}
		for i := range m.Rows {
			r := &m.Rows[i]
			one.Folders = append(one.Folders, mapFolder{Folder: r.Folder, Concepts: r.Concepts, Types: r.Types, LastWrite: r.LastWrite})
		}
		one.Truncated, one.RestIn = m.Truncated, ""
		if m.Truncated {
			one.RestIn = restInList
		}
		maps = append(maps, one)
		flat = append(flat, one.Folders...)
	}
	return maps, flat, nil
}

// startHealth is the embeddings provider's state and a line a bundle with findings, their counts alone.
func (s *Server) startHealth(ctx context.Context, tok *store.Token, slugs []string) (*startHealth, error) {
	embeddings := s.svc.Embeddings()
	h := &startHealth{Embeddings: &embeddings, Alerts: []startAlert{}}
	for _, slug := range slugs {
		sum, err := s.svc.Hygiene(ctx, tok, slug)
		if err != nil {
			return nil, err //nolint:wrapcheck // as every handler here: the service's text is the answer's, fail names the tool
		}
		if sum.Errors == 0 && sum.Warnings == 0 && sum.Stale == 0 {
			continue
		}
		h.Alerts = append(h.Alerts, startAlert{Bundle: slug, Errors: sum.Errors, Warnings: sum.Warnings, Stale: sum.Stale})
	}
	return h, nil
}

// startQueue is the caller's queue over every bundle the token reads: the open tasks addressed to the caller,
// then the ready ones addressed to nobody — the first startQueueRows in path order — and the counts of the
// caller's scope. The installation's token has no login: its queue is the ready ones addressed to nobody.
func (s *Server) startQueue(ctx context.Context, tok *store.Token) (*startQueue, error) {
	var mine []service.TaskView
	if tok.UserLogin != "" {
		rows, _, _, err := s.svc.ListTasksAddressed(ctx, tok, &service.TaskFilter{Assignee: tok.UserLogin, Limit: startQueueRows})
		if err != nil {
			return nil, err //nolint:wrapcheck // as every handler here: the service's text is the answer's, fail names the tool
		}
		mine = rows
	}
	ready, _, _, err := s.svc.ListTasksAddressed(ctx, tok, &service.TaskFilter{Unassigned: true, Limit: startQueueRows})
	if err != nil {
		return nil, err //nolint:wrapcheck // as every handler here: the service's text is the answer's, fail names the tool
	}
	for i := range ready {
		if len(mine) == startQueueRows {
			break
		}
		if ready[i].Ready {
			mine = append(mine, ready[i])
		}
	}
	if mine == nil {
		mine = []service.TaskView{}
	}
	scope := service.TaskFilter{Unassigned: true}
	if tok.UserLogin != "" {
		scope = service.TaskFilter{Assignee: tok.UserLogin}
	}
	counts, err := s.svc.CountTasksAddressed(ctx, tok, &scope)
	if err != nil {
		return nil, err //nolint:wrapcheck // as every handler here: the service's text is the answer's, fail names the tool
	}
	return &startQueue{Mine: mine, Counts: counts}, nil
}

// fit brings the answer under the byte budget in the order maps, health, queue — whoami never. The maps lose
// their folders first, the last bundle's deepest; then they go, then the health, then the queue's rows and the
// queue. An answer that holds whoami's alone is never left over the budget: it is refused naming the budget.
func (o *startOutput) fit(s *Server, flat []mapFolder) *gomcp.CallToolResult {
	if s.fits(o) {
		return nil
	}
	whole := o.Maps
	// withMaps is the answer with the first n folders of the list — the fields of the truncation are a part of
	// the answer they are measured with.
	withMaps := func(n int) *startOutput {
		c := *o
		c.Maps = spreadMaps(whole, flat[:n])
		return &c
	}
	o.Maps = withMaps(len(fitRows(s, flat, func(kept []mapFolder) any { return withMaps(len(kept)) }))).Maps
	if s.fits(o) {
		return nil
	}
	o.Maps = nil
	if s.fits(o) {
		return nil
	}
	o.Health = nil
	if s.fits(o) {
		return nil
	}
	if o.Queue != nil {
		rows := o.Queue.Mine
		o.Queue.Mine = fitRows(s, rows, func(kept []service.TaskView) any {
			c := *o
			c.Queue = &startQueue{Mine: kept, Counts: o.Queue.Counts}
			return &c
		})
		if s.fits(o) {
			return nil
		}
		o.Queue = nil
		if s.fits(o) {
			return nil
		}
	}
	return fail("memory_start", fmt.Errorf("the byte budget (%d bytes) cannot hold whoami's answer; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes))
}

// spreadMaps is the maps with the first of the folders kept, in their order: a bundle the cut fell in, and every
// one after it — and one the store's bound had cut already — says where the rest is read.
func spreadMaps(maps []startMap, kept []mapFolder) []startMap {
	out := make([]startMap, 0, len(maps))
	i := 0
	for _, m := range maps {
		n := min(len(m.Folders), max(len(kept)-i, 0))
		folders := []mapFolder{}
		if n > 0 {
			folders = append(folders, kept[i:i+n]...)
			i += n
		}
		one := startMap{Bundle: m.Bundle, Folders: folders}
		if one.Truncated = n < len(m.Folders) || m.Truncated; one.Truncated {
			one.RestIn = restInList
		}
		out = append(out, one)
	}
	return out
}

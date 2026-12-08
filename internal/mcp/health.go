package mcp

import (
	"context"
	"encoding/json"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// memory_health over service/hygiene.go: where the mess of a bundle is, in
// counts — what the console's Hygiene page and `capsa lint --dir` end with.
// A bundle named answers its whole block; none named answers a line a bundle,
// for every bundle the token may read. It carries no finding a line: those
// are okf_lint's, and nothing is fixed here. No model is called.

// Where the rest of a cut answer is read: a bundle's block in the console,
// the bundles of the installation by name.
const (
	healthRestConsole = "the console's Hygiene page of this bundle"
	healthRestNamed   = "memory_whoami lists the bundles this token may read; name one in bundle"
)

var healthTool = &gomcp.Tool{
	Name:        "memory_health",
	Description: "Show a bundle's hygiene — where the mess is: islands, giants, dangling targets, stale, the unknown keys, the rows by folder, type and writer, the backlog; with no bundle, one line of figures a bundle this token may read. " +
		"No finding a line (okf_lint); changes nothing.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(healthSchema),
}

type healthInput struct {
	Bundle string `json:"bundle"`
}

// healthOutput is the tool's answer in one of its two shapes: the block of
// the bundle named (Hygiene), or a line a bundle (Bundles) when none is.
type healthOutput struct {
	// Bundles is one line a bundle — its slug and its figures, without the
	// block's rows — for every bundle the token may read.
	Bundles []healthLine `json:"bundles,omitempty"`
	// Hygiene is the block of the bundle named: the service's, as the
	// console's Hygiene page reads it.
	Hygiene *service.Hygiene `json:"hygiene,omitempty"`
	// Truncated says rows went to the byte budget, and RestIn says where the
	// whole of them is read.
	Truncated bool   `json:"truncated,omitempty"`
	RestIn    string `json:"rest_in,omitempty"`
}

// healthLine is one bundle of the unnamed answer: its slug and the block's
// counts, none of its rows.
type healthLine struct {
	Bundle          string `json:"bundle"`
	Concepts        int    `json:"concepts"`
	Current         int    `json:"current"`
	Errors          int    `json:"errors"`
	Warnings        int    `json:"warnings"`
	Islands         int    `json:"islands"`
	Giants          int    `json:"giants"`
	DanglingLinks   int    `json:"dangling_links"`
	MissingTargets  int    `json:"missing_targets"`
	Stale           int    `json:"stale"`
	EpisodesWaiting int    `json:"episodes_waiting"`
}

// health answers the hygiene of the bundle named, or a line a bundle of
// every one the token may read: a foreign bundle is not listed, and named it
// answers as an unknown one — the service's `visible`, as on every read.
func (s *Server) health(ctx context.Context, _ *gomcp.CallToolRequest, in healthInput) (*gomcp.CallToolResult, healthOutput, error) {
	var out healthOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	if in.Bundle != "" {
		h, err := s.svc.Hygiene(ctx, tok, in.Bundle)
		if err != nil {
			return fail("memory_health", err), out, nil
		}
		out.Hygiene = h
		out.fitBlock(s)
		return nil, out, nil
	}
	bundles, err := s.healthLines(ctx, tok)
	if err != nil {
		return fail("memory_health", err), out, nil
	}
	// A line is never cut under its figures: the lines that fit stay whole,
	// the first ones; the rest are read by name.
	out.Bundles = bundles
	if fitInto(s, func() any { c := out; return &c }, &out.Bundles) {
		out.Truncated, out.RestIn = true, healthRestNamed
	}
	return nil, out, nil
}

// healthLines is a line for every bundle the token may read — a restricted
// token's foreign bundles are not listed, as they are not in its reads.
func (s *Server) healthLines(ctx context.Context, tok *store.Token) ([]healthLine, error) {
	bundles, err := s.svc.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	lines := []healthLine{}
	for i := range bundles {
		if !tok.AllowsBundle(bundles[i].ID) {
			continue
		}
		h, err := s.svc.Hygiene(ctx, tok, bundles[i].Slug)
		if err != nil {
			return nil, err
		}
		lines = append(lines, healthLineOf(h))
	}
	return lines, nil
}

// healthLineOf is a bundle's block as a line: its counts, none of its rows.
func healthLineOf(h *service.Hygiene) healthLine {
	return healthLine{
		Bundle: h.Bundle, Concepts: h.Concepts, Current: h.Current, Errors: h.Errors, Warnings: h.Warnings,
		Islands: h.Islands, Giants: h.Giants, DanglingLinks: h.DanglingLinks, MissingTargets: h.MissingTargets,
		Stale: h.Stale, EpisodesWaiting: h.Backlog.EpisodesWaiting,
	}
}

// fitBlock cuts the block's rows to the byte budget, a named bundle's answer
// being never whole beyond it. The figures stay; what goes first is the end
// of the block — the rows by writer, then by type, by folder, the unknown
// keys and the missing targets — each table to its longest prefix that fits,
// so the rows kept are the largest of it.
func (o *healthOutput) fitBlock(s *Server) {
	h := o.Hygiene.HygieneSummary
	asIs := func() any { c := *o; c.Hygiene = &service.Hygiene{HygieneSummary: h, Backlog: o.Hygiene.Backlog}; return &c }
	for _, cut := range []func() bool{
		func() bool { return fitInto(s, asIs, &h.ByWriter) },
		func() bool { return fitInto(s, asIs, &h.ByType) },
		func() bool { return fitInto(s, asIs, &h.ByFolder) },
		func() bool { return fitInto(s, asIs, &h.Keys) },
		func() bool { return fitInto(s, asIs, &h.MostWanted) },
	} {
		if s.fits(asIs()) {
			break
		}
		if cut() {
			o.Truncated = true
		}
	}
	o.Hygiene.HygieneSummary = h
	if o.Truncated {
		o.RestIn = healthRestConsole
	}
}

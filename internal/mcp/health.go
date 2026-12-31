package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// memory_health shows counts and no finding a line: a finding is okf_lint's
// answer. Its review is a list the same way: a candidate's path, type, status
// and version, the rule of each of its reasons and their figures — never a
// title, a description or a line of a body. The two mechanical reasons are
// applied by a fix: a dry run answers the edits — a link whole and what it
// becomes — and an apply with confirm writes them, each concept its own write.

// Where the rest of a cut answer is read: a bundle's summary in the console,
// the bundles of the installation by name.
const (
	healthRestConsole = "the console's Hygiene page of this bundle"
	healthRestNamed   = "memory_whoami lists the bundles this token may read; name one in bundle"
)

// listingReview names a review's page in a cursor.
const listingReview = "review"

// healthFixDryRun is the fix that answers the edits and writes nothing; the other word is okf_lint's fixApply.
const healthFixDryRun = "dry-run"

// defaultReviewPage is how many candidates a review's page holds when no
// limit comes.
const defaultReviewPage = 50

var healthTool = &gomcp.Tool{
	Name:  "memory_health",
	Title: "The memory's health",
	Description: "Before a cleanup, show a bundle's hygiene: islands, giants, dangling targets, stale; " +
		"detail adds unknown keys and rows by folder, type, writer; review ranks what to look at first; " +
		"fix applies a mechanical reason (links_to_deprecated, dangling_link) in a dry run or, with confirm, for real; " +
		"no bundle, a line a bundle it may read and its tools' answered bytes. " +
		"No finding a line (okf_lint).",
	Annotations: &additive,
	InputSchema: json.RawMessage(healthSchema),
}

type healthInput struct {
	Bundle string `json:"bundle"`
	// Review names one reason of a review, or all: the answer then carries
	// the review's page beside the hygiene.
	Review string `json:"review"`
	// Detail asks the five heavy parts of a bundle's summary beside its counts: most_wanted, keys, by_folder,
	// by_type and by_writer. Without it they are left out of the answer.
	Detail bool   `json:"detail"`
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
	// Fix applies the review's mechanical reason: dry-run answers the edits, apply writes them under Confirm.
	Fix     string `json:"fix"`
	Confirm bool   `json:"confirm"`
}

// healthOutput is the tool's answer in one of its two shapes: the summary of
// the bundle named (Hygiene), with a review's page (Review) when one was
// asked, or a line a bundle (Bundles) when none is.
type healthOutput struct {
	// Bundles is one line a bundle — its slug and its figures, without the
	// summary's rows — for every bundle the token may read.
	Bundles []healthLine `json:"bundles,omitempty"`
	// Hygiene is the summary of the bundle named: the service's, as the
	// console's Hygiene page reads it — its counts alone unless detail was
	// asked.
	Hygiene *hygieneView `json:"hygiene,omitempty"`
	// Review is the page of the bundle's review: the concepts that carry a
	// finding of one of its reasons, the rare and the grave first.
	Review *reviewPage `json:"review,omitempty"`
	// Fix is the plan or the result of a fix, when fix was asked: the edits of the reason's page — a concept, its
	// version and what changes in it — the concepts left out, and whether more follow.
	Fix *service.FixReport `json:"fix,omitempty"`
	// Embeddings is the embeddings provider's state: whether one is configured and the breaker of its
	// failures that time can change — open while a search answers by the words without asking it.
	Embeddings *service.EmbeddingsHealth `json:"embeddings,omitempty"`
	// Bytes is the ledger of the answers' bytes by tool, on the unnamed answer alone: a line a tool — its calls
	// and the encoded bytes of its answers over the day in UTC and over the seven days it ends — the greatest week
	// first, at most healthByteLines lines and as many as the byte budget holds; counts alone, never a text.
	// MoreTools says lines went beyond those kept.
	Bytes     []service.AnswerTool `json:"bytes,omitempty"`
	MoreTools bool                 `json:"more_tools,omitempty"`
	// Truncated says rows went to the byte budget, and RestIn says where the
	// whole of them is read.
	Truncated bool   `json:"truncated,omitempty"`
	RestIn    string `json:"rest_in,omitempty"`
}

// healthByteLines is how many lines of the answers' bytes an answer carries at most: the eight of the greatest
// week — fewer where the byte budget asks for fewer, the lines fitted as the bundles are.
const healthByteLines = 8

// reviewPage is one page of a bundle's review: Total is how many candidates
// the review asked for, ByReason counts the candidates a reason — of the
// bundle, whatever the page holds — and the candidates are ranked, each with
// its reasons and their figures alone.
type reviewPage struct {
	Total      int                          `json:"total"`
	ByReason   map[service.ReviewReason]int `json:"by_reason"`
	Candidates []service.ReviewCandidate    `json:"candidates"`
	NextCursor string                       `json:"next_cursor,omitempty"`
}

// healthLine is one bundle of the unnamed answer: its slug and the summary's
// counts, none of its rows.
type healthLine struct {
	Bundle         string `json:"bundle"`
	Concepts       int    `json:"concepts"`
	Current        int    `json:"current"`
	Errors         int    `json:"errors"`
	Warnings       int    `json:"warnings"`
	Islands        int    `json:"islands"`
	Giants         int    `json:"giants"`
	DanglingLinks  int    `json:"dangling_links"`
	MissingTargets int    `json:"missing_targets"`
	Stale          int    `json:"stale"`
}

// health answers the hygiene of the bundle named — with its review's page
// when review names a reason, or all — or a line a bundle of every one the
// token may read: a foreign bundle is not listed, and named it answers as an
// unknown one, as on every read.
func (s *Server) health(ctx context.Context, _ *gomcp.CallToolRequest, in healthInput) (*gomcp.CallToolResult, healthOutput, error) {
	var out healthOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	embeddings := s.svc.Embeddings()
	out.Embeddings = &embeddings
	if in.Fix != "" {
		return s.healthFix(ctx, tok, &in, out)
	}
	if in.Review == "" && (in.Cursor != "" || in.Limit != 0) {
		return invalid("memory_health", "cursor and limit are a review's page; name a reason in review, or all"), out, nil
	}
	if in.Bundle == "" {
		if in.Review != "" {
			return invalid("memory_health", "a review is of a bundle; name one in bundle"), out, nil
		}
		bundles, err := s.healthLines(ctx, tok)
		if err != nil {
			return fail("memory_health", err), out, nil
		}
		// The ledger of the answers' bytes stands on this answer alone: a bundle's answer is its state, the same
		// byte for byte between two of its writes, and a table that counts the call that reads it is not.
		all, err := s.svc.AnswerBytes(ctx, tok, time.Now())
		if err != nil {
			return fail("memory_health", err), out, nil
		}
		lines := all
		if out.MoreTools = len(lines) > healthByteLines; out.MoreTools {
			lines = lines[:healthByteLines]
		}
		out.Bytes = lines
		// A line is never cut under its figures: the lines that fit stay whole,
		// the first ones; the rest are read by name. They are fitted under the answer without the
		// lines of the bytes and with more_tools standing, as it stands when a line goes: the figures
		// are this answer's own, and the ledger never costs a bundle its line.
		under := func(kept []healthLine) any {
			c := out
			c.Bundles, c.Bytes, c.MoreTools = kept, nil, len(all) > 0
			return &c
		}
		out.Bundles = fitRows(s, bundles, under)
		if len(out.Bundles) < len(bundles) {
			// The fields of the truncation are a part of the answer they are measured with: the bundles are fitted again under them.
			out.Truncated, out.RestIn = true, healthRestNamed
			out.Bundles = fitRows(s, bundles, under)
		}
		// The lines of the bytes are fitted last, under everything the answer carries — the bundles kept and the fields of
		// the truncation among them — so what stands fits the budget; eight lines are a ceiling, not a promise.
		out.Bytes = fitRows(s, lines, func(kept []service.AnswerTool) any {
			c := out
			c.Bytes, c.MoreTools = kept, len(kept) < len(all)
			return &c
		})
		out.MoreTools = len(out.Bytes) < len(all)
		return nil, out, nil
	}
	if in.Review == "" {
		h, err := s.svc.Hygiene(ctx, tok, in.Bundle)
		if err != nil {
			return fail("memory_health", err), out, nil
		}
		out.Hygiene = hygieneViewOf(h, in.Detail)
		out.fitSummary(s)
		return nil, out, nil
	}
	at, res := reviewAfter(&in)
	if res != nil {
		return res, out, nil
	}
	h, rev, err := s.svc.ReviewHygiene(ctx, tok, in.Bundle, in.Review)
	if err != nil {
		return fail("memory_health", err), out, nil
	}
	out.Hygiene = hygieneViewOf(h, in.Detail)
	window := reviewWindowOf(&in, rev, at)
	out.Review = reviewPageOf(rev, window.rows, window.more, &in)
	out.fitSummary(s)
	if res := out.fitReview(s, rev, &in, window); res != nil {
		return res, healthOutput{}, nil
	}
	return nil, out, nil
}

// healthFix answers a fix of the review's mechanical reason: the plan (fix dry-run) or the plan written (fix apply,
// under confirm, by a token that may write). The answer is the fix alone beside the provider's state — the hygiene and
// the review are another call's. The rows are fitted to the byte budget from the end; the cursor is none: a page is
// the first limit concepts, and the next call goes on from what stands, the written ones no longer candidates.
func (s *Server) healthFix(ctx context.Context, tok *store.Token, in *healthInput, out healthOutput) (*gomcp.CallToolResult, healthOutput, error) {
	switch {
	case in.Fix != healthFixDryRun && in.Fix != fixApply:
		return invalid("memory_health", "fix is %s or %s", healthFixDryRun, fixApply), out, nil
	case in.Review == "" || in.Review == service.ReviewAll:
		return invalid("memory_health", "a fix is of one mechanical reason: name %s or %s in review", service.ReviewLinksToDeprecated, service.ReviewDanglingLink), out, nil
	case in.Cursor != "":
		return invalid("memory_health", "a fix takes no cursor: its page is the first limit concepts, and the next call goes on from what stands"), out, nil
	}
	if in.Fix == fixApply {
		if !in.Confirm {
			return invalid("memory_health", "fix: apply writes; confirm: true is needed — fix: dry-run answers the edits first"), out, nil
		}
		if _, res := s.require(ctx, store.ScopeWrite); res != nil {
			return res, out, nil
		}
	}
	limit := in.Limit
	if limit == 0 {
		limit = service.FixPageMax
	}
	rep, err := s.svc.FixReview(ctx, tok, in.Bundle, in.Review, in.Fix == fixApply, limit)
	if err != nil {
		return fail("memory_health", err), out, nil
	}
	out.Fix = rep
	rows := fitRows(s, rep.Rows, func(kept []service.FixRow) any {
		c := out
		fixed := *rep
		fixed.Rows, fixed.More = kept, rep.More || len(kept) < len(rep.Rows)
		c.Fix = &fixed
		return &c
	})
	if len(rows) < len(rep.Rows) {
		fixed := *rep
		fixed.Rows, fixed.More = rows, true
		out.Fix = &fixed
	}
	return nil, out, nil
}

// reviewAfter is where a review's page starts: the position its cursor names,
// behind the last candidate a page returned — nil for the first candidate. A cursor of another review —
// another bundle, or another reason — is refused, not continued; without a
// cursor the page starts at the first candidate.
func reviewAfter(in *healthInput) (*cursor, *gomcp.CallToolResult) {
	if in.Cursor == "" {
		return nil, nil
	}
	c, err := decodeCursor(in.Cursor)
	switch {
	case err != nil:
		return nil, invalid("memory_health", "%w; ask again without cursor", err)
	case c.Listing != listingReview || c.Bundle != in.Bundle || c.Review != in.Review:
		return nil, invalid("memory_health", "the cursor belongs to another review (another bundle or reason); start again without it")
	}
	return &c, nil
}

// reviewWindow is a review's page before the byte budget: its candidates from
// the cursor's position to the limit, and whether more follow the page.
type reviewWindow struct {
	rows []service.ReviewCandidate
	more bool
}

// reviewWindowOf is the page the limit makes of a review at the position the
// cursor names, nil for the first. A candidate stands at the place of its first reason in the
// order of the reasons and by its path: the page opens behind that place.
func reviewWindowOf(in *healthInput, rev *service.Review, at *cursor) reviewWindow {
	limit := in.Limit
	if limit <= 0 {
		limit = defaultReviewPage
	}
	w := reviewWindow{rows: make([]service.ReviewCandidate, 0, min(limit, len(rev.Candidates)))}
	for _, c := range rev.Candidates {
		place := service.ReviewPlace(c.Reasons[0].Rule)
		if at != nil && (place < at.Place || (place == at.Place && c.Path <= at.After)) {
			continue
		}
		if len(w.rows) == limit {
			w.more = true
			break
		}
		w.rows = append(w.rows, c)
	}
	return w
}

// reviewPageOf is the answer's review for the candidates kept: the bundle's
// figures, and the cursor behind the last one kept when more follows it — by
// the limit or by the budget.
func reviewPageOf(rev *service.Review, rows []service.ReviewCandidate, more bool, in *healthInput) *reviewPage {
	p := &reviewPage{Total: rev.Total, ByReason: rev.ByReason, Candidates: rows}
	if more && len(rows) > 0 {
		last := &rows[len(rows)-1]
		p.NextCursor = encodeCursor(&cursor{Bundle: in.Bundle, After: last.Path, Listing: listingReview,
			Review: in.Review, Place: service.ReviewPlace(last.Reasons[0].Rule)})
	}
	return p
}

// fitReview fits a review's answer to the byte budget once the summary's rows
// went as fitSummary cuts them: the page then loses candidates from its end,
// and the cursor follows the last one kept — the rest is the next page, not
// the console. The prefixes of the page are measured from the longest, each
// as the answer it would be with its own cursor, and the first that fits is
// kept: the cursor carries the last path kept, so a longer prefix can be the
// shorter answer. The page's cap (100) bounds how many are measured. The
// answer is never left over the budget, with a candidate or without one: the
// figures alone under a budget that holds them not are an error naming the
// budget — a page that fits, empty or not, is a success.
func (o *healthOutput) fitReview(s *Server, rev *service.Review, in *healthInput, w reviewWindow) *gomcp.CallToolResult {
	if s.fits(o) {
		return nil
	}
	for n := len(w.rows); n > 0; n-- {
		o.Review = reviewPageOf(rev, w.rows[:n], w.more || n < len(w.rows), in)
		if s.fits(o) {
			return nil
		}
	}
	if len(w.rows) == 0 {
		return fail("memory_health", fmt.Errorf("the byte budget (%d bytes) cannot hold the review's figures beside the summary; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes))
	}
	return fail("memory_health", fmt.Errorf("the byte budget (%d bytes) cannot hold one candidate beside the figures; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes))
}

// healthLines is a line for every bundle the token may read — a restricted
// token's foreign bundles are not listed, as they are not in its reads.
func (s *Server) healthLines(ctx context.Context, tok *store.Token) ([]healthLine, error) {
	bundles, err := s.svc.ListBundles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bundles: %w", err)
	}
	lines := []healthLine{}
	for i := range bundles {
		if !tok.AllowsBundle(bundles[i].ID) {
			continue
		}
		h, err := s.svc.Hygiene(ctx, tok, bundles[i].Slug)
		if err != nil {
			return nil, fmt.Errorf("hygiene of bundle %s: %w", bundles[i].Slug, err)
		}
		lines = append(lines, healthLineOf(h))
	}
	return lines, nil
}

// healthLineOf is a bundle's summary as a line: its counts, none of its rows.
func healthLineOf(h *service.Hygiene) healthLine {
	return healthLine{
		Bundle: h.Bundle, Concepts: h.Concepts, Current: h.Current, Errors: h.Errors, Warnings: h.Warnings,
		Islands: h.Islands, Giants: h.Giants, DanglingLinks: h.DanglingLinks, MissingTargets: h.MissingTargets,
		Stale: h.Stale,
	}
}

// hygieneHeavy are the five heavy parts of a bundle's summary, as its JSON names them: nobody asked for them
// in the period measured (2026-12-30), and an answer carried them to every caller.
var hygieneHeavy = []string{"most_wanted", "keys", "by_folder", "by_type", "by_writer"}

// hygieneView is the summary of the bundle named as the tool writes it: the counts always, the five heavy
// parts when detail was asked. The summary's own type writes an empty part as null or an empty list, which a
// reader takes for "none": the slim answer leaves them out, and the schema's properties say they can come.
type hygieneView struct {
	*service.Hygiene
	detail bool
}

// hygieneViewOf is the summary as the call asked it: whole with detail, its counts alone without.
func hygieneViewOf(h *service.Hygiene, detail bool) *hygieneView {
	return &hygieneView{Hygiene: h, detail: detail}
}

// MarshalJSON is the summary whole with detail; without it, the counts alone, their keys in alphabetical
// order — the five are cut out of the written summary, not reshaped by hand.
func (v hygieneView) MarshalJSON() ([]byte, error) {
	whole, err := json.Marshal(v.Hygiene)
	if v.detail || err != nil {
		if err != nil {
			return nil, fmt.Errorf("the hygiene summary: %w", err)
		}
		return whole, nil
	}

	if err != nil {
		return nil, fmt.Errorf("the hygiene summary: %w", err)
	}
	parts := map[string]json.RawMessage{}
	if err := json.Unmarshal(whole, &parts); err != nil {
		return nil, fmt.Errorf("the hygiene summary: %w", err)
	}
	for _, heavy := range hygieneHeavy {
		delete(parts, heavy)
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return nil, fmt.Errorf("the hygiene summary: %w", err)
	}
	return b, nil
}

// fitSummary cuts the summary's rows to the byte budget. The figures stay;
// what goes first is the end of the summary — the rows by writer, then by
// type, by folder, the unknown keys and the missing targets — each table to
// its longest prefix that fits, so the rows kept are the largest of it. From
// the first row that goes the answer says so and where the whole is read
// (`truncated`, `rest_in`), and both are measured with the rows that stay: the
// answer is never left over the budget by its own way of saying a row went.
// A review's page beside the summary is kept whole here: it is the page's own
// to lose candidates (fitReview). Without detail the five tables are out of
// the answer already: a row of theirs cut shrinks nothing, so the summary
// stands as it is — and `truncated` with the console's `rest_in` is not set,
// since no row the answer shows went; a review's page over the budget is
// fitted by fitReview, whose cursor says where the rest is.
func (o *healthOutput) fitSummary(s *Server) {
	if !o.Hygiene.detail {
		return
	}
	h := o.Hygiene.HygieneSummary
	asIs := func() any {
		c := *o
		c.Hygiene = &hygieneView{Hygiene: &service.Hygiene{HygieneSummary: h}, detail: o.Hygiene.detail}
		return &c
	}
	if s.fits(asIs()) {
		return
	}
	o.Truncated, o.RestIn = true, healthRestConsole
	gone := false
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
		gone = cut() || gone
	}
	o.Hygiene.HygieneSummary = h
	if !gone {
		o.Truncated, o.RestIn = false, ""
	}
}

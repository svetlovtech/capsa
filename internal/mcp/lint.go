package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// okf_lint over service/lint.go: the linter never refuses a concept; it tells an agent what a consumer
// will make of a file, and offers the safe fixes. It is not marked read-only because fix: apply
// writes: a host that auto-approves reads must still ask before a fix is stored.

// lintSourceContent marks a report over a draft: the rules of one file, with
// nothing of the bundle around it.
const lintSourceContent = "content"

// fixApply is the fix mode that stores the safe fixes; none and dry_run only show them.
const fixApply = "apply"

// fixDryRun is the fix mode that only shows the safe fixes.
const fixDryRun = "dry_run"

var lintTool = &gomcp.Tool{
	Name:  "okf_lint",
	Title: "Lint a bundle",
	Description: "Before you store a draft (content, with path as its id), or to judge a bundle or one concept (bundle and path), check OKF conformance: errors are non-conformance, warnings what an agent trips on. " +
		"Changes nothing unless fix is apply (write scope, a whole bundle).",
	Annotations: &additive,
	InputSchema: json.RawMessage(lintSchema),
}

type lintInput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Content string `json:"content"`
	Fix     string `json:"fix"`
}

type lintOutput struct {
	service.LintReport
	// Fixes are what apply stored, or what it would change in a dry run: a
	// path, the fixes, and the version (0 in a dry run).
	Fixes []service.FixedConcept `json:"fixes,omitempty"`
	// Truncated says the findings were cut to the byte budget;
	// FindingsTotal is how many the lint found.
	Truncated     bool `json:"truncated,omitempty"`
	FindingsTotal int  `json:"findings_total,omitempty"`
}

func (s *Server) lint(ctx context.Context, _ *gomcp.CallToolRequest, in lintInput) (*gomcp.CallToolResult, lintOutput, error) {
	var out lintOutput
	if res := lintFixMode(in.Fix); res != nil {
		return res, out, nil
	}
	// A draft: the rules of one file, with nothing of the bundle around it.
	if in.Content != "" {
		return s.lintDraft(in)
	}
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	if in.Fix == fixApply {
		// The service writes the fixes under the calling token; the write
		// scope is the transport's to check.
		if tok, res = s.require(ctx, store.ScopeWrite); res != nil {
			return res, out, nil
		}
	}
	if res := s.lintBundle(ctx, tok, in, &out); res != nil {
		return res, out, nil
	}
	out.fitFindings(s)
	return nil, out, nil
}

// lintFixMode refuses a fix mode the tool does not know: none, dry_run or apply.
func lintFixMode(fix string) *gomcp.CallToolResult {
	switch fix {
	case "", "none", fixDryRun, fixApply:
		return nil
	}
	return invalid("okf_lint", "unknown fix %q: none, dry_run or apply", fix)
}

// lintDraft lints a draft: the rules of one file, with nothing of the bundle
// around it. A draft is never fixed here — a fix is stored, and a draft is not.
func (s *Server) lintDraft(in lintInput) (*gomcp.CallToolResult, lintOutput, error) {
	var out lintOutput
	fixing := in.Fix == fixDryRun || in.Fix == fixApply
	if in.Bundle != "" {
		return invalid("okf_lint", "give content (a draft) or bundle (a stored bundle), not both — a draft is content + path alone"), out, nil
	}
	if fixing {
		return invalid("okf_lint", "a draft cannot be fixed here: fix works on a stored bundle (write the fixed text with memory_store)"), out, nil
	}
	if in.Path == "" {
		return invalid("okf_lint", "a draft needs path beside content: the concept id memory_store would store it under"), out, nil
	}
	findings := s.svc.LintContent(in.Path, in.Content, okf.LintOptions{})
	if findings == nil {
		findings = []okf.Finding{}
	}
	out.LintReport = service.LintReport{Source: lintSourceContent, Findings: findings, Files: 1}
	out.count(findings)
	return nil, out, nil
}

// lintBundle lints a stored bundle — with its safe fixes when the mode is a
// fix — and keeps one concept's findings when the call names a path. A refusal
// or a failure is the answer; nil when the report is in out.
func (s *Server) lintBundle(ctx context.Context, tok *store.Token, in lintInput, out *lintOutput) *gomcp.CallToolResult {
	var (
		rep   *service.LintReport
		fixed []service.FixedConcept
		err   error
	)
	if in.Fix == fixDryRun || in.Fix == fixApply {
		if in.Path != "" {
			return invalid("okf_lint", "fix works on a whole bundle: drop path, or lint the concept without fix")
		}
		if rep, fixed, err = s.svc.FixBundle(ctx, tok, in.Bundle, in.Fix == fixApply); err != nil {
			return fail("okf_lint", err)
		}
		out.Fixes = fixed
	} else if rep, err = s.svc.LintBundle(ctx, tok, in.Bundle, okf.LintOptions{}); err != nil {
		return fail("okf_lint", err)
	}
	out.LintReport = *rep
	return s.lintConcept(ctx, tok, in, out)
}

// lintConcept keeps the findings of the one concept a path names: the service
// lints the whole bundle (the rules that need the neighbours run), and a
// missing concept is an error, never an empty report that reads as clean.
func (s *Server) lintConcept(ctx context.Context, tok *store.Token, in lintInput, out *lintOutput) *gomcp.CallToolResult {
	if in.Path == "" {
		return nil
	}
	if _, err := s.svc.GetConcept(ctx, tok, in.Bundle, in.Path); err != nil {
		return s.notFoundFailure(ctx, "okf_lint", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err)
	}
	onlyPath(&out.LintReport, in.Path)
	return nil
}

// fitFindings cuts the findings to the byte budget — the longest prefix that fits — and says so with
// truncated and the count the lint found. When the ranked missing targets alone are over the budget,
// the least wanted go first: from the end of the ranking.
func (o *lintOutput) fitFindings(s *Server) {
	if o.Findings == nil {
		o.Findings = []okf.Finding{}
	}
	findings := func(rows []okf.Finding) any {
		c := *o
		c.Findings = rows
		return &c
	}
	total := len(o.Findings)
	o.Findings = fitRows(s, o.Findings, findings)
	if total > 0 && len(o.Findings) == 0 {
		if targets := fitRows(s, o.MissingTargets, func(ts []okf.MissingTarget) any {
			c := *o
			c.MissingTargets = ts
			return &c
		}); len(targets) < len(o.MissingTargets) {
			o.MissingTargets = targets
			o.Findings = fitRows(s, o.Findings, findings)
		}
	}
	if len(o.Findings) < total {
		o.Truncated, o.FindingsTotal = true, total
	}
}

// count totals findings by severity.
func (o *lintOutput) count(findings []okf.Finding) {
	for _, f := range findings {
		switch f.Severity {
		case okf.SeverityError:
			o.Errors++
		case okf.SeverityWarning:
			o.Warnings++
		case okf.SeverityInfo:
			o.Infos++
		}
	}
}

// onlyPath keeps the findings about one concept and counts them again: a missing concept is an error,
// never an empty report that reads as clean. The missing targets are the bundle's demand, not the
// concept's: they stay with the report of the whole bundle.
func onlyPath(rep *service.LintReport, path string) {
	rep.MissingTargets = nil
	id := service.NormalizePath(path)
	kept := rep.Findings[:0]
	for _, f := range rep.Findings {
		if f.Path == id || f.Path == id+".md" {
			kept = append(kept, f)
		}
	}
	rep.Findings = kept
	rep.Errors, rep.Warnings, rep.Infos = 0, 0, 0
	out := lintOutput{LintReport: *rep}
	out.count(kept)
	rep.Errors, rep.Warnings, rep.Infos = out.Errors, out.Warnings, out.Infos
	rep.Files = 1
}

// lintCounts is what the linter found in what a write stored, as an import counts it: errors and
// warnings, never the infos. Nil when there are neither.
func (s *Server) lintCounts(v *service.ConceptView) *service.LintCounts {
	var c service.LintCounts
	for _, f := range s.svc.LintContent(v.Path, v.Content, okf.LintOptions{}) {
		switch f.Severity {
		case okf.SeverityError:
			c.Errors++
		case okf.SeverityWarning:
			c.Warnings++
		case okf.SeverityInfo:
			// Worth knowing, not worth a write's answer saying so.
		}
	}
	if c.Errors == 0 && c.Warnings == 0 {
		return nil
	}
	return &c
}

// lintErrors is what the linter refuses a write for: the findings of the severity error in a content as it
// would be stored, by the rules of one file — read as the counts of a stored write read them. Nil when
// there is none: a warning and an info cost a write nothing.
func (s *Server) lintErrors(path, content string) []okf.Finding {
	var errs []okf.Finding
	for _, f := range s.svc.LintContent(path, content, okf.LintOptions{}) {
		if f.Severity == okf.SeverityError {
			errs = append(errs, f)
		}
	}
	return errs
}

// lintRefusal is the answer to a content the linter answers with an error: nothing is written. where is
// the path, or an item of a list as itemRefusal words one. The text says the count of the errors, then
// the findings — each its id, its line and its sentence — as many as the byte budget holds; the rest are
// counted, with the errors the list's other items carry (elsewhere in elsewhereN items), which are
// never printed. A sentence is the linter's own: it may name a key or a heading, never the content.
func (s *Server) lintRefusal(where string, findings []okf.Finding, elsewhere, elsewhereN int) *gomcp.CallToolResult {
	answer := func(shown []okf.Finding) *gomcp.CallToolResult {
		text := fmt.Sprintf("%s: %d error%s of the linter, nothing stored", where, len(findings), plural(len(findings)))
		if parts := findingLines(shown); len(parts) > 0 {
			text += ": " + strings.Join(parts, "; ")
		}
		if more := len(findings) - len(shown); more > 0 {
			text += fmt.Sprintf(" (and %d more)", more)
		}
		if elsewhere > 0 {
			text += fmt.Sprintf("; %d error%s in %d other item%s, not printed", elsewhere, plural(elsewhere), elsewhereN, plural(elsewhereN))
		}
		return invalid("memory_store", "%s", text)
	}
	return answer(fitRows(s, findings, func(rows []okf.Finding) any { return answer(rows) }))
}

// findingLines is the findings as a refusal prints them: the rule's id, its line (the file as a whole
// has none), and its sentence.
func findingLines(findings []okf.Finding) []string {
	lines := make([]string, 0, len(findings))
	for _, f := range findings {
		line := f.Rule
		if f.Line > 0 {
			line += fmt.Sprintf(" line %d", f.Line)
		}
		lines = append(lines, line+": "+f.Message)
	}
	return lines
}

// plural is "" for one and "s" for any other count.
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

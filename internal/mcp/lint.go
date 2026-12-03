package mcp

import (
	"context"
	"encoding/json"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// okf_lint over service/lint.go. The linter never refuses a concept; it
// tells an agent what a consumer will make of a file, and offers the safe
// fixes. It is not marked read-only because fix: apply writes: a host that
// auto-approves reads must still ask before a fix is stored.

// lintSourceContent marks a report over a draft: the rules of one file, with
// nothing of the bundle around it.
const lintSourceContent = "content"

var lintTool = &gomcp.Tool{
	Name: "okf_lint",
	Description: "Check OKF conformance before you rely on a file: a stored bundle (bundle), one stored concept (bundle and path), " +
		"or a draft you are about to memory_put (content, with path as its id). errors mean non-conformance, warnings what an agent trips on, info is worth knowing. " +
		"Does not refuse anything and changes nothing unless fix is apply (the write scope; a whole bundle, no path); dry_run says what apply would change. " +
		"Example: okf_lint({content:\"---\\ntype: How-to\\n---\\n...\", path:\"howto/deploy\"})",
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
	switch in.Fix {
	case "", "none", "dry_run", "apply":
	default:
		return invalid("okf_lint", "unknown fix %q: none, dry_run or apply", in.Fix), out, nil
	}
	fixing := in.Fix == "dry_run" || in.Fix == "apply"

	// A draft: the rules of one file, with nothing of the bundle around it.
	if in.Content != "" {
		if in.Bundle != "" {
			return invalid("okf_lint", "give content (a draft) or bundle (a stored bundle), not both"), out, nil
		}
		if fixing {
			return invalid("okf_lint", "a draft cannot be fixed here: fix works on a stored bundle (write the fixed text with memory_put)"), out, nil
		}
		if in.Path == "" {
			return invalid("okf_lint", "a draft needs path: the concept id memory_put would store it under"), out, nil
		}
		findings := s.svc.LintContent(in.Path, in.Content, okf.LintOptions{})
		if findings == nil {
			findings = []okf.Finding{}
		}
		out.LintReport = service.LintReport{Source: lintSourceContent, Findings: findings, Files: 1}
		out.count(findings)
		return nil, out, nil
	}

	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	if in.Fix == "apply" {
		// The service writes the fixes under the calling token; the write
		// scope is the transport's to check.
		if tok, res = s.require(ctx, store.ScopeWrite); res != nil {
			return res, out, nil
		}
	}
	var (
		rep   *service.LintReport
		fixed []service.FixedConcept
		err   error
	)
	if fixing {
		if in.Path != "" {
			return invalid("okf_lint", "fix works on a whole bundle: drop path, or lint the concept without fix"), out, nil
		}
		if rep, fixed, err = s.svc.FixBundle(ctx, tok, in.Bundle, in.Fix == "apply"); err != nil {
			return fail("okf_lint", err), out, nil
		}
		out.Fixes = fixed
	} else if rep, err = s.svc.LintBundle(ctx, tok, in.Bundle, okf.LintOptions{}); err != nil {
		return fail("okf_lint", err), out, nil
	}
	out.LintReport = *rep
	if in.Path != "" {
		// One concept: the service lints the bundle (the rules that need
		// the neighbours run); the report keeps that path's findings.
		if _, err := s.svc.GetConcept(ctx, tok, in.Bundle, in.Path); err != nil {
			return fail("okf_lint", err), out, nil
		}
		onlyPath(&out.LintReport, in.Path)
	}
	if out.Findings == nil {
		out.Findings = []okf.Finding{}
	}
	total := len(out.Findings)
	out.Findings = fitRows(s, out.Findings, func(rows []okf.Finding) any {
		o := out
		o.Findings = rows
		return &o
	})
	if len(out.Findings) < total {
		out.Truncated, out.FindingsTotal = true, total
	}
	return nil, out, nil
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

// onlyPath keeps the findings about one concept and counts them again: a
// missing concept is an error, never an empty report that reads as clean.
func onlyPath(rep *service.LintReport, path string) {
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

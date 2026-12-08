package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
)

// Formats of `capsa lint --format`.
const (
	formatText  = "text"
	formatJSON  = "json"
	formatSARIF = "sarif"
)

// cliLintActor is who `capsa lint --slug --fix --yes` writes as.
const cliLintActor = "cli:lint"

// newLintCmd is `capsa lint`: check an OKF bundle — a directory, or one
// stored in the database — against the spec and the capsa model, and offer
// the fixes that are deterministic and lossless.
func newLintCmd(c *cli) *cobra.Command {
	var dir, slug, format string
	var exclude []string
	var listRules, strict, fix, yes bool
	cmd := &cobra.Command{
		Use:   "lint (--dir PATH | --slug SLUG) [--format text|json|sarif] [--strict] [--fix [--yes]]",
		Short: "Lint an OKF bundle: a directory, or a stored bundle",
		Long: `capsa lint checks a bundle against the OKF v0.3 spec and the capsa Task model.

An error means the bundle is not conformant, or a file cannot be read as OKF. A warning is a SHOULD of
the spec that is violated, or something an agent will trip on. An info is worth knowing: trust,
staleness, history, structure. The spec is permissive on purpose: a conformant bundle has zero errors
however ugly it is. ` + "`capsa lint --rules`" + ` lists every rule.

Exit status: 0 without errors; 1 with errors, with warnings under --strict, or when a --fix dry run
would change something; 2 for a usage error.`,
		Args: cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// The flags are parsed by now: a mistake in invoking the command
			// is answered before any configuration is read.
			if err := lintFlagsUsage(format, listRules, fix, yes); err != nil || listRules {
				return err // a misuse; or the rule list, which needs no target
			}
			if err := lintTargetUsage(dir, slug); err != nil || slug == "" {
				return err // a misuse; or a directory, which needs no configuration
			}
			if err := lintExcludeUsage(exclude, dir); err != nil {
				return err
			}
			return cmd.Parent().PersistentPreRunE(cmd, nil)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if listRules {
				return printRules(cmd.OutOrStdout(), format)
			}
			if dir != "" {
				return lintDirectory(cmd, dir, exclude, format, strict, fix, yes)
			}
			return lintStored(c, cmd, slug, format, strict, fix, yes)
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "bundle directory (OKF markdown tree)")
	cmd.Flags().StringArrayVarP(&exclude, "exclude", "e", nil,
		"with --dir: leave what the pattern names out of the bundle (repeatable; a name at any depth, a directory with its tree)")
	cmd.Flags().StringVarP(&slug, "slug", "s", "", "bundle slug (a stored bundle)")
	cmd.Flags().StringVarP(&format, "format", "f", formatText, "output: text, json, or sarif (2.1.0, for code scanning)")
	cmd.Flags().BoolVarP(&listRules, "rules", "r", false, "list the rules (id, severity, description) and exit")
	cmd.Flags().BoolVar(&strict, "strict", false, "warnings fail too")
	cmd.Flags().BoolVar(&fix, "fix", false, "apply the fixes that are deterministic and lossless; a dry run without --yes")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "write the fixes (the directory, or new versions of the concepts)")
	return cmd
}

// writeJSON is printJSON to a writer the tests can capture.
func writeJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func printRules(w io.Writer, format string) error {
	rules := okf.Rules()
	if format == formatJSON {
		writeJSON(w, rules)
		return nil
	}
	p := printer{w: w}
	for _, r := range rules {
		p.printf("%-11s %-8s %-28s %s\n", r.ID, r.Severity, r.Section, r.Description)
	}
	return p.err
}

// printer writes a report line by line and keeps the first error: a closed
// stdout is one failure, not seven.
type printer struct {
	w   io.Writer
	err error
}

func (p *printer) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

// lintFlagsUsage refuses the --format and the --fix flags as they cannot go
// together; the rule list is asked for by itself.
func lintFlagsUsage(format string, listRules, fix, yes bool) error {
	switch {
	case format != formatText && format != formatJSON && format != formatSARIF:
		return usagef("--format is text, json or sarif, got %q", format)
	case listRules:
		return nil
	case yes && !fix:
		return usagef("--yes confirms --fix")
	case fix && format == formatSARIF:
		return usagef("--fix cannot print sarif: a fix plan is not a finding")
	}
	return nil
}

// lintTargetUsage refuses a lint without a target, or with both of them.
func lintTargetUsage(dir, slug string) error {
	switch {
	case dir == "" && slug == "":
		return usagef("lint needs --dir or --slug")
	case dir != "" && slug != "":
		return usagef("lint takes --dir or --slug, not both")
	}
	return nil
}

// lintExcludeUsage refuses --exclude without --dir: its patterns are read
// against a directory, and a stored bundle has none.
func lintExcludeUsage(exclude []string, dir string) error {
	if len(exclude) > 0 && dir == "" {
		return usagef("--exclude is read against --dir: its patterns name paths of a directory, and a stored bundle has none")
	}
	return nil
}

// lintDirectory lints a bundle directory — without what the excludes name,
// which the scan leaves out before the lint and the hygiene both read it. A
// file the scan cannot read is a finding, not the end of the lint.
func lintDirectory(cmd *cobra.Command, dir string, exclude []string, format string, strict, fix, yes bool) error {
	b, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Lenient: true, Exclude: exclude})
	if err != nil {
		return fmt.Errorf("lint: %w", err)
	}
	report, err := lintScanned(dir, b)
	if err != nil {
		return err
	}
	if !fix {
		// The block over the report and the scanned concepts: the one
		// grouping a stored bundle goes through too, with no backlog.
		h := okf.HygieneOf(dir, &report.LintReport, okf.FactsOf(b.Concepts))
		return printWithHygiene(cmd.OutOrStdout(), format, report, h, nil, directoryReport{LintReport: report, Hygiene: h}, strict)
	}
	report, applied, err := fixDirectory(dir, exclude, report, yes)
	if err != nil {
		return err
	}
	return printFixRun(cmd.OutOrStdout(), format, report, fixedOf(applied), !yes, strict)
}

// fixDirectory applies the fixes of a directory's report. Without yes
// nothing is written: the report is the one linted and `applied` is the plan.
// With it the fixed files are written, the directory is linted again — the
// same scan, the same excludes — and the report is what is left.
func fixDirectory(dir string, exclude []string, report *service.LintReport, yes bool) (*service.LintReport, []string, error) {
	rt, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("lint: %w", err)
	}
	defer func() { _ = rt.Close() }()
	files := map[string][]byte{}
	for _, f := range report.Fixable() {
		raw, err := rt.ReadFile(f.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("lint: %w", err)
		}
		files[f.Path] = raw
	}
	changed, applied, err := okf.ApplyFixes(report.Fixable(), files)
	if err != nil {
		return nil, nil, fmt.Errorf("lint: %w", err)
	}
	if !yes {
		return report, applied, nil
	}
	if err := writeChanged(rt, changed); err != nil {
		return nil, nil, err
	}
	b, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Lenient: true, Exclude: exclude})
	if err != nil {
		return nil, nil, fmt.Errorf("lint: %w", err)
	}
	after, err := lintScanned(dir, b)
	if err != nil {
		return nil, nil, err
	}
	return after, applied, nil
}

// writeChanged writes every fixed file back through the root, with the mode
// it had: a symbolic link swapped into the directory cannot direct a write
// outside it.
func writeChanged(rt *os.Root, changed map[string][]byte) error {
	for p, content := range changed {
		info, err := rt.Stat(p)
		if err != nil {
			return fmt.Errorf("lint: %w", err)
		}
		f, err := rt.OpenFile(p, os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return fmt.Errorf("lint: %w", err)
		}
		_, werr := f.Write(content)
		cerr := f.Close()
		if werr != nil {
			return fmt.Errorf("lint: write %s: %w", p, werr)
		}
		if cerr != nil {
			return fmt.Errorf("lint: write %s: %w", p, cerr)
		}
	}
	return nil
}

// lintStored lints a stored bundle through the service: the CLI has no
// calling token, so every bundle is visible and the actor is cli:lint.
func lintStored(c *cli, cmd *cobra.Command, slug, format string, strict, fix, yes bool) error {
	svc, err := c.service()
	if err != nil {
		return err
	}
	if !fix {
		report, h, err := svc.LintHygieneAs(cmd.Context(), slug)
		if err != nil {
			return fmt.Errorf("lint: %w", err)
		}
		return printWithHygiene(cmd.OutOrStdout(), format, report, &h.HygieneSummary, &h.Backlog,
			storedReport{LintReport: report, Hygiene: h}, strict)
	}
	report, fixed, err := svc.FixBundleAs(cmd.Context(), cliLintActor, slug, yes)
	if err != nil {
		return fmt.Errorf("lint: %w", err)
	}
	return printFixRun(cmd.OutOrStdout(), format, report, fixed, !yes, strict)
}

func lintScanned(source string, b *okf.Bundle) (*service.LintReport, error) {
	rep, err := okf.LintBundle(b, okf.LintOptions{})
	if err != nil {
		return nil, fmt.Errorf("lint: %w", err)
	}
	return &service.LintReport{Bundle: source, OKFVersion: b.Version, Source: service.LintSourceDirectory, LintReport: *rep}, nil
}

// fixedOf groups what ApplyFixes reports ("path: fix") per file.
func fixedOf(applied []string) []service.FixedConcept {
	var out []service.FixedConcept
	for _, a := range applied {
		p, what, _ := strings.Cut(a, ": ")
		if len(out) > 0 && out[len(out)-1].Path == p {
			out[len(out)-1].Applied = append(out[len(out)-1].Applied, what)
			continue
		}
		out = append(out, service.FixedConcept{Path: p, Applied: []string{what}})
	}
	return out
}

// printWithHygiene writes a lint that carries its hygiene — a directory's or
// a stored bundle's, which is every lint without --fix — in the format
// asked for, then fails the command as the exit status needs: the text
// format prints the block after the verdict, the JSON document doc carries
// the summary under a "hygiene" key beside the report's (each door its own
// document, as each answers its own type) and SARIF is as it was. backlog is
// the stored bundle's, or nil for a directory, which has none: its block
// says so.
func printWithHygiene(w io.Writer, format string, report *service.LintReport, h *okf.HygieneSummary,
	backlog *service.HygieneBacklog, doc any, strict bool,
) error {
	switch format {
	case formatJSON:
		writeJSON(w, doc)
	case formatSARIF:
		writeJSON(w, sarifOf(report))
	default:
		p := &printer{w: w}
		printVerdict(p, report)
		printHygiene(p, h, backlog)
		if p.err != nil {
			return p.err
		}
	}
	return verdictOf(report, strict)
}

// storedReport is a stored bundle's JSON document: the report's keys as they
// were, then the hygiene under its own key — the summary with the backlog.
type storedReport struct {
	*service.LintReport
	Hygiene *service.Hygiene `json:"hygiene"`
}

// directoryReport is a directory's JSON document: the same, under the
// summary alone — no "backlog" key, a directory having no episode log.
type directoryReport struct {
	*service.LintReport
	Hygiene *okf.HygieneSummary `json:"hygiene"`
}

// hygieneColumns names the columns of the three tables of the hygiene
// block, once: the row's concepts, then the five signals a row counts.
const hygieneColumns = "concepts, islands, unknown_keys, giants, one_word_titles, no_description"

// hygieneOfNone ends the block of a directory: its line says there is no
// backlog, a consolidation queue being the store's.
const hygieneOfNone = "Backlog: none — a directory has no episode log.\n"

// printHygiene is the hygiene block of a bundle in the text format, after
// the verdict — the same lines for a directory and for a stored bundle: the
// counts a line, the unknown keys most used, the targets nobody wrote, the
// three tables — a row a line — and the backlog, which a directory has
// none of. Identifiers and counts alone, as the summary carries them.
func printHygiene(p *printer, h *okf.HygieneSummary, backlog *service.HygieneBacklog) {
	p.printf("Hygiene of %s: %d concepts (%d current); islands %d, unknown_keys %d, giants %d, one_word_titles %d, "+
		"shared_titles %d, no_description %d, unverified %d, stale %d, dangling_links %d, missing_targets %d.\n",
		h.Bundle, h.Concepts, h.Current, h.Islands, h.UnknownKeys, h.Giants, h.OneWordTitles, h.SharedTitles,
		h.NoDescription, h.Unverified, h.Stale, h.DanglingLinks, h.MissingTargets)
	if len(h.Keys) > 0 {
		p.printf("unknown keys most used: %s\n", unknownKeysOf(h.Keys))
	}
	if len(h.MostWanted) > 0 {
		p.printf("%s\n", wantedLine(h.MissingTargets, h.MostWanted))
	}
	printHygieneRows(p, "folder", h.ByFolder)
	printHygieneRows(p, "type", h.ByType)
	printHygieneRows(p, "writer", h.ByWriter)
	switch {
	case backlog == nil:
		p.printf(hygieneOfNone)
	case backlog.EpisodesWaiting == 0:
		p.printf("Backlog: nothing waiting.\n")
	default:
		oldest := ""
		if backlog.OldestAt != nil {
			oldest = ", the oldest at " + backlog.OldestAt.Format(time.RFC3339)
		}
		p.printf("Backlog: %d episodes waiting%s.\n", backlog.EpisodesWaiting, oldest)
	}
}

// unknownKeysOf names the unknown keys with the concepts carrying each.
func unknownKeysOf(ks []okf.HygieneKey) string {
	parts := make([]string, len(ks))
	for i, k := range ks {
		concepts := "concepts"
		if k.Concepts == 1 {
			concepts = "concept"
		}
		parts[i] = fmt.Sprintf("%s (%d %s)", k.Key, k.Concepts, concepts)
	}
	return strings.Join(parts, ", ")
}

// printHygieneRows is one table of the block: the columns named once, then
// a row a line, the most concepts first as the summary ranks them. An empty
// table prints nothing.
func printHygieneRows(p *printer, dimension string, rows []okf.HygieneGroup) {
	if len(rows) == 0 {
		return
	}
	p.printf("by %s (%s):\n", dimension, hygieneColumns)
	for _, g := range rows {
		p.printf("  %-16s %4d %4d %4d %4d %4d %4d\n", g.Key, g.Concepts, g.Islands, g.UnknownKeys, g.Giants,
			g.OneWordTitles, g.NoDescription)
	}
}

// wantedShown is how many missing targets the text format names.
const wantedShown = 5

// printText is the text format: a line per finding, then the verdict, and —
// when links point at targets that are not in the bundle — one line that
// ranks them: the knowledge the bundle itself asks for.
func printText(p *printer, report *service.LintReport) {
	printVerdict(p, report)
	if n := len(report.MissingTargets); n > 0 {
		p.printf("%s\n", wantedLine(n, report.MissingTargets))
	}
}

// printVerdict is the findings, a line each, then the verdict line: what
// the text formats share, with and without the hygiene block.
func printVerdict(p *printer, report *service.LintReport) {
	for _, f := range report.Findings {
		p.printf("%s\n", textOf(&f))
	}
	verdict := "conformant"
	if report.Errors > 0 {
		verdict = "not conformant"
	}
	p.printf("%d files checked: %d errors, %d warnings, %d info. The bundle is %s.\n",
		report.Files, report.Errors, report.Warnings, report.Infos, verdict)
}

// wantedLine is the line that names the targets nobody wrote — n of them —
// and the most wanted, with the links that point at them.
func wantedLine(n int, ts []okf.MissingTarget) string {
	targets := "link targets"
	if n == 1 {
		targets = "link target"
	}
	return fmt.Sprintf("%d %s nobody wrote; the most wanted: %s", n, targets, wantedOf(ts))
}

// wantedOf names the missing targets with the links that point at them, the
// first wantedShown at most; the report ranks them already.
func wantedOf(ts []okf.MissingTarget) string {
	if len(ts) > wantedShown {
		ts = ts[:wantedShown]
	}
	parts := make([]string, len(ts))
	for i, t := range ts {
		refs := "references"
		if t.References == 1 {
			refs = "reference"
		}
		parts[i] = fmt.Sprintf("%s (%d %s)", t.Target, t.References, refs)
	}
	return strings.Join(parts, ", ")
}

// printFixRun writes a --fix run in the format asked for, with what was —
// or would be — changed. A dry run that would change something exits 1, so a script
// notices that nothing was written.
func printFixRun(w io.Writer, format string, report *service.LintReport, fixed []service.FixedConcept, dryRun, strict bool) error {
	switch format {
	case formatJSON:
		writeJSON(w, map[string]any{"dry_run": dryRun, "fixes": fixed, "report": report})
	default:
		p := &printer{w: w}
		printText(p, report)
		if len(fixed) > 0 {
			head := "fixed"
			if dryRun {
				head = "would fix (nothing written; rerun with --yes)"
			}
			p.printf("%s:\n", head)
		}
		for _, f := range fixed {
			for _, what := range f.Applied {
				p.printf("  %s: %s\n", f.Path, what)
			}
		}
		if p.err != nil {
			return p.err
		}
	}
	if dryRun && len(fixed) > 0 {
		return fmt.Errorf("lint: %d file(s) would change; rerun with --yes to write them", len(fixed))
	}
	return verdictOf(report, strict)
}

func verdictOf(report *service.LintReport, strict bool) error {
	switch {
	case report.Errors > 0:
		return fmt.Errorf("lint: %d error(s): the bundle is not conformant", report.Errors)
	case strict && report.Warnings > 0:
		return fmt.Errorf("lint: %d warning(s) under --strict", report.Warnings)
	}
	return nil
}

// textOf is the text format: `path:line: severity [rule] message`; the
// bundle itself is `-`, and a finding about a file as a whole has no line.
func textOf(f *okf.Finding) string {
	p := f.Path
	if p == "" {
		p = "-"
	}
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d: %s [%s] %s", p, f.Line, f.Severity, f.Rule, f.Message)
	}
	return fmt.Sprintf("%s: %s [%s] %s", p, f.Severity, f.Rule, f.Message)
}

// SARIF 2.1.0, the subset GitHub Code Scanning reads (`gh code-scanning
// upload`): one run, the whole registry as the driver's rules, one result
// per finding with a location when the finding has a file.
type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	Version        string      `json:"version"`
	InformationURI string      `json:"informationUri"`
	Rules          []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID                   string       `json:"id"`
	Name                 string       `json:"name"`
	ShortDescription     sarifMessage `json:"shortDescription"`
	FullDescription      sarifMessage `json:"fullDescription"`
	DefaultConfiguration sarifLevel   `json:"defaultConfiguration"`
}

type sarifLevel struct {
	Level string `json:"level"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             sarifMessage      `json:"message"`
	Locations           []sarifLocation   `json:"locations,omitempty"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysical `json:"physicalLocation"`
}

type sarifPhysical struct {
	ArtifactLocation sarifArtifact `json:"artifactLocation"`
	Region           *sarifRegion  `json:"region,omitempty"`
}

type sarifArtifact struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

func sarifOf(report *service.LintReport) sarifLog {
	rules := okf.Rules()
	index := make(map[string]int, len(rules))
	sr := make([]sarifRule, len(rules))
	for i, r := range rules {
		index[r.ID] = i
		sr[i] = sarifRule{ID: r.ID, Name: r.Name, ShortDescription: sarifMessage{Text: r.Description},
			FullDescription:      sarifMessage{Text: r.Description + " (" + r.Section + ")"},
			DefaultConfiguration: sarifLevel{Level: sarifSeverity(r.Severity)}}
	}
	run := sarifRun{Tool: sarifTool{Driver: sarifDriver{
		Name: serverName, Version: buildVersion(), InformationURI: "https://github.com/svetlovtech/capsa", Rules: sr}}}
	for _, f := range report.Findings {
		res := sarifResult{RuleID: f.Rule, RuleIndex: index[f.Rule], Level: sarifSeverity(f.Severity),
			Message: sarifMessage{Text: f.Message},
			// Stable across runs, and across a line shift: the rule, the file
			// and what was found, never the line number.
			PartialFingerprints: map[string]string{"primaryLocationLineHash": fingerprint(&f)}}
		if f.Path != "" {
			res.Locations = []sarifLocation{{PhysicalLocation: sarifPhysical{
				ArtifactLocation: sarifArtifact{URI: f.Path}, Region: &sarifRegion{StartLine: f.Line}}}}
		}
		run.Results = append(run.Results, res)
	}
	return sarifLog{Schema: "https://json.schemastore.org/sarif-2.1.0.json", Version: "2.1.0", Runs: []sarifRun{run}}
}

// sarifNote is the SARIF level of an information.
const sarifNote = "note"

func sarifSeverity(s okf.Severity) string {
	switch s {
	case okf.SeverityError:
		return "error"
	case okf.SeverityWarning:
		return "warning"
	case okf.SeverityInfo:
		return sarifNote
	}
	return sarifNote
}

func fingerprint(f *okf.Finding) string {
	sum := sha256.Sum256([]byte(f.Rule + "\x00" + f.Path + "\x00" + f.Message))
	return hex.EncodeToString(sum[:])
}

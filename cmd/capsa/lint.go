package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/fetch"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
)

const (
	formatText  = "text"
	formatJSON  = "json"
	formatSARIF = "sarif"
)

const cliLintActor = "cli:lint"

func newLintCmd(c *cli) *cobra.Command {
	var dir, slug, format string
	var exclude []string
	var listRules, strict, fix, yes, checkURLs bool
	cmd := &cobra.Command{
		Use:   "lint (--dir PATH | --slug SLUG) [--format text|json|sarif] [--strict] [--fix [--yes]] [--check-urls]",
		Short: "Lint an OKF bundle: a directory, or a stored bundle",
		Long: `capsa lint checks a bundle against the OKF v0.3 spec and the capsa Task model.

An error means the bundle is not conformant, or a file cannot be read as OKF. A warning is a SHOULD of
the spec that is violated, or something an agent will trip on. An info is worth knowing: trust,
staleness, history, structure. --check-urls asks the external URLs of a concept whether they answer
(CAPSA-W010, a warning: no answer in ten seconds, a 404, a 410 or a 5xx), through the door memory_attach
fetches by: an address that is not on the public Internet is refused, not connected to, and is a URL that
cannot be reached — CAPSA_FETCH_ALLOW lifts the refusal; the setting is read on its own, and one that does
not load is the command's error. Without the flag the linter
makes no network call, and a stored bundle is never asked for. The spec is permissive on purpose: a conformant bundle has zero errors
however ugly it is. ` + "`capsa lint --rules`" + ` lists every rule.

Exit status: 0 without errors; 1 with errors, with warnings under --strict, or when a --fix dry run
would change something; 2 for a usage error.`,
		Args: cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// A wrong invocation is answered before any configuration is read.
			if err := lintFlagsUsage(format, listRules, fix, yes); err != nil || listRules {
				return err // a misuse; or the rule list, which needs no target
			}
			if err := lintTargetUsage(dir, slug); err != nil || slug == "" {
				return err // a misuse; or a directory, which needs no configuration
			}
			if err := lintCheckURLsUsage(checkURLs, slug); err != nil {
				return err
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
				return lintDirectory(cmd, dir, exclude, format, strict, fix, yes, checkURLs)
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
	cmd.Flags().BoolVar(&checkURLs, "check-urls", false, "ask the external URLs of a concept whether they answer (CAPSA-W010), through the door memory_attach fetches by: an address that is not on the public Internet is refused, and CAPSA_FETCH_ALLOW lifts it; without it the linter makes no network call. With --dir alone")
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

// printer keeps the first error: a closed stdout is one failure, not seven.
type printer struct {
	w   io.Writer
	err error
}

func (p *printer) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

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

func lintTargetUsage(dir, slug string) error {
	switch {
	case dir == "" && slug == "":
		return usagef("lint needs --dir or --slug")
	case dir != "" && slug != "":
		return usagef("lint takes --dir or --slug, not both")
	}
	return nil
}

func lintCheckURLsUsage(checkURLs bool, slug string) error {
	if checkURLs && slug != "" {
		return usagef("--check-urls is read against --dir: a stored bundle's lint makes no network call")
	}
	return nil
}

func lintExcludeUsage(exclude []string, dir string) error {
	if len(exclude) > 0 && dir == "" {
		return usagef("--exclude is read against --dir: its patterns name paths of a directory, and a stored bundle has none")
	}
	return nil
}

// lintDirectory lints a bundle directory. The scan leaves out what the
// excludes name before the lint and the hygiene both read it.
func lintDirectory(cmd *cobra.Command, dir string, exclude []string, format string, strict, fix, yes, checkURLs bool) error {
	b, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Lenient: true, Exclude: exclude})
	if err != nil {
		return fmt.Errorf("lint: %w", err)
	}
	var urls *http.Client // nil: CAPSA-W010 does not run and nothing is asked
	if checkURLs {
		// The fetch's door: a URL in another's hand is an address to refuse unless it is on the public Internet —
		// CAPSA_FETCH_ALLOW lifts the refusal, read as every door reads it: the env files in their order, then the
		// environment. The setting is read on its own: a directory's lint needs no server, so a setting of another
		// kind that does not load is not this command's to report — and does not hide this one; one of its own
		// that does not load is. The linter words a refusal as a URL that cannot be reached.
		allow, _, err := capsa.LoadFetchAllowFrom(os.Getenv("ENV_FILE"))
		if err != nil {
			return fmt.Errorf("lint: %w", err)
		}
		urls = fetch.Client(fetch.Options{Allow: allow, Timeout: urlAskTimeout})
	}
	report, err := lintScanned(cmd.Context(), dir, b, urls)
	if err != nil {
		return err
	}
	if !fix {
		// The one grouping a stored bundle goes through too.
		h := okf.HygieneOf(dir, &report.LintReport, okf.FactsOf(b.Concepts))
		return printWithHygiene(cmd.OutOrStdout(), format, report, h, directoryReport{LintReport: report, Hygiene: h}, strict)
	}
	report, applied, err := fixDirectory(cmd.Context(), dir, exclude, report, yes, urls)
	if err != nil {
		return err
	}
	return printFixRun(cmd.OutOrStdout(), format, report, fixedOf(applied), !yes, strict)
}

// fixDirectory applies the fixes of a directory's report. Without yes nothing
// is written: `applied` is the plan and the report is the one linted.
func fixDirectory(ctx context.Context, dir string, exclude []string, report *service.LintReport, yes bool, urls *http.Client) (*service.LintReport, []string, error) {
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
	after, err := lintScanned(ctx, dir, b, urls)
	if err != nil {
		return nil, nil, err
	}
	return after, applied, nil
}

// lintTempPrefix starts, and lintTempSuffix ends, the name of the temporary file a fix's bytes go into
// before the rename moves them over the original. The name is fixed and short — it is not grown from
// the original's — so a file whose name is as long as the filesystem admits (255 bytes on ext4, APFS
// and NTFS) is fixed as any other.
const (
	lintTempPrefix = ".lint-"
	lintTempSuffix = ".capsa-tmp"
)

// writeFixed is the one write a fix makes; a test's double fails it after the first bytes.
var writeFixed = func(f *os.File, content []byte) (int, error) { return f.Write(content) }

// writeChanged writes through the root: a symlink swapped in cannot direct a write outside it. Each
// file lands whole or not at all: a write that fails midway leaves the person's file as it was.
func writeChanged(rt *os.Root, changed map[string][]byte) error {
	for p, content := range changed {
		if err := writeWhole(rt, p, content); err != nil {
			return err
		}
	}
	return nil
}

// writeWhole writes content over name under the root: the bytes go to a temporary file beside it, fsync
// puts them on the disk, and the rename moves the file over the name. The original's mode is set on the
// temporary file after the creation, whose mode the umask cuts. A failure removes the temporary file and
// leaves the original untouched.
func writeWhole(rt *os.Root, name string, content []byte) error {
	info, err := rt.Stat(name)
	if err != nil {
		return fmt.Errorf("lint: %w", err)
	}
	tmp, f, err := createTempBeside(rt, name, info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("lint: %w", err)
	}
	_, werr := writeFixed(f, content)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = rt.Remove(tmp)
		return fmt.Errorf("lint: write %s: %w", name, err)
	}
	if err := rt.Chmod(tmp, info.Mode().Perm()); err != nil {
		_ = rt.Remove(tmp)
		return fmt.Errorf("lint: write %s: %w", name, err)
	}
	if err := rt.Rename(tmp, name); err != nil {
		_ = rt.Remove(tmp)
		return fmt.Errorf("lint: write %s: %w", name, err)
	}
	return nil
}

// createTempBeside creates a new file beside name, under the root: a dot-prefixed sibling with a random part,
// which the scanner passes over. The pathname is this write's alone — it is had with O_EXCL and never by
// removing a file for its name — so a file of the bundle's own that ends as a temporary file is left alone,
// and two runs over one directory never write through one pathname. A leftover of a run cut while it wrote
// stays where it is: it is over nothing, and the next write draws another name.
func createTempBeside(rt *os.Root, name string, perm fs.FileMode) (string, *os.File, error) {
	for range 10000 {
		var b [4]byte // eight hex characters of a random part
		if _, err := rand.Read(b[:]); err != nil {
			return "", nil, fmt.Errorf("random suffix: %w", err)
		}
		tmp := tempBeside(name, b)
		f, err := rt.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if errors.Is(err, fs.ErrExist) {
			continue // the name is taken: another is drawn
		}
		if err != nil {
			return "", nil, fmt.Errorf("create %s: %w", tmp, err)
		}
		return tmp, f, nil
	}
	return "", nil, fmt.Errorf("no free name beside %s", name)
}

// tempBeside is the name of the temporary file createTempBeside writes beside name: in its directory,
// under a fixed dot-prefixed basename with the random part.
func tempBeside(name string, rnd [4]byte) string {
	dir, _ := path.Split(name)
	return dir + lintTempPrefix + hex.EncodeToString(rnd[:]) + lintTempSuffix
}

// lintStored lints through the service; the CLI holds no token, so every bundle is visible.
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
		return printWithHygiene(cmd.OutOrStdout(), format, report, &h.HygieneSummary,
			storedReport{LintReport: report, Hygiene: h}, strict)
	}
	report, fixed, err := svc.FixBundleAs(cmd.Context(), cliLintActor, slug, yes)
	if err != nil {
		return fmt.Errorf("lint: %w", err)
	}
	return printFixRun(cmd.OutOrStdout(), format, report, fixed, !yes, strict)
}

// urlAskTimeout is how long --check-urls waits for one URL to answer.
const urlAskTimeout = 10 * time.Second

// lintScanned is the lint of a directory; a URL --check-urls asks is asked under the command's context, so a
// command that is interrupted ends its asks.
func lintScanned(ctx context.Context, source string, b *okf.Bundle, urls *http.Client) (*service.LintReport, error) {
	rep, err := okf.LintBundleWithContext(ctx, b, okf.LintOptions{URLClient: urls})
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

// printWithHygiene writes a lint that carries its hygiene, as every lint
// without --fix does, then fails the command as the exit status needs.
func printWithHygiene(w io.Writer, format string, report *service.LintReport, h *okf.HygieneSummary, doc any,
	strict bool,
) error {
	switch format {
	case formatJSON:
		writeJSON(w, doc)
	case formatSARIF:
		writeJSON(w, sarifOf(report))
	default:
		p := &printer{w: w}
		printVerdict(p, report)
		printHygiene(p, h)
		if p.err != nil {
			return p.err
		}
	}
	return verdictOf(report, strict)
}

// storedReport is a stored bundle's JSON document: the hygiene under its own key.
type storedReport struct {
	*service.LintReport
	Hygiene *service.Hygiene `json:"hygiene"`
}

// directoryReport is a directory's JSON document: the hygiene as the directory was scanned.
type directoryReport struct {
	*service.LintReport
	Hygiene *okf.HygieneSummary `json:"hygiene"`
}

// hygieneColumns names the columns of the hygiene tables, once.
const hygieneColumns = "concepts, islands, unknown_keys, giants, one_word_titles, no_description"

// printHygiene is the hygiene block of the text format, the same lines for a
// directory and a stored bundle: identifiers and counts alone.
func printHygiene(p *printer, h *okf.HygieneSummary) {
	p.printf("Hygiene of %s: %d concepts (%d current); islands %d, unknown_keys %d, giants %d, one_word_titles %d, "+
		"shared_titles %d, no_description %d, unverified %d, stale %d, supersession_loops %d, links_to_deprecated %d, "+
		"dangling_links %d, missing_targets %d.\n",
		h.Bundle, h.Concepts, h.Current, h.Islands, h.UnknownKeys, h.Giants, h.OneWordTitles, h.SharedTitles,
		h.NoDescription, h.Unverified, h.Stale, h.SupersessionLoops, h.LinksToDeprecated, h.DanglingLinks, h.MissingTargets)
	if len(h.Keys) > 0 {
		p.printf("unknown keys most used: %s\n", unknownKeysOf(h.Keys))
	}
	if len(h.MostWanted) > 0 {
		p.printf("%s\n", wantedLine(h.MissingTargets, h.MostWanted))
	}
	printHygieneRows(p, "folder", h.ByFolder)
	printHygieneRows(p, "type", h.ByType)
	printHygieneRows(p, "writer", h.ByWriter)
}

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

// printHygieneRows is one table of the block; an empty table prints nothing.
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

const wantedShown = 5

// printText is the text format without the hygiene block.
func printText(p *printer, report *service.LintReport) {
	printVerdict(p, report)
	if n := len(report.MissingTargets); n > 0 {
		p.printf("%s\n", wantedLine(n, report.MissingTargets))
	}
}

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

func wantedLine(n int, ts []okf.MissingTarget) string {
	targets := "link targets"
	if n == 1 {
		targets = "link target"
	}
	return fmt.Sprintf("%d %s nobody wrote; the most wanted: %s", n, targets, wantedOf(ts))
}

// wantedOf names the first wantedShown; the report ranks them already.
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
		parts[i] = fmt.Sprintf("%s (%d %s", t.Target, t.References, refs)
		// The first link the target names, and how many more stand: a finding's place, as textOf prints one.
		if len(t.From) > 0 {
			parts[i] += fmt.Sprintf(", from %s:%d", t.From[0].Path+".md", t.From[0].Line)
			if more := t.References - 1; more > 0 {
				parts[i] += fmt.Sprintf(" and %d more", more)
			}
		}
		parts[i] += ")"
	}
	return strings.Join(parts, ", ")
}

// printFixRun writes a --fix run. A dry run that would change something
// exits 1, so a script notices that nothing was written.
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

// textOf is `path:line: severity [rule] message`; a finding about a file as a whole has no line.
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

// SARIF 2.1.0, the subset GitHub Code Scanning reads: one run, the whole
// registry as the driver's rules, one result per finding.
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
			// Stable across runs and a line shift: never the line number.
			PartialFingerprints: map[string]string{"primaryLocationLineHash": fingerprint(&f)}}
		if f.Path != "" {
			res.Locations = []sarifLocation{{PhysicalLocation: sarifPhysical{
				ArtifactLocation: sarifArtifact{URI: f.Path}, Region: &sarifRegion{StartLine: f.Line}}}}
		}
		run.Results = append(run.Results, res)
	}
	return sarifLog{Schema: "https://json.schemastore.org/sarif-2.1.0.json", Version: "2.1.0", Runs: []sarifRun{run}}
}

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

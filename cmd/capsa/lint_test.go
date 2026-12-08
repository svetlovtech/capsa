package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// cliRun drives the CLI in process the way main does: stdout (the commands
// that print JSON write to os.Stdout) and stderr land in one string, and
// the exit status is 0 for nil, 2 for a usage error and 1 for anything else.
func cliRun(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := newRootCmd()
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return &usageError{err: err} })
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	f, err := os.CreateTemp(t.TempDir(), "stdout")
	require.NoError(t, err)
	stdout := os.Stdout
	os.Stdout = f
	runErr := root.Execute()
	os.Stdout = stdout
	raw, _ := os.ReadFile(f.Name())
	require.NoError(t, f.Close())
	return out.String() + string(raw), runErr
}

func exitCode(err error) int {
	switch {
	case err == nil || errors.Is(err, flag.ErrHelp):
		return 0
	case isUsageError(err):
		return 2
	}
	return 1
}

// Command and flag names of `capsa lint`, the lint severity level, and the
// stray argument of the usage-error tests.
const (
	cmdLint       = "lint"
	flagFormat    = "--format"
	argExtra      = "extra"
	severityError = "error"
)

const (
	fixtureClean    = "../../testdata/lint/clean"
	fixtureMessy    = "../../testdata/lint/messy"
	fixtureFixable  = "../../testdata/lint/fixable"
	fixtureSmokeDir = "../../testdata/smoke"
)

// The forms and the exit codes of `capsa lint --dir`.
func TestLintDirectory(t *testing.T) {
	out, err := cliRun(t, cmdLint, flagDir, fixtureClean)
	require.NoError(t, err)
	// The two one-word titles of the fixture (Deploy, Rollback) are worth an info each.
	assert.Contains(t, out, "4 files checked: 0 errors, 0 warnings, 2 info. The bundle is conformant.")
	assert.NotContains(t, out, "nobody wrote", "every link of the fixture resolves")

	_, err = cliRun(t, cmdLint, flagDir, fixtureClean, "--strict")
	assert.Equal(t, 0, exitCode(err), "no warnings: --strict is happy too")

	out, err = cliRun(t, cmdLint, flagDir, fixtureMessy)
	assert.Equal(t, 1, exitCode(err))
	for _, line := range []string{
		"README.md:1: info [OKF-I014] ",
		"concepts/broken.md:2: error [OKF-E001] ",
		"concepts/deploy.md:3: warning [OKF-W006] status \"Active\"",
		"concepts/deploy.md:12: warning [OKF-W019] ",
		"index.md:2: warning [OKF-W020] ",
		"log.md:3: error [OKF-E005] ",
		"sub/index.md:1: error [OKF-E004] ",
		"7 files checked: 3 errors, 11 warnings, 5 info. The bundle is not conformant.",
	} {
		assert.Contains(t, out, line)
	}
	assert.Equal(t, 19, strings.Count(out, " [OKF-"), "one line per finding")

	_, err = cliRun(t, cmdLint, flagDir, fixtureMessy, "--strict")
	assert.Equal(t, 1, exitCode(err))

	// The smoke fixture of the end-to-end test lints clean.
	_, err = cliRun(t, cmdLint, flagDir, fixtureSmokeDir)
	require.NoError(t, err)
}

func TestLintFormats(t *testing.T) {
	out, err := cliRun(t, cmdLint, flagDir, fixtureMessy, flagFormat, "json")
	assert.Equal(t, 1, exitCode(err))
	var rep service.LintReport
	require.NoError(t, json.Unmarshal([]byte(out), &rep))
	assert.Equal(t, "directory", rep.Source)
	assert.Equal(t, "0.3", rep.OKFVersion)
	assert.Equal(t, 3, rep.Errors)
	assert.Equal(t, 11, rep.Warnings)
	assert.Equal(t, 5, rep.Infos)
	assert.Equal(t, 7, rep.Files)
	require.Len(t, rep.Findings, 19)
	assert.Equal(t, "README.md", rep.Findings[0].Path, "path, line, rule")
	assert.Equal(t, okf.Finding{Rule: "OKF-E001", Severity: severityError, Path: "concepts/broken.md", Line: 2,
		Message: "the frontmatter does not parse as YAML (§4)"}, rep.Findings[1])
	assert.Equal(t, "add title from the first heading", rep.Fixable()[0].Fix)

	// SARIF 2.1.0: one run, the registry as the driver's rules, every
	// result pointing at its rule.
	out, err = cliRun(t, cmdLint, flagDir, fixtureMessy, flagFormat, "sarif")
	assert.Equal(t, 1, exitCode(err), "the exit status does not depend on the format")
	var log struct {
		Schema  string `json:"$schema"`
		Version string `json:"version"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name    string `json:"name"`
					Version string `json:"version"`
					Rules   []struct {
						ID               string `json:"id"`
						Name             string `json:"name"`
						ShortDescription struct {
							Text string `json:"text"`
						} `json:"shortDescription"`
						DefaultConfiguration struct {
							Level string `json:"level"`
						} `json:"defaultConfiguration"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID    string `json:"ruleId"`
				RuleIndex int    `json:"ruleIndex"`
				Level     string `json:"level"`
				Message   struct {
					Text string `json:"text"`
				} `json:"message"`
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
						Region struct {
							StartLine int `json:"startLine"`
						} `json:"region"`
					} `json:"physicalLocation"`
				} `json:"locations"`
				PartialFingerprints map[string]string `json:"partialFingerprints"`
			} `json:"results"`
		} `json:"runs"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &log))
	assert.Equal(t, "2.1.0", log.Version)
	assert.Equal(t, "https://json.schemastore.org/sarif-2.1.0.json", log.Schema)
	require.Len(t, log.Runs, 1)
	driver := log.Runs[0].Tool.Driver
	assert.Equal(t, "capsa", driver.Name)
	assert.Equal(t, buildVersion(), driver.Version)
	require.Len(t, driver.Rules, 50)
	assert.Equal(t, "OKF-E001", driver.Rules[0].ID)
	assert.Equal(t, severityError, driver.Rules[0].DefaultConfiguration.Level)
	require.Len(t, log.Runs[0].Results, 19)
	levels := map[string]string{severityError: severityError, "warning": "warning", "note": "note"}
	for _, r := range log.Runs[0].Results {
		require.Equal(t, r.RuleID, driver.Rules[r.RuleIndex].ID, "ruleIndex names the rule")
		assert.Equal(t, levels[r.Level], r.Level)
		assert.Regexp(t, `^[0-9a-f]{64}$`, r.PartialFingerprints["primaryLocationLineHash"])
		require.Len(t, r.Locations, 1)
		assert.GreaterOrEqual(t, r.Locations[0].PhysicalLocation.Region.StartLine, 1)
		assert.False(t, strings.HasPrefix(r.Locations[0].PhysicalLocation.ArtifactLocation.URI, "/"), "URIs are relative to the bundle root")
	}
	logDate := log.Runs[0].Results[len(log.Runs[0].Results)-2]
	assert.Equal(t, "OKF-E005", logDate.RuleID)
	assert.Equal(t, "log.md", logDate.Locations[0].PhysicalLocation.ArtifactLocation.URI)
	assert.Equal(t, 3, logDate.Locations[0].PhysicalLocation.Region.StartLine)
	assert.Equal(t, okf.SeverityWarning, rep.Findings[4].Severity, "concepts/deploy.md:3 is the unknown status")
}

// A bundle-level finding has no line and the bundle itself is `-`.
func TestLintTextOfBundleLevel(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "concepts", "a"), 0o755))
	write := func(p, c string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), []byte(c), 0o644))
	}
	write("concepts/a/Foo.md", "---\ntype: x\n---\n# T\n")
	write("concepts/a/foo.md", "---\ntype: x\n---\n# T\n")
	out, err := cliRun(t, cmdLint, flagDir, root)
	assert.Equal(t, 0, exitCode(err), "warnings and infos do not fail")
	assert.Contains(t, out, "-: warning [OKF-W011] the paths \"concepts/a/Foo.md\" and \"concepts/a/foo.md\" differ only by case")
	assert.Contains(t, out, "-: info [OKF-I013] the bundle declares no okf_version")
}

// The missing targets make the bundle's demand visible: the text format names
// the first five after the verdict, JSON carries the whole ranked list, and
// SARIF is as it was — one result a finding, none for a target. A directory
// of t.TempDir() is one a test, so each bundle sits in its own subdirectory.
func TestLintMissingTargets(t *testing.T) {
	root := filepath.Join(t.TempDir(), "six")
	require.NoError(t, os.MkdirAll(root, 0o755))
	// Seven links, six targets: /a.md and a.md differ as written and resolve
	// to one, so they are two findings and two references.
	require.NoError(t, os.WriteFile(filepath.Join(root, "wants.md"), []byte("---\ntype: x\n---\n# Wanted\n\n"+
		"See [a](/a.md), [a again](a.md), [b](/b.md), [c](/c.md), [d](/d.md), [e](/e.md) and [f](/f.md).\n"), 0o644))

	out, err := cliRun(t, cmdLint, flagDir, root)
	assert.Equal(t, 0, exitCode(err), "a missing target is an info")
	assert.Contains(t, out, "6 link targets nobody wrote; the most wanted: a.md (2 references), b.md (1 reference), "+
		"c.md (1 reference), d.md (1 reference), e.md (1 reference)\n")

	out, err = cliRun(t, cmdLint, flagDir, root, flagFormat, "json")
	assert.Equal(t, 0, exitCode(err), "the exit status does not depend on the format")
	var rep service.LintReport
	require.NoError(t, json.Unmarshal([]byte(out), &rep))
	assert.Equal(t, []okf.MissingTarget{
		{Target: "a.md", References: 2}, {Target: "b.md", References: 1}, {Target: "c.md", References: 1},
		{Target: "d.md", References: 1}, {Target: "e.md", References: 1}, {Target: "f.md", References: 1},
	}, rep.MissingTargets, "the whole list, the most wanted first and a tie in target order")

	out, err = cliRun(t, cmdLint, flagDir, root, flagFormat, "sarif")
	assert.Equal(t, 0, exitCode(err))
	var log struct {
		Runs []struct {
			Results []struct {
				RuleID string `json:"ruleId"`
			} `json:"results"`
		} `json:"runs"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &log))
	require.Len(t, log.Runs, 1)
	assert.Len(t, log.Runs[0].Results, len(rep.Findings), "SARIF is as it was")
	assert.NotContains(t, out, "missing_targets")

	// One target: the singular, and one reference.
	one := filepath.Join(t.TempDir(), "one")
	require.NoError(t, os.MkdirAll(one, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(one, "wants.md"),
		[]byte("---\ntype: x\n---\n# Wanted\n\nSee [gone](/gone.md).\n"), 0o644))
	out, err = cliRun(t, cmdLint, flagDir, one)
	assert.Equal(t, 0, exitCode(err))
	assert.Contains(t, out, "1 link target nobody wrote; the most wanted: gone.md (1 reference)\n")
}

func TestLintUsage(t *testing.T) {
	for name, args := range map[string][]string{
		"no target":         {cmdLint},
		"both targets":      {cmdLint, flagDir, "a", flagSlug, "b"},
		"unknown format":    {cmdLint, flagDir, "a", flagFormat, "xml"},
		"fix with sarif":    {cmdLint, flagDir, "a", "--fix", flagFormat, "sarif"},
		"yes without fix":   {cmdLint, flagDir, "a", "--yes"},
		"an argument":       {cmdLint, argExtra},
		"unknown shorthand": {cmdLint, "-z"},
	} {
		_, err := cliRun(t, args...)
		assert.Equal(t, 2, exitCode(err), "%s is a usage error", name)
	}
	_, err := cliRun(t, cmdLint, flagDir, "../../testdata/nope")
	assert.Equal(t, 1, exitCode(err), "a directory that is not there is a failure, not a usage error")
	assert.ErrorContains(t, err, cmdLint)
}

func TestLintRulesFlag(t *testing.T) {
	out, err := cliRun(t, cmdLint, "--rules")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^OKF-E001 +error +§4, §11\.1 +The frontmatter block has no closing`, out)
	assert.Contains(t, out, "CAPSA-W003 ")
	assert.Equal(t, 50, strings.Count(out, "\n"))

	out, err = cliRun(t, cmdLint, "--rules", flagFormat, "json")
	require.NoError(t, err)
	var rules []map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &rules))
	require.Len(t, rules, 50)
	assert.Equal(t, "OKF-W006", rules[10]["ID"])
}

// --fix is a dry run unless --yes: it says what would change and exits 1;
// with --yes it writes the files through the bundle root.
func TestLintFixDirectory(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "testdata", "lint", "fixable"))))
	before := readFixture(t, root, "concepts/a.md")

	out, err := cliRun(t, cmdLint, flagDir, root, "--fix")
	assert.Equal(t, 1, exitCode(err), "a dry run that would change something exits 1")
	assert.Contains(t, out, "would fix (nothing written; rerun with --yes):\n  concepts/a.md: add title from the first heading\n  concepts/a.md: add description from the first prose line\n  index.md: quote okf_version\n")
	assert.Equal(t, before, readFixture(t, root, "concepts/a.md"), "nothing was written")

	out, err = cliRun(t, cmdLint, flagDir, root, "--fix", flagFormat, "json")
	assert.Equal(t, 1, exitCode(err))
	var plan struct {
		DryRun bool `json:"dry_run"`
		Fixes  []struct {
			Path    string   `json:"path"`
			Applied []string `json:"applied"`
		} `json:"fixes"`
		Report struct {
			Warnings int `json:"warnings"`
		} `json:"report"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &plan))
	assert.True(t, plan.DryRun)
	require.Len(t, plan.Fixes, 2)
	assert.Equal(t, []string{"add title from the first heading", "add description from the first prose line"}, plan.Fixes[0].Applied)
	assert.Equal(t, 1, plan.Report.Warnings)

	out, err = cliRun(t, cmdLint, flagDir, root, "--fix", "--yes")
	require.NoError(t, err, "the fixed bundle lints without errors")
	assert.Contains(t, out, "fixed:\n  concepts/a.md: add title from the first heading")
	a := readFixture(t, root, "concepts/a.md")
	assert.Contains(t, a, "title: A heading, to become the title\ndescription: This prose line becomes the description.\n")
	assert.True(t, strings.HasSuffix(a, "---\n\n# A heading, to become the title\n\nThis prose line becomes the description.\n"), "the body is byte for byte what it was")
	assert.Contains(t, a, "x-acme-owner: team-a\n")
	assert.True(t, strings.HasPrefix(readFixture(t, root, "index.md"), "---\nokf_version: \"0.3\"\n---\n"))

	out, err = cliRun(t, cmdLint, flagDir, root, "--fix")
	require.NoError(t, err, "nothing left to fix: a dry run exits 0")
	assert.NotContains(t, out, "would fix")
}

func readFixture(t *testing.T, root, p string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
	require.NoError(t, err)
	return string(raw)
}

// --slug lints a stored bundle through the service: an import reports what
// the linter found, a dry run changes nothing, --yes stores new versions.
func TestLintStoredBundle(t *testing.T) {
	client := testdb.New(t)
	t.Setenv(envHelixURL, client.URL())
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))

	out, err := cliRun(t, "import", flagDir, fixtureFixable, flagSlug, "kb", "--index=false")
	require.NoError(t, err)
	assert.Contains(t, out, "\"lint\": {\n    \"errors\": 0,\n    \"warnings\": 1,\n    \"top_rules\": [\n",
		"the import reports the linter's counts, then the rules most of its findings come from")

	out, err = cliRun(t, cmdLint, flagSlug, "kb")
	require.NoError(t, err, "warnings alone do not fail")
	assert.Contains(t, out, "concepts/a.md:2: info [OKF-I002] no description")
	assert.NotContains(t, out, "index.md", "the root index.md is not stored, so its rules do not run")

	out, err = cliRun(t, cmdLint, flagSlug, "kb", flagFormat, "json")
	require.NoError(t, err)
	var rep struct {
		Bundle string `json:"bundle"`
		Source string `json:"source"`
		Files  int    `json:"files"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &rep))
	assert.Equal(t, "kb", rep.Bundle)
	assert.Equal(t, "stored", rep.Source)
	assert.Equal(t, 2, rep.Files)

	out, err = cliRun(t, cmdLint, flagSlug, "kb", "--fix")
	assert.Equal(t, 1, exitCode(err), "the dry run would change a concept")
	assert.Contains(t, out, "would fix")
	out, err = cliRun(t, cmdLint, flagSlug, "kb", "--fix", "--yes")
	require.NoError(t, err)
	assert.Contains(t, out, "fixed:\n  concepts/a: add title from the first heading")

	out, err = cliRun(t, cmdLint, flagSlug, "kb", flagFormat, "json")
	require.NoError(t, err)
	assert.NotContains(t, out, "OKF-I001")
	assert.NotContains(t, out, "OKF-I002")

	_, err = cliRun(t, cmdLint, flagSlug, "nope")
	assert.Equal(t, 1, exitCode(err))
	assert.ErrorIs(t, err, service.ErrNoBundle)
}

// hygieneFiles is the bundle both doors lint — four concepts in two folders
// under two types and two writers, every signal at least once but a giant
// and a stale one — in path order. hygieneRoot lays it out.
var hygieneFiles = []struct{ path, content string }{
	// One word and an unknown key, linked both ways with joy.
	{"services/chat.md", "---\ntype: Service\ntitle: chat\ndescription: The bridge\nowner: team-x\ngenerated: { by: agent:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# chat\n\nSee [joy](joy.md).\n"},
	{"services/joy.md", "---\ntype: Service\ntitle: The joy of the service\ndescription: Joy itself\nowner: team-x\ngenerated: { by: agent:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# joy\n\nBack to [chat](chat.md).\n"},
	// An island: its one link points at a target nobody wrote.
	{"run/deploy.md", "---\ntype: How-to\ntitle: Deploy\npriority: high\n---\n# deploy\n\nSee [gone](gone.md).\n"},
	{"run/notes.md", "---\ntype: How-to\ntitle: Field notes\n---\n# notes\n"},
}

// hygieneRoot lays hygieneFiles out in a directory of its own: what --dir
// lints, and what an import stores.
func hygieneRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range hygieneFiles {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, f.path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, f.path), []byte(f.content), 0o644))
	}
	return root
}

// `--slug` answers the hygiene after the verdict: the counts a line, the
// keys most used, the target nobody wrote, the three tables and the backlog
// in the text format, a "hygiene" key in the JSON document — and nothing of
// it for SARIF or under --fix. The block carries no title, no description
// and no key's value.
func TestLintStoredHygiene(t *testing.T) {
	client := testdb.New(t)
	t.Setenv(envHelixURL, client.URL())
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	root := hygieneRoot(t)
	_, err := cliRun(t, "import", flagDir, root, flagSlug, "kb", "--index=false")
	require.NoError(t, err)

	out, err := cliRun(t, cmdLint, flagSlug, "kb")
	require.NoError(t, err, "warnings and infos alone do not fail")
	i := strings.Index(out, "4 files checked: 0 errors, 3 warnings, ")
	require.NotEqual(t, -1, i, "the verdict line comes before the block")
	block := out[i:]
	assert.Contains(t, block, "Hygiene of kb: 4 concepts (4 current); islands 2, unknown_keys 3, giants 0, one_word_titles 2, "+
		"shared_titles 0, no_description 2, unverified 2, stale 0, dangling_links 1, missing_targets 1.\n")
	assert.Contains(t, block, "unknown keys most used: owner (2 concepts), priority (1 concept)\n")
	assert.Contains(t, block, "1 link target nobody wrote; the most wanted: run/gone.md (1 reference)\n")
	assert.Equal(t, 1, strings.Count(out, "nobody wrote"), "the line is in the block, not printed twice")
	assert.Contains(t, block, "by folder (concepts, islands, unknown_keys, giants, one_word_titles, no_description):\n")
	assert.Contains(t, block, "by type (")
	assert.Contains(t, block, "by writer (")
	// A row a line: its key, then the six columns, whatever the padding.
	var rows []string
	for line := range strings.SplitSeq(block, "\n") {
		if fields := strings.Fields(line); len(fields) == 7 && strings.HasPrefix(line, "  ") {
			rows = append(rows, strings.Join(fields, " "))
		}
	}
	assert.Equal(t, []string{
		"run 2 2 1 0 1 2", "services 2 0 2 0 1 0", // the folders: a tie in concepts goes in key order
		"How-to 2 2 1 0 1 2", "Service 2 0 2 0 1 0", // the types
		"(none) 2 2 1 0 1 2", "agent:a 2 0 2 0 1 0", // the writers: a concept without generated is its own row
	}, rows, "the three tables, the columns named once")
	assert.True(t, strings.HasSuffix(block, "Backlog: nothing waiting.\n"), "the backlog ends the block")
	for _, secret := range []string{"The joy of the service", "Joy itself", "The bridge", "team-x", "high", "Field notes"} {
		assert.NotContains(t, block, secret, "the block carries identifiers and counts alone")
	}

	out, err = cliRun(t, cmdLint, flagSlug, "kb", flagFormat, "json")
	require.NoError(t, err)
	var doc struct {
		service.LintReport
		Hygiene *service.Hygiene `json:"hygiene"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &doc))
	assert.Equal(t, "stored", doc.Source, "the report's keys are as they were")
	assert.Equal(t, 3, doc.Warnings)
	require.NotNil(t, doc.Hygiene)
	assert.Equal(t, "kb", doc.Hygiene.Bundle)
	assert.Equal(t, 4, doc.Hygiene.Concepts)
	assert.Equal(t, []service.HygieneKey{{Key: "owner", Concepts: 2}, {Key: "priority", Concepts: 1}}, doc.Hygiene.Keys)
	assert.Equal(t, []service.HygieneGroup{{Key: "(none)", Concepts: 2, Islands: 2, UnknownKeys: 1, OneWordTitles: 1, NoDescription: 2},
		{Key: "agent:a", Concepts: 2, UnknownKeys: 2, OneWordTitles: 1}}, doc.Hygiene.ByWriter)
	assert.Zero(t, doc.Hygiene.Backlog.EpisodesWaiting)
	assert.Nil(t, doc.Hygiene.Backlog.OldestAt)
	assert.Less(t, strings.Index(out, "\"missing_targets\""), strings.Index(out, "\"hygiene\""),
		"an additive key: the report's keys keep their order")

	out, err = cliRun(t, cmdLint, flagSlug, "kb", flagFormat, "sarif")
	require.NoError(t, err)
	assert.NotContains(t, out, "\"hygiene\"", "SARIF is as it was")

	// One grouping, two doors: the directory the bundle was imported from
	// answers the same block — its path for the slug, and no backlog, which
	// a directory has none of.
	i = strings.Index(block, "Hygiene of kb:")
	require.NotEqual(t, -1, i)
	stored := block[i:]
	require.True(t, strings.HasSuffix(stored, "Backlog: nothing waiting.\n"))
	stored = strings.TrimSuffix(stored, "Backlog: nothing waiting.\n")
	out, err = cliRun(t, cmdLint, flagDir, root)
	require.NoError(t, err)
	assert.Contains(t, out, strings.Replace(stored, "Hygiene of kb:", "Hygiene of "+root+":", 1), "the block, line for line but the last")
	assert.True(t, strings.HasSuffix(out, hygieneOfNone), "the directory's line ends it")
	assert.Equal(t, 1, strings.Count(out, "nobody wrote"), "the line is in the block, not printed twice")

	out, err = cliRun(t, cmdLint, flagSlug, "kb", "--fix", flagFormat, "json")
	assert.Equal(t, 1, exitCode(err), "the dry run would change a concept")
	assert.NotContains(t, out, "\"hygiene\"", "a fix run prints the run, not the summary")
}

// `--dir` answers the hygiene after its verdict as `--slug` does — the same
// lines, the directory for the name and its own last line: no backlog. The
// JSON document carries the summary under "hygiene" with no "backlog" key;
// SARIF and a --fix run print no block. No server: a directory needs none.
func TestLintDirectoryHygiene(t *testing.T) {
	clearSettings(t)
	root := hygieneRoot(t)
	out, err := cliRun(t, cmdLint, flagDir, root)
	require.NoError(t, err, "warnings and infos alone do not fail")
	i := strings.Index(out, "Hygiene of "+root+": ")
	require.NotEqual(t, -1, i, "the verdict line comes before the block")
	assert.Contains(t, out[:i], "4 files checked: ")
	assert.True(t, strings.HasSuffix(out, hygieneOfNone), "the directory's line ends the block")
	block := out[i:]
	assert.Contains(t, block, "Hygiene of "+root+": 4 concepts (4 current); islands 2, unknown_keys 3, giants 0, one_word_titles 2, "+
		"shared_titles 0, no_description 2, unverified 2, stale 0, dangling_links 1, missing_targets 1.\n")
	assert.Contains(t, block, "unknown keys most used: owner (2 concepts), priority (1 concept)\n")
	assert.Contains(t, block, "1 link target nobody wrote; the most wanted: run/gone.md (1 reference)\n")
	assert.Equal(t, 1, strings.Count(out, "nobody wrote"), "the line is in the block, not printed twice")
	var rows []string
	for line := range strings.SplitSeq(block, "\n") {
		if fields := strings.Fields(line); len(fields) == 7 && strings.HasPrefix(line, "  ") {
			rows = append(rows, strings.Join(fields, " "))
		}
	}
	assert.Equal(t, []string{
		"run 2 2 1 0 1 2", "services 2 0 2 0 1 0",
		"How-to 2 2 1 0 1 2", "Service 2 0 2 0 1 0",
		"(none) 2 2 1 0 1 2", "agent:a 2 0 2 0 1 0",
	}, rows, "the three tables, the columns named once")
	for _, secret := range []string{"The joy of the service", "Joy itself", "The bridge", "team-x", "high", "Field notes"} {
		assert.NotContains(t, block, secret, "the block carries identifiers and counts alone")
	}

	out, err = cliRun(t, cmdLint, flagDir, root, flagFormat, "json")
	require.NoError(t, err)
	var doc struct {
		service.LintReport
		Hygiene *okf.HygieneSummary `json:"hygiene"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &doc))
	assert.Equal(t, "directory", doc.Source, "the report's keys are as they were")
	require.NotNil(t, doc.Hygiene)
	assert.Equal(t, root, doc.Hygiene.Bundle)
	assert.Equal(t, 4, doc.Hygiene.Concepts)
	assert.Equal(t, []okf.HygieneKey{{Key: "owner", Concepts: 2}, {Key: "priority", Concepts: 1}}, doc.Hygiene.Keys)
	assert.Equal(t, []okf.HygieneGroup{{Key: "run", Concepts: 2, Islands: 2, UnknownKeys: 1, OneWordTitles: 1, NoDescription: 2},
		{Key: "services", Concepts: 2, UnknownKeys: 2, OneWordTitles: 1}}, doc.Hygiene.ByFolder)
	assert.Equal(t, []okf.MissingTarget{{Target: "run/gone.md", References: 1}}, doc.Hygiene.MostWanted)
	assert.NotContains(t, out, "\"backlog\"", "a directory has no episode log")
	assert.Less(t, strings.Index(out, "\"missing_targets\""), strings.Index(out, "\"hygiene\""),
		"an additive key: the report's keys keep their order")

	out, err = cliRun(t, cmdLint, flagDir, root, flagFormat, "sarif")
	require.NoError(t, err)
	assert.NotContains(t, out, "\"hygiene\"", "SARIF is as it was")

	out, err = cliRun(t, cmdLint, flagDir, root, "--fix", flagFormat, "json")
	assert.Equal(t, 1, exitCode(err), "the dry run would change a concept")
	assert.NotContains(t, out, "\"hygiene\"", "a fix run prints the run, not the summary")
}

// The lease invariant holds for the CLI too. `capsa lint --slug --fix --yes`
// writes as the process, with a token of no id, and a token of no id holds
// no lease: a fix that would change a claimed task is refused with the
// holder named — exit 1, the task at its version — where it used to land.
// Once the task is free, the fix lands.
func TestLintFixLeavesAClaimedTaskAlone(t *testing.T) {
	clearSettings(t)
	client := testdb.New(t)
	t.Setenv(envHelixURL, client.URL())
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))

	root := t.TempDir()
	for rel, content := range map[string]string{
		"facts/bare.md": "---\ntype: Note\n---\n# Bare fact\n\nA fact with no title.\n",
		"tasks/held.md": "---\ntype: Task\nstatus: open\n---\n# Held\n\nDo it.\n",
	} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(rel))), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(content), 0o644))
	}
	_, err := cliRun(t, "import", flagDir, root, flagSlug, "kb", "--index=false")
	require.NoError(t, err)

	// A worker claims the task through the service the CLI runs on.
	svc := service.New(store.New(client), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	plain, _, err := svc.CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	worker, err := svc.Authenticate(t.Context(), plain)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, "kb", "tasks/held", "")
	require.NoError(t, err)

	_, err = cliRun(t, cmdLint, flagSlug, "kb", "--fix", "--yes")
	assert.Equal(t, 1, exitCode(err), "the run stops at the claimed task")
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	assert.Contains(t, err.Error(), "lint: fix tasks/held: capsa: the task is held by another token: tasks/held is held by worker until ", "the command, the task, the holder and until when")
	// The task is as its holder left it; the fix before it stands.
	held, err := svc.GetConcept(t.Context(), worker, "kb", "tasks/held")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskInProgress, held.Status)
	assert.Equal(t, 2, held.Version, "created, claimed: the CLI wrote no version")
	bare, err := svc.GetConcept(t.Context(), worker, "kb", "facts/bare")
	require.NoError(t, err)
	assert.Equal(t, 2, bare.Version, "the fix before the task was written")

	// A dry run is a read: it shows what it would do, claimed or not.
	out, err := cliRun(t, cmdLint, flagSlug, "kb", "--fix")
	assert.Equal(t, 1, exitCode(err), "a dry run that would change something exits 1")
	assert.Contains(t, out, "would fix (nothing written; rerun with --yes):\n  tasks/held: add title from the first heading\n")

	_, err = svc.ReleaseTask(t.Context(), worker, "kb", "tasks/held", "")
	require.NoError(t, err)
	out, err = cliRun(t, cmdLint, flagSlug, "kb", "--fix", "--yes")
	require.NoError(t, err, "the task is free: the fix lands")
	assert.Contains(t, out, "fixed:\n  tasks/held: add title from the first heading\n  tasks/held: add description from the first prose line\n")
	freed, err := svc.GetConcept(t.Context(), worker, "kb", "tasks/held")
	require.NoError(t, err)
	assert.Equal(t, 4, freed.Version, "open, in_progress, open, fixed")
	assert.Contains(t, freed.Content, "title: Held\n")
}

// `capsa lint --dir --exclude`: what the patterns name is left out of the
// lint and of its hygiene — the scan's, once, a name at any depth — and the
// fixes are the lint's: an excluded file has none, before and after a fix.
// With --slug the flag is a usage error: its patterns name paths of a
// directory, and a stored bundle has none.
func TestLintExclude(t *testing.T) {
	root := hygieneRoot(t)
	out, err := cliRun(t, cmdLint, flagDir, root, "--exclude", "joy.md")
	require.NoError(t, err)
	assert.Contains(t, out, "3 files checked: ")
	assert.Contains(t, out, "Hygiene of "+root+": 3 concepts (3 current); ")
	assert.NotContains(t, out, "services 2 ", "the folder lost a concept")

	// A directory with its tree, by its trailing slash.
	out, err = cliRun(t, cmdLint, flagDir, root, "-e", "services/")
	require.NoError(t, err)
	assert.Contains(t, out, "2 files checked: ")
	assert.Contains(t, out, "Hygiene of "+root+": 2 concepts (2 current); ")

	// The fixes of an excluded file are not offered; the others are. After
	// a fix the lint is the same scan, and the excluded file is not written.
	out, err = cliRun(t, cmdLint, flagDir, fixtureFixable, "--fix", "--exclude", "a.md")
	assert.Equal(t, 1, exitCode(err), "the index's own fix is still a change")
	assert.NotContains(t, out, "concepts/a.md: ", "the excluded file's fixes are not offered")
	assert.Contains(t, out, "would fix (nothing written; rerun with --yes):\n  index.md: quote okf_version\n")
	fixed := t.TempDir()
	require.NoError(t, os.CopyFS(fixed, os.DirFS(filepath.Join("..", "..", "testdata", "lint", "fixable"))))
	before := readFixture(t, fixed, "concepts/a.md")
	out, err = cliRun(t, cmdLint, flagDir, fixed, "--fix", "--exclude", "a.md", "--yes")
	require.NoError(t, err, out)
	assert.Contains(t, out, "fixed:\n  index.md: quote okf_version\n")
	assert.Contains(t, out, "2 files checked: ", "the lint after the fix is the same scan")
	assert.Equal(t, before, readFixture(t, fixed, "concepts/a.md"), "nothing was written to the excluded file")

	_, err = cliRun(t, cmdLint, flagSlug, "kb", "--exclude", "joy.md")
	assert.Equal(t, 2, exitCode(err))
	assert.ErrorContains(t, err, "--exclude is read against --dir")
}

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// cliRun drives the CLI in process the way main does; the status is 0, 2 for a usage error, 1 for anything else.
func cliRun(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root, c := newRootCmd()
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
	c.close()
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

// Command and flag names of `capsa lint`, a severity level, and a stray argument.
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
		Message: "the frontmatter does not parse as YAML (§4): did not find expected ',' or ']'"}, rep.Findings[1])
	assert.Equal(t, "add title from the first heading", rep.Fixable()[0].Fix)

	// SARIF 2.1.0: one run, the registry as the driver's rules, every result pointing at its rule.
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
						FullDescription struct {
							Text string `json:"text"`
						} `json:"fullDescription"`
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
	require.Len(t, driver.Rules, lintRules)
	assert.Equal(t, "OKF-E001", driver.Rules[0].ID)
	assert.Equal(t, severityError, driver.Rules[0].DefaultConfiguration.Level)
	// A rule of the driver is the registry's entry: its name, its description and the level of its severity.
	byID := map[string]int{}
	for i, r := range driver.Rules {
		byID[r.ID] = i
	}
	for _, id := range lintRulesRead {
		r := registryRule(t, id)
		i, ok := byID[id]
		require.True(t, ok, "%s is a rule of the driver", id)
		sr := driver.Rules[i]
		assert.Equal(t, r.Name, sr.Name, id)
		assert.Equal(t, r.Description, sr.ShortDescription.Text, id)
		assert.Equal(t, r.Description+" ("+r.Section+")", sr.FullDescription.Text, id)
		assert.Equal(t, sarifLevelOf(r.Severity), sr.DefaultConfiguration.Level, id)
	}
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
	requireCaseSensitive(t)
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

// The missing targets: the text format names the first five, JSON the whole
// ranked list, SARIF none. Each bundle sits in its own subdirectory of t.TempDir().
func TestLintMissingTargets(t *testing.T) {
	root := filepath.Join(t.TempDir(), "six")
	require.NoError(t, os.MkdirAll(root, 0o755))
	// Seven links, six targets: /a.md and a.md differ as written and resolve to one.
	require.NoError(t, os.WriteFile(filepath.Join(root, "wants.md"), []byte("---\ntype: x\n---\n# Wanted\n\n"+
		"See [a](/a.md), [a again](a.md), [b](/b.md), [c](/c.md), [d](/d.md), [e](/e.md) and [f](/f.md).\n"), 0o644))

	out, err := cliRun(t, cmdLint, flagDir, root)
	assert.Equal(t, 0, exitCode(err), "a missing target is an info")
	assert.Contains(t, out, "6 link targets nobody wrote; the most wanted: a.md (2 references, from wants.md:6 and 1 more), "+
		"b.md (1 reference, from wants.md:6), c.md (1 reference, from wants.md:6), d.md (1 reference, from wants.md:6), e.md (1 reference, from wants.md:6)\n")

	out, err = cliRun(t, cmdLint, flagDir, root, flagFormat, "json")
	assert.Equal(t, 0, exitCode(err), "the exit status does not depend on the format")
	var rep service.LintReport
	require.NoError(t, json.Unmarshal([]byte(out), &rep))
	from := []okf.LinkPlace{{Path: "wants", Line: 6}}
	assert.Equal(t, []okf.MissingTarget{
		{Target: "a.md", References: 2, From: append(append([]okf.LinkPlace{}, from...), from[0])}, {Target: "b.md", References: 1, From: from},
		{Target: "c.md", References: 1, From: from}, {Target: "d.md", References: 1, From: from},
		{Target: "e.md", References: 1, From: from}, {Target: "f.md", References: 1, From: from},
	}, rep.MissingTargets, "the whole list, the most wanted first and a tie in target order; each names where its links stand")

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
	assert.Contains(t, out, "1 link target nobody wrote; the most wanted: gone.md (1 reference, from wants.md:6)\n")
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

// lintRules is the count of the linter's registry, as its documents name it.
const lintRules = 64

// lintRulesRead are rules of the registry — a date of record in the future, two headings of one body alike, a
// document too long and personal data in a line — that every format is read for beside the count: an entry is
// compared with the registry's own.
var lintRulesRead = []string{"OKF-W025", "OKF-W026", "CAPSA-I019", "CAPSA-W011"}

func registryRule(t *testing.T, id string) okf.Rule {
	t.Helper()
	r, ok := okf.RuleByID(id)
	require.True(t, ok, "%s is in the registry", id)
	return r
}

// sarifLevelOf is the level SARIF gives a severity.
func sarifLevelOf(s okf.Severity) string {
	return map[okf.Severity]string{okf.SeverityError: "error", okf.SeverityWarning: "warning", okf.SeverityInfo: "note"}[s]
}

func TestLintRulesFlag(t *testing.T) {
	out, err := cliRun(t, cmdLint, "--rules")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^OKF-E001 +error +§4, §11\.1 +The frontmatter block has no closing`, out)
	assert.Contains(t, out, "CAPSA-W003 ")
	assert.Equal(t, lintRules, strings.Count(out, "\n"), "one line a rule")
	// The text: id, severity, section and description, as the registry says them.
	lines := map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			lines[f[0]] = strings.Join(f, " ")
		}
	}
	for _, id := range lintRulesRead {
		r := registryRule(t, id)
		require.Contains(t, lines, id)
		assert.Equal(t, strings.Join([]string{r.ID, string(r.Severity), r.Section, r.Description}, " "), lines[id])
	}

	out, err = cliRun(t, cmdLint, "--rules", flagFormat, "json")
	require.NoError(t, err)
	var rules []okf.Rule
	require.NoError(t, json.Unmarshal([]byte(out), &rules))
	require.Len(t, rules, lintRules)
	assert.Equal(t, "OKF-W006", rules[10].ID)
	for _, id := range lintRulesRead {
		assert.Contains(t, rules, registryRule(t, id), "%s as the registry says it", id)
	}
}

// --fix is a dry run unless --yes: it says what would change and exits 1.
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

// A fix is written whole or not at all: the bytes go to a temporary file beside the original and a
// rename moves them over, so a write that fails midway leaves the person's file byte for byte as
// it was, and no temporary file is left beside it — whichever file the failed write was.
func TestAFailedFixWriteLeavesTheFileWhole(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.CopyFS(root, os.DirFS(fixtureFixable)))
	before := treeOf(t, root)
	require.Len(t, before, 3)

	orig := writeFixed
	writeFixed = func(f *os.File, content []byte) (int, error) {
		n, _ := f.Write(content[:min(4, len(content))]) // the first bytes go through; then the disk gives out
		return n, io.ErrShortWrite
	}
	defer func() { writeFixed = orig }()

	_, err := cliRun(t, cmdLint, flagDir, root, "--fix", "--yes")
	require.Error(t, err, "the failed write is answered")
	assert.Contains(t, err.Error(), "lint: write")
	assert.Equal(t, before, treeOf(t, root), "the bundle holds what it held: every file byte for byte, no temporary file")
}

// A fix that succeeds lands whole and with the file's mode: the fixed bytes are renamed over the
// original, whose mode is set on the temporary file after the creation, which the umask cuts. The mode
// compared is the one the filesystem gave the file, read back after the chmod: Windows keeps one bit of
// a mode, whether the file is writable, and reports the rest as 0666.
func TestAFixKeepsTheFilesMode(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.CopyFS(root, os.DirFS(fixtureFixable)))
	indexInfo, err := os.Stat(filepath.Join(root, "index.md"))
	require.NoError(t, err)
	a := filepath.Join(root, "concepts", "a.md")
	require.NoError(t, os.Chmod(a, 0o640))
	aInfo, err := os.Stat(a)
	require.NoError(t, err)

	_, err = cliRun(t, cmdLint, flagDir, root, "--fix", "--yes")
	require.NoError(t, err, "the fixed bundle lints without errors")

	assert.Contains(t, readFixture(t, root, "concepts/a.md"), "title: A heading, to become the title\n")
	for p, want := range map[string]fs.FileMode{"concepts/a.md": aInfo.Mode().Perm(), "index.md": indexInfo.Mode().Perm()} {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(p)))
		require.NoError(t, err)
		assert.Equal(t, want, info.Mode().Perm(), "%s keeps its mode", p)
	}
}

// A temporary file's name is this write's alone: a file of the bundle's own that is named as one, or
// ends as one, is not taken for a leftover and removed when the file beside it is fixed.
func TestAFixLeavesAFileNamedLikeItsTemporaryAlone(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.CopyFS(root, os.DirFS(fixtureFixable)))
	const own = "the person's own file, named as a leftover\n"
	named := map[string]string{
		"a.md" + lintTempSuffix:                      own,
		lintTempPrefix + "00000000" + lintTempSuffix: own, // a temporary file's exact name
	}
	for n, content := range named {
		require.NoError(t, os.WriteFile(filepath.Join(root, "concepts", n), []byte(content), 0o644))
	}

	_, err := cliRun(t, cmdLint, flagDir, root, "--fix", "--yes")
	require.NoError(t, err, "the fixed bundle lints without errors")

	assert.Contains(t, readFixture(t, root, "concepts/a.md"), "title: A heading, to become the title\n")
	for n := range named {
		assert.Equal(t, own, readFixture(t, root, "concepts/"+n), "%s is the person's still", n)
	}
}

// A fix reaches a file whose name is as long as the filesystem admits: the temporary file's name is
// fixed and short, not grown from the original's. Ext4, APFS and NTFS give a name 255 bytes at most;
// a temporary name twenty bytes longer than a 240-byte original was refused as too long, and the fix
// of that file failed before a byte was written.
func TestAFixReachesAFileWhoseNameFillsTheLimit(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.CopyFS(root, os.DirFS(fixtureFixable)))
	long := strings.Repeat("a", 236) + ".md" // 240 bytes
	require.NoError(t, os.Rename(filepath.Join(root, "concepts", "a.md"), filepath.Join(root, "concepts", long)))
	index, err := os.ReadFile(filepath.Join(root, "index.md"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.md"), bytes.Replace(index, []byte("concepts/a.md"), []byte("concepts/"+long), 1), 0o644))

	_, err = cliRun(t, cmdLint, flagDir, root, "--fix", "--yes")
	require.NoError(t, err, "the fixed bundle lints without errors")

	assert.Contains(t, readFixture(t, root, "concepts/"+long), "title: A heading, to become the title\n")
	assert.Len(t, treeOf(t, root), 3, "no temporary file is left beside it")
}

func readFixture(t *testing.T, root, p string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
	require.NoError(t, err)
	return string(raw)
}

// --slug lints a stored bundle through the service: a dry run changes nothing, --yes stores new versions.
func TestLintStoredBundle(t *testing.T) {
	clearSettings(t)
	t.Setenv(envDatabaseURL, scratch(t))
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

// hygieneFiles is the bundle both the directory and the stored lint read: four
// concepts in two folders, two types and two writers, every signal but a giant and a stale one.
var hygieneFiles = []struct{ path, content string }{
	// One word and an unknown key, linked both ways with joy.
	{"services/chat.md", "---\ntype: Service\ntitle: chat\ndescription: The bridge\nowner: team-x\ngenerated: { by: agent:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# chat\n\nSee [joy](joy.md).\n"},
	{"services/joy.md", "---\ntype: Service\ntitle: The joy of the service\ndescription: Joy itself\nowner: team-x\ngenerated: { by: agent:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# joy\n\nBack to [chat](chat.md).\n"},
	// An island: its one link points at a target nobody wrote.
	{"run/deploy.md", "---\ntype: How-to\ntitle: Deploy\npriority: high\n---\n# deploy\n\nSee [gone](gone.md).\n"},
	{"run/notes.md", "---\ntype: How-to\ntitle: Field notes\n---\n# notes\n"},
}

// hygieneRoot lays hygieneFiles out in a directory of its own: what --dir lints, and what an import stores.
func hygieneRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range hygieneFiles {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, f.path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, f.path), []byte(f.content), 0o644))
	}
	return root
}

// `--slug` answers the hygiene after the verdict: a block in the text format,
// a "hygiene" key in JSON, nothing for SARIF or under --fix, and no title, description or key's value.
func TestLintStoredHygiene(t *testing.T) {
	clearSettings(t)
	t.Setenv(envDatabaseURL, scratch(t))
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
		"shared_titles 0, no_description 2, unverified 2, stale 0, supersession_loops 0, links_to_deprecated 0, dangling_links 1, missing_targets 1.\n")
	assert.Contains(t, block, "unknown keys most used: owner (2 concepts), priority (1 concept)\n")
	assert.Contains(t, block, "1 link target nobody wrote; the most wanted: run/gone.md (1 reference, from run/deploy.md:8)\n")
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
	assert.NotContains(t, block, "Backlog", "the block is the hygiene alone")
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
	assert.Less(t, strings.Index(out, "\"missing_targets\""), strings.Index(out, "\"hygiene\""),
		"an additive key: the report's keys keep their order")

	out, err = cliRun(t, cmdLint, flagSlug, "kb", flagFormat, "sarif")
	require.NoError(t, err)
	assert.NotContains(t, out, "\"hygiene\"", "SARIF is as it was")

	// The directory the bundle was imported from answers the same block, line for line.
	i = strings.Index(block, "Hygiene of kb:")
	require.NotEqual(t, -1, i)
	stored := block[i:]
	out, err = cliRun(t, cmdLint, flagDir, root)
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(out, strings.Replace(stored, "Hygiene of kb:", "Hygiene of "+root+":", 1)),
		"the block, line for line")
	assert.Equal(t, 1, strings.Count(out, "nobody wrote"), "the line is in the block, not printed twice")

	out, err = cliRun(t, cmdLint, flagSlug, "kb", "--fix", flagFormat, "json")
	assert.Equal(t, 1, exitCode(err), "the dry run would change a concept")
	assert.NotContains(t, out, "\"hygiene\"", "a fix run prints the run, not the summary")
}

// `--dir` answers the hygiene after its verdict as `--slug` does, and needs no
// server.
func TestLintDirectoryHygiene(t *testing.T) {
	clearSettings(t)
	root := hygieneRoot(t)
	out, err := cliRun(t, cmdLint, flagDir, root)
	require.NoError(t, err, "warnings and infos alone do not fail")
	i := strings.Index(out, "Hygiene of "+root+": ")
	require.NotEqual(t, -1, i, "the verdict line comes before the block")
	assert.Contains(t, out[:i], "4 files checked: ")
	block := out[i:]
	last := block[strings.LastIndex(strings.TrimSuffix(block, "\n"), "\n")+1:]
	assert.True(t, strings.HasPrefix(last, "  agent:a "), "the block ends with the writer table")
	assert.Contains(t, block, "Hygiene of "+root+": 4 concepts (4 current); islands 2, unknown_keys 3, giants 0, one_word_titles 2, "+
		"shared_titles 0, no_description 2, unverified 2, stale 0, supersession_loops 0, links_to_deprecated 0, dangling_links 1, missing_targets 1.\n")
	assert.Contains(t, block, "unknown keys most used: owner (2 concepts), priority (1 concept)\n")
	assert.Contains(t, block, "1 link target nobody wrote; the most wanted: run/gone.md (1 reference, from run/deploy.md:8)\n")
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
	assert.Equal(t, []okf.MissingTarget{{Target: "run/gone.md", References: 1, From: []okf.LinkPlace{{Path: "run/deploy", Line: 8}}}}, doc.Hygiene.MostWanted)
	assert.Less(t, strings.Index(out, "\"missing_targets\""), strings.Index(out, "\"hygiene\""),
		"an additive key: the report's keys keep their order")

	out, err = cliRun(t, cmdLint, flagDir, root, flagFormat, "sarif")
	require.NoError(t, err)
	assert.NotContains(t, out, "\"hygiene\"", "SARIF is as it was")

	out, err = cliRun(t, cmdLint, flagDir, root, "--fix", flagFormat, "json")
	assert.Equal(t, 1, exitCode(err), "the dry run would change a concept")
	assert.NotContains(t, out, "\"hygiene\"", "a fix run prints the run, not the summary")
}

// `capsa lint --slug --fix --yes` writes as the process, and a token of no id
// holds no lease: a fix that would change a claimed task is refused, exit 1.
func TestLintFixLeavesAClaimedTaskAlone(t *testing.T) {
	clearSettings(t)
	// The home alone: the worker claims the task through a service on the home's store, where the base lives with the
	// setting off.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	st, _, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)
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
	svc := service.New(st, nil, slog.New(slog.DiscardHandler), service.Config{})
	plain, _, err := svc.Tokens().CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	worker, err := svc.Tokens().Authenticate(t.Context(), plain)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, "kb", "tasks/held", "")
	require.NoError(t, err)

	_, err = cliRun(t, cmdLint, flagSlug, "kb", "--fix", "--yes")
	assert.Equal(t, 1, exitCode(err), "the run stops at the claimed task")
	require.ErrorIs(t, err, service.ErrLeaseHeld)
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

	_, err = svc.ReleaseTask(t.Context(), worker, "kb", "tasks/held")
	require.NoError(t, err)
	out, err = cliRun(t, cmdLint, flagSlug, "kb", "--fix", "--yes")
	require.NoError(t, err, "the task is free: the fix lands")
	assert.Contains(t, out, "fixed:\n  tasks/held: add title from the first heading\n  tasks/held: add description from the first prose line\n")
	freed, err := svc.GetConcept(t.Context(), worker, "kb", "tasks/held")
	require.NoError(t, err)
	assert.Equal(t, 4, freed.Version, "open, in_progress, open, fixed")
	assert.Contains(t, freed.Content, "title: Held\n")
}

// `capsa lint --dir --exclude`: what the patterns name is left out of the lint,
// its hygiene and its fixes. With --slug the flag is a usage error.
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

	// The fixes of an excluded file are not offered, and it is not written.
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

// requireCaseSensitive skips the test where two files cannot differ by case alone — the filesystem of Windows, and
// of macOS as it comes, keeps one of the two. The same probe as the okf package's own tests.
func requireCaseSensitive(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	lower, upper := filepath.Join(dir, "probe"), filepath.Join(dir, "PROBE")
	require.NoError(t, os.WriteFile(lower, []byte("lower"), 0o600))
	require.NoError(t, os.WriteFile(upper, []byte("upper"), 0o600))
	text, err := os.ReadFile(lower)
	require.NoError(t, err)
	if string(text) == "upper" {
		t.Skip("two files cannot differ by case alone on this filesystem: the second replaced the first")
	}
}

// --check-urls turns on CAPSA-W010 for a directory alone: without it the linter asks nothing, and a stored
// bundle's lint never does. A URL is never outside: the fixture is a server of the test's own on the loopback,
// which the door refuses — so its address is named in CAPSA_FETCH_ALLOW, as an administrator would.
func TestLintCheckURLs(t *testing.T) {
	_, err := cliRun(t, cmdLint, flagSlug, "kb", "--check-urls")
	assert.Equal(t, 2, exitCode(err))
	assert.ErrorContains(t, err, "--check-urls is read against --dir")

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	// The flag reads the configuration for the door's setting: the env files are left out here, and the setting
	// stands in the environment.
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	t.Setenv("CAPSA_FETCH_ALLOW", fixtureHost(t, srv))
	dir := t.TempDir()
	doc := "---\ntype: Note\ntitle: A note\ndescription: What it says.\ngenerated: { by: human:bob, at: \"2026-06-20T00:00:00Z\" }\n---\n# A note\n\nSee [it](" + srv.URL + "/x?token=abc).\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte(doc), 0o644))

	out, err := cliRun(t, cmdLint, flagDir, dir)
	require.NoError(t, err, out)
	assert.NotContains(t, out, "CAPSA-W010")
	assert.Zero(t, hits.Load(), "without the flag the server is never asked")

	out, err = cliRun(t, cmdLint, flagDir, dir, "--check-urls")
	require.NoError(t, err, out, "a warning is not a failure")
	assert.Contains(t, out, "CAPSA-W010")
	assert.Contains(t, out, srv.URL+"/x answers 404")
	assert.NotContains(t, out, "token", "the query is never printed")
	assert.Equal(t, int32(1), hits.Load())

	_, err = cliRun(t, cmdLint, flagDir, dir, "--check-urls", "--strict")
	assert.Equal(t, 1, exitCode(err), "under --strict the warning fails the command")

	out, _ = cliRun(t, cmdLint, "--help")
	assert.Contains(t, out, "--check-urls")
}

// fixtureHost is a server's host alone, as CAPSA_FETCH_ALLOW names an address.
func fixtureHost(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	host, _, err := net.SplitHostPort(srv.Listener.Addr().String())
	require.NoError(t, err)
	return host
}

// noteWithResource is a concept whose frontmatter names a URL as its resource.
func noteWithResource(u string) string {
	return "---\ntype: Note\ntitle: A note\ndescription: What it says.\ngenerated: { by: human:bob, at: \"2026-06-20T00:00:00Z\" }\nresource: " +
		u + "\n---\n# A note\n"
}

// lintNote lints a directory of one concept, in a directory of its own.
func lintNote(t *testing.T, doc string, args ...string) string {
	t.Helper()
	out, err := cliRun(t, append([]string{cmdLint, flagDir, dirOfNote(t, doc)}, args...)...)
	require.NoError(t, err, out, "a warning is not a failure")
	return out
}

// --check-urls asks through the door memory_attach fetches by: an address that is not on the public Internet is
// refused before a connection is made, and the URL is a finding — one that cannot be reached. The fixture is a
// server of the test's own on the loopback: through a bare client the loopback reaches it. The IPv6 loopback is
// named as the rule refuses it; in IPv6's dress it is the address the fixture stands on, so a dial of it is seen.
func TestLintCheckURLsRefuseWhatIsNotPublic(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	require.NoError(t, err)
	cases := []struct{ name, url string }{
		{"the loopback", "http://127.0.0.1:" + port + "/"},
		{"the IPv6 loopback", "http://[::1]:" + port + "/"},
		{"the loopback in IPv6's dress", "http://[::ffff:127.0.0.1]:" + port + "/"},
		{"a cloud's metadata address", "http://169.254.169.254/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits.Store(0)
			out := lintNote(t, noteWithResource(tc.url), "--check-urls")
			assert.Zero(t, hits.Load(), "a refused address is never connected to")
			assert.Equal(t, 1, strings.Count(out, "CAPSA-W010"), out)
			assert.Contains(t, out, "`resource` "+tc.url+" cannot be reached")
		})
	}

	// The door's setting lifts the refusal, read as every door reads it — here from an env file: the address it
	// names is asked, and answering 200 is no finding. No database is named: a directory's lint needs none.
	envFile := filepath.Join(t.TempDir(), "lint.env")
	require.NoError(t, os.WriteFile(envFile, []byte("CAPSA_FETCH_ALLOW="+fixtureHost(t, srv)+"\n"), 0o600))
	t.Setenv("ENV_FILE", envFile)
	hits.Store(0)
	out := lintNote(t, noteWithResource("http://127.0.0.1:"+port+"/"), "--check-urls")
	assert.EqualValues(t, 1, hits.Load(), "the address the setting names is asked")
	assert.NotContains(t, out, "CAPSA-W010")

	// The setting is read on its own. A setting of another kind in the same file that does not load — one the
	// whole configuration stops at — hides it no more: the address is asked and under --strict the lint passes.
	require.NoError(t, os.WriteFile(envFile, []byte("CAPSA_FETCH_ALLOW="+fixtureHost(t, srv)+"\nCAPSA_EMBEDDINGS_DIM=invalid\n"), 0o600))
	hits.Store(0)
	out, err = cliRun(t, cmdLint, flagDir, dirOfNote(t, noteWithResource("http://127.0.0.1:"+port+"/")), "--check-urls", "--strict")
	require.NoError(t, err, out)
	assert.EqualValues(t, 1, hits.Load(), "the address the setting names is asked")
	assert.NotContains(t, out, "CAPSA-W010")

	// A fault of the setting's own, and a file that does not parse, are the command's error, named: never a
	// refusal passed off as a URL that cannot be reached.
	for name, tc := range map[string]struct{ text, want string }{
		"a setting that does not load": {"CAPSA_FETCH_ALLOW=not-an-address\n", "lint: CAPSA_FETCH_ALLOW: "},
		"a file that does not parse":   {"CAPSA_FETCH_ALLOW\n", "lint: env file " + envFile},
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(envFile, []byte(tc.text), 0o600))
			hits.Store(0)
			_, err := cliRun(t, cmdLint, flagDir, dirOfNote(t, noteWithResource("http://127.0.0.1:"+port+"/")), "--check-urls")
			require.ErrorContains(t, err, tc.want)
			assert.Zero(t, hits.Load(), "nothing is asked")
		})
	}
}

// dirOfNote is a directory of one file, a.md, holding the document.
func dirOfNote(t *testing.T, doc string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte(doc), 0o644))
	return dir
}

// `x-capsa-required` in the root index.md: `--dir` reads it through the scan, `--slug` through the
// manifest an import kept in the bundle's settings. The finding is a warning on the line of `type`,
// in the three formats, and --rules names the rule.
func TestLintRequiredFields(t *testing.T) {
	clearSettings(t)
	t.Setenv(envDatabaseURL, scratch(t))
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	root := hygieneRoot(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.md"),
		[]byte("---\nokf_version: \"0.3\"\nx-capsa-required: { How-to: [priority] }\n---\n# KB\n"), 0o644))

	// The directory door: run/deploy carries priority, run/notes does not; the Services are not named.
	out, err := cliRun(t, cmdLint, flagDir, root)
	require.NoError(t, err, "a warning alone does not fail")
	assert.Contains(t, out, "run/notes.md:2: warning [CAPSA-W012] ")
	assert.Equal(t, 1, strings.Count(out, "CAPSA-W012"))
	assert.NotContains(t, out, "high", "the finding carries no value")
	out, err = cliRun(t, cmdLint, flagDir, root, flagFormat, "json")
	require.NoError(t, err)
	assert.Contains(t, out, "\"rule\": \"CAPSA-W012\"")
	out, err = cliRun(t, cmdLint, flagDir, root, flagFormat, "sarif")
	require.NoError(t, err)
	assert.Contains(t, out, "CAPSA-W012")

	// The stored door: the import keeps the key with the bundle, and the export writes it back.
	_, err = cliRun(t, "import", flagDir, root, flagSlug, "kb", "--index=false")
	require.NoError(t, err)
	out, err = cliRun(t, cmdLint, flagSlug, "kb")
	require.NoError(t, err)
	assert.Contains(t, out, "run/notes.md:2: warning [CAPSA-W012] ")
	assert.Equal(t, 1, strings.Count(out, "CAPSA-W012"))
	out, err = cliRun(t, cmdLint, "--rules")
	require.NoError(t, err)
	assert.Contains(t, out, "CAPSA-W012 ")
}

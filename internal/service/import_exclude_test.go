package service

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The rules the import's lint names: five at most, the most findings first —
// errors, warnings and infos counted together — and a tie in id order.
func TestTopRulesRankTheFindings(t *testing.T) {
	findings := func(rule string, n int, sev okf.Severity) []okf.Finding {
		out := make([]okf.Finding, n)
		for i := range out {
			out[i] = okf.Finding{Rule: rule, Severity: sev}
		}
		return out
	}
	all := findings("OKF-W002", 3, okf.SeverityWarning)
	for _, f := range [][]okf.Finding{
		findings("CAPSA-I016", 5, okf.SeverityInfo), findings("OKF-W001", 1, okf.SeverityWarning),
		findings("OKF-E004", 2, okf.SeverityError), findings("CAPSA-W003", 2, okf.SeverityWarning),
		findings("OKF-I003", 1, okf.SeverityInfo),
	} {
		all = append(all, f...)
	}
	assert.Equal(t, []RuleCount{
		{ID: "CAPSA-I016", Severity: okf.SeverityInfo, Count: 5},
		{ID: "OKF-W002", Severity: okf.SeverityWarning, Count: 3},
		{ID: "CAPSA-W003", Severity: okf.SeverityWarning, Count: 2},
		{ID: "OKF-E004", Severity: okf.SeverityError, Count: 2},
		{ID: "OKF-I003", Severity: okf.SeverityInfo, Count: 1},
	}, topRules(all), "the two of 2 in id order, and of 1 the first in id order: the sixth is not named")
	assert.Nil(t, topRules(nil), "nothing to name")
}

// An excluded file is not in the directory as the import reads it: it is
// not stored, it is counted, and under prune the concept it was goes.
func TestImportLeavesExcludedFilesOut(t *testing.T) {
	client := testdb.New(t)
	repo := store.New(client)
	var logs bytes.Buffer
	svc := New(repo, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	root := writeFiles(t, map[string]string{
		"notes/kept.md":  "---\ntype: Note\ntitle: Kept\ndescription: A kept note.\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# Kept\n\nText.\n",
		"notes/gone.md":  "---\ntype: Note\ntitle: Gone\ndescription: Left out by a pattern.\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# Gone\n\nText.\n",
		"images/pic.png": "png",
	})
	st, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 2, st.Concepts)
	assert.Zero(t, st.Excluded)

	kept, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Exclude: []string{"gone.md", "*.png"}})
	require.NoError(t, err)
	assert.Equal(t, 1, kept.Concepts, "the excluded concept is not in the directory as the import reads it")
	assert.Equal(t, 2, kept.Excluded, "the concept and the asset")
	assert.Equal(t, 1, kept.Unchanged)
	assert.Zero(t, kept.Removed, "nothing is pruned without the option")
	assert.Contains(t, logs.String(), "excluded=2")

	pruned, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Exclude: []string{"gone.md"}, Prune: true})
	require.NoError(t, err)
	assert.Equal(t, 1, pruned.Removed, "pruned: the excluded path is not in the directory")
	assert.Equal(t, 1, pruned.Excluded)

	_, err = svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Exclude: []string{"../outside.md"}})
	require.Error(t, err, "a pattern that cannot be read fails the import before anything is written")
	assert.Contains(t, err.Error(), `../outside.md`)
}

// The import's lint names the rules its findings come from — in the
// document, and in the log line beside the counts. An info is a finding
// too: a directory without an error or a warning names its infos.
func TestImportNamesTheRulesOfItsLint(t *testing.T) {
	client := testdb.New(t)
	repo := store.New(client)
	var logs bytes.Buffer
	svc := New(repo, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	generated := "generated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n"
	root := writeFiles(t, map[string]string{
		fileNameLog:   fixtureLintLog,
		"short.md":    "---\ntype: Note\ntitle: Short\ndescription: A title of one word.\n" + generated + "---\n# Short\n\nText.\n",
		"brief.md":    "---\ntype: Note\ntitle: Brief\ndescription: Another one.\n" + generated + "---\n# Brief\n\nText.\n",
		"status.md":   "---\ntype: Note\ntitle: The status\ndescription: An unknown status.\n" + generated + "status: Archived\n---\n# Status\n\nText.\n",
		"picture.png": "png",
	})
	st, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err, "the findings do not block the import")
	assert.Equal(t, 3, st.Created)
	assert.Equal(t, 1, st.Lint.Errors, "the log.md date")
	assert.Equal(t, 1, st.Lint.Warnings, "the unknown status")
	require.NotEmpty(t, st.Lint.TopRules)
	assert.LessOrEqual(t, len(st.Lint.TopRules), topShown)
	assert.Equal(t, []RuleCount{
		{ID: "CAPSA-I015", Severity: okf.SeverityInfo, Count: 2},
		{ID: "CAPSA-I016", Severity: okf.SeverityInfo, Count: 2},
	}, st.Lint.TopRules[:2], "two islands and two one-word titles: a tie in id order, the infos beside the error and the warning")
	for _, r := range st.Lint.TopRules {
		assert.LessOrEqual(t, r.Count, 2)
	}
	line := importedLine(t, logs.String())
	assert.Contains(t, line, "lint_errors=1", "the log line carries the counts")
	assert.Contains(t, line, "lint_warnings=1")
	assert.Contains(t, line, "lint_top=\"[CAPSA-I015:2 CAPSA-I016:2", "and the rules, id:count each, the most first")

	clean := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A clean note\ndescription: Nothing to find.\n" + generated + "---\n# A\n\nText.\n",
	})
	st, err = svc.ImportBundleWith(t.Context(), "import", clean, "clean", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, st.Created)
	assert.Equal(t, []RuleCount{{ID: "CAPSA-I015", Severity: okf.SeverityInfo, Count: 1}, {ID: "OKF-I013", Severity: okf.SeverityInfo, Count: 1}}, st.Lint.TopRules,
		"an island and no okf_version: infos alone")
	quietLine := importedLine(t, logs.String())
	assert.Contains(t, quietLine, "bundle=clean ")
	assert.Contains(t, quietLine, "lint_errors=0 lint_warnings=0 lint_top=\"[CAPSA-I015:1 OKF-I013:1]\"", "an island and no okf_version: infos alone")
}

// importedLine is the last line of a text handler's output that reports
// the import's log line.
func importedLine(t *testing.T, logs string) string {
	t.Helper()
	var last string
	for line := range strings.SplitSeq(logs, "\n") {
		if strings.Contains(line, `msg="capsa: bundle imported" `) {
			last = line
		}
	}
	require.NotEmpty(t, last, "an import's log line")
	return last
}

// The import's gate: a line that looks like a secret refuses the directory
// before anything is written — no bundle, no concept, no audit row — and the
// error names where and what kind, never the value. Under AllowSecrets the
// import goes on and its document counts what it let through. The fixture is
// invented: a pattern's shape and nothing more.
func TestImportRefusesWhatLooksLikeASecret(t *testing.T) {
	client := testdb.New(t)
	repo := store.New(client)
	var logs bytes.Buffer
	svc := New(repo, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	generated := "generated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n"
	line := "ghp_" + "A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	root := writeFiles(t, map[string]string{
		"notes/clean.md": "---\ntype: Note\ntitle: Clean note\ndescription: A kept note.\n" + generated + "---\n# Clean\n\nText.\n",
		"notes/leaky.md": "---\ntype: Note\ntitle: The leaky note\ndescription: Holds a line.\n" + generated + "---\n# Leaky\n\nThe key is " + line + ".\n",
	})
	st, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.ErrorIs(t, err, ErrSecrets)
	assert.Nil(t, st, "the stats come back with a failure that changed something; the gate changed nothing")
	var se *SecretsError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, []okf.SecretFinding{{Path: "notes/leaky.md", Line: 9, Kind: "an API key"}}, se.Findings)
	assert.NotContains(t, err.Error(), "A1b2", "the error names no value")
	assert.Contains(t, err.Error(), "notes/leaky.md:9 (an API key)")
	assert.Contains(t, err.Error(), "--allow-secrets")
	assert.Contains(t, err.Error(), "--exclude")
	_, err = svc.LintBundleAs(t.Context(), "kb", okf.LintOptions{})
	assert.ErrorIs(t, err, ErrNoBundle, "nothing was written: no bundle")

	kept, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Exclude: []string{"leaky.md"}})
	require.NoError(t, err, "the file left out is not in the directory as the import reads it")
	assert.Equal(t, 1, kept.Created)
	assert.Zero(t, kept.SecretsAllowed)
	_, err = svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{AllowSecrets: false})
	require.ErrorIs(t, err, ErrSecrets, "the gate is on again once the pattern is gone")

	allowed, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{AllowSecrets: true})
	require.NoError(t, err)
	assert.Equal(t, 2, allowed.Concepts)
	assert.Equal(t, 1, allowed.Created, "the clean note is unchanged")
	assert.Equal(t, 1, allowed.SecretsAllowed)
	raw, err := allowed.row(true)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"secrets_allowed":1`, "the audit row and the document carry the count")
	assert.Contains(t, logs.String(), "secrets_allowed=1")
}

// The plain files the import wraps are read once, before the first write, and
// the gate asks of those very bytes: what the import stores is what it
// scanned, whoever changed a file after the lint's read. No server: the two
// functions are the import's own.
func TestWrappedFilesAreGatedOnTheBytesStored(t *testing.T) {
	line := "ghp_" + "A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	root := writeFiles(t, map[string]string{
		"notes/a.md":     "# A\n\nPlain markdown, no frontmatter.\n",
		"notes/leaky.md": "# Leaky\n\nThe key is " + line + ".\n",
	})
	src, err := os.OpenRoot(root)
	require.NoError(t, err)
	t.Cleanup(func() { _ = src.Close() })
	b, err := okf.ScanBundleWith(root, okf.ScanBundleOptions{})
	require.NoError(t, err)

	none, err := readWrapped(src, b, false)
	require.NoError(t, err)
	assert.Nil(t, none, "nothing is read without Wrap")

	wrapped, err := readWrapped(src, b, true)
	require.NoError(t, err)
	require.Len(t, wrapped, 2)
	err = gateWrapped(wrapped, false)
	require.ErrorIs(t, err, ErrSecrets)
	var se *SecretsError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, []okf.SecretFinding{{Path: "notes/leaky.md", Line: 3, Kind: "an API key"}}, se.Findings)
	assert.NotContains(t, err.Error(), "A1b2", "the error names no value")

	assert.NoError(t, gateWrapped(wrapped, true), "under AllowSecrets the lint's count stands and nothing is refused")

	// The wrapped concepts are made from the captured bytes, and from no
	// later read: the file may change now and the import stores what it read.
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "leaky.md"), []byte("# Changed after the read\n"), 0o600))
	concepts, hashes := importConcepts(b, wrapped)
	require.Len(t, concepts, 2)
	var leaky *okf.Concept
	for _, c := range concepts {
		if c.ID == "notes/leaky" {
			leaky = c
		}
	}
	require.NotNil(t, leaky)
	assert.Contains(t, leaky.Content, line, "the bytes that were gated are the bytes that are stored")
	assert.Len(t, hashes, 2)
}

// The root index.md is gated like any file: the import stores its
// description, and a key in it refuses the directory before anything is
// written.
func TestImportRefusesASecretInTheIndex(t *testing.T) {
	client := testdb.New(t)
	repo := store.New(client)
	svc := New(repo, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Config{})
	line := "ghp_" + "A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	root := writeFiles(t, map[string]string{
		"index.md": "---\nokf_version: \"0.3\"\ndescription: The notes; the key is " + line + "\n---\n# Notes\n",
		"a.md":     "---\ntype: Note\ntitle: A\ndescription: A note.\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# A\n\nText.\n",
	})
	_, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.ErrorIs(t, err, ErrSecrets)
	assert.Contains(t, err.Error(), "index.md:3 (an API key)")
	assert.NotContains(t, err.Error(), "A1b2")
}

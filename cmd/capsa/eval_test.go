package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// `capsa eval run --help` is under 40 lines.
func TestEvalRunHelpIsShort(t *testing.T) {
	code, out := runArgs(t, "eval", "run", "--help")
	require.Equal(t, 0, code, out.stderr)
	assert.Less(t, len(strings.Split(strings.TrimRight(out.stdout, "\n"), "\n")), 40, out.stdout)
	assert.Contains(t, out.stdout, "--corpus")
}

// A wrong flag value is a usage error, before anything is read.
func TestEvalRunUsageErrors(t *testing.T) {
	clearSettings(t)
	scratch(t)
	for _, tc := range [][]string{
		{"eval", "run"},
		{"eval", "run", "--corpus", "x", "--questions", "q.json", "--mode", "hybrid"},
		{"eval", "run", "--corpus", "x", "--questions", "q.json", "--limit", "0"},
		{"eval", "run", "--corpus", "x", "--questions", "q.json", "--limit", "51"},
	} {
		code, out := runArgs(t, tc...)
		assert.Equal(t, 2, code, "%s: %s", strings.Join(tc, " "), out.stderr)
	}
}

// evalQuestions is a made-up question set of two: one answerable, one
// negative — a gold file of the smoke bundle, and a question it cannot answer.
func evalQuestions(t *testing.T) string {
	t.Helper()
	set := filepath.Join(t.TempDir(), "questions.json")
	body := `[{"id":"q1","question":"WHERE DOES THE LIGHTHOUSE KEEP ITS OARS","category":"exact",` +
		`"gold":["smoke/concepts/harbor-lighthouse.md"]},` +
		`{"id":"n1","question":"a question about nothing the bundle holds","category":"negative"}]`
	require.NoError(t, os.WriteFile(set, []byte(body), 0o600))
	return set
}

// Without an embeddings endpoint the word search answers, in process: the
// document is on stdout, the two files are under --out and the answers under
// --raw at 0600 — and neither a question nor a path is in the document.
func TestEvalRunByWords(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	out, raw := filepath.Join(t.TempDir(), "out"), filepath.Join(t.TempDir(), "answers.json")
	code, printed := runArgs(t, "eval", "run", "--corpus", smoke, "--questions", evalQuestions(t), "--mode", "fts", "--out", out, "--raw", raw)
	require.Equal(t, 0, code, printed.stderr)
	doc := mustJSON(t, printed)
	assert.EqualValues(t, 1, doc["schema"])
	assert.EqualValues(t, 1, doc["answerable"])
	assert.EqualValues(t, 1, doc["negative"])
	arm, ok := doc["arm"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "fts", arm["mode"])
	assert.Equal(t, "eval-smoke", doc["corpus"].(map[string]any)["slug"], "the default slug is the directory's name")
	assert.NotContains(t, printed.stdout, "WHERE DOES")
	assert.NotContains(t, printed.stdout, "harbor-lighthouse")
	assert.FileExists(t, filepath.Join(out, "last.json"))
	runs, err := filepath.Glob(filepath.Join(out, "*-fts.json"))
	require.NoError(t, err)
	require.Len(t, runs, 1)
	info, err := os.Stat(raw)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	answers, err := os.ReadFile(raw)
	require.NoError(t, err)
	assert.Contains(t, string(answers), `"raw"`, "the runner's shape")
}

// A vector arm needs an embeddings endpoint, and --rerank a rerank endpoint:
// failures, not usage errors — the configuration says.
func TestEvalRunRefusesWhatTheConfigurationCannot(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	set := evalQuestions(t)

	code, out := runArgs(t, "eval", "run", "--corpus", smoke, "--questions", set, "--mode", "vector")
	assert.Equal(t, 1, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_EMBEDDINGS_BASE_URL")
	assert.Empty(t, out.stdout)

	code, out = runArgs(t, "eval", "run", "--corpus", smoke, "--questions", set, "--mode", "fts", "--rerank", "made/model")
	assert.Equal(t, 1, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_RERANK_BASE_URL")
}

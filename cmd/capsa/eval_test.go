package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Command and flag names of `capsa eval`, its two baselines and the search mode.
const (
	fileQuestions       = "q.json"
	flagQuestions       = "--questions"
	cmdEval             = "eval"
	cmdEvalCompare      = "compare"
	cmdEvalRun          = "run"
	cmdEvalScore        = "score"
	flagCorpus          = "--corpus"
	flagArm             = "--arm"
	flagMode            = "--mode"
	flagBaseline        = "--baseline"
	flagLimit           = "--limit"
	flagContextTokens   = "--context-tokens"
	modeFTS             = "fts"
	baselineFullContext = "full-context"
	baselineNoMemory    = "no-memory"
)

// `capsa eval run --help` is under 40 lines.
func TestEvalRunHelpIsShort(t *testing.T) {
	code, out := runArgs(t, cmdEval, cmdEvalRun, "--help")
	require.Equal(t, 0, code, out.stderr)
	assert.Less(t, len(strings.Split(strings.TrimRight(out.stdout, "\n"), "\n")), 40, out.stdout)
	assert.Contains(t, out.stdout, flagCorpus)
}

// A wrong flag value is a usage error, before anything is read.
func TestEvalRunUsageErrors(t *testing.T) {
	clearSettings(t)
	scratch(t)
	for _, tc := range [][]string{
		{cmdEval, cmdEvalRun},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagMode, "nope"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagLimit, "0"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagLimit, "51"},
		{cmdEval, cmdEvalRun, "--no-import", flagQuestions, fileQuestions},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "vector"},
		// A fusion goes with the vectors' search and takes no reranker; the
		// hybrid is the fused answer the fusion arms are measured against.
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagMode, "hybrid", flagArm, "w-06"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "rrf-60+cut-06"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "rrf-60+cut-05+cut-05"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagMode, modeFTS, flagArm, priorRRF60},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagMode, modeFTS, flagArm, "cap-2"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "kw-min+cut-05"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "w-06", "--rerank", "a-model"},
		// A list of arms takes as many gate files as arms, apart by commas.
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "rrf-60,w-06", "--gate", "one.json"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "rrf-60,vector"},
		// A baseline asks no search; the window is the full context's alone, which does not run without it.
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagBaseline, "none"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagBaseline, baselineFullContext},
		{cmdEval, cmdEvalRun, flagQuestions, fileQuestions, flagBaseline, baselineFullContext, flagContextTokens, "0"},
		{cmdEval, cmdEvalRun, flagQuestions, fileQuestions, flagContextTokens, "8000"},
		{cmdEval, cmdEvalRun, flagQuestions, fileQuestions, flagBaseline, baselineNoMemory, flagContextTokens, "8000"},
		{cmdEval, cmdEvalRun, flagQuestions, fileQuestions, flagBaseline, baselineNoMemory, flagMode, modeFTS},
		{cmdEval, cmdEvalRun, flagQuestions, fileQuestions, flagBaseline, baselineNoMemory, flagLimit, "5"},
		{cmdEval, cmdEvalRun, flagQuestions, fileQuestions, flagBaseline, baselineNoMemory, "--rerank", "a-model"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagBaseline, baselineFullContext, flagContextTokens, "8000", flagArm, priorRRF60},
	} {
		code, out := runArgs(t, tc...)
		assert.Equal(t, 2, code, "%s: %s", strings.Join(tc, " "), out.stderr)
	}
	// A fusion with everything as it should be fails on the configuration, not on the flag; a list too.
	code, out := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "rrf-60+cut-05")
	assert.Equal(t, 1, code, "%s", out.stderr)
	assert.NotContains(t, out.stderr, flagArm)
	code, out = runArgs(t, cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "rrf-60,w-06+cut-05", "--gate", ",")
	assert.Equal(t, 1, code, "%s", out.stderr)
	assert.NotContains(t, out.stderr, flagArm)
	assert.NotContains(t, out.stderr, "--gate")
}

// No memory is the baseline that needs nothing, the question set alone, and
// its document says so. The full context over a stored bundle records its window.
func TestEvalRunBaselines(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	t.Setenv(envDatabaseURL, url)
	set := evalQuestions(t)
	code, out := runArgs(t, cmdEval, cmdEvalRun, flagQuestions, set, flagBaseline, baselineNoMemory)
	require.Equal(t, 0, code, out.stderr)
	var no struct {
		Arm      map[string]any `json:"arm"`
		Baseline struct {
			Name         string  `json:"name"`
			Fits         float64 `json:"fits"`
			AnswerTokens int     `json:"answer_tokens"`
		} `json:"baseline"`
		Import struct {
			Ran bool `json:"ran"`
		} `json:"import"`
		SearchN int `json:"search_n"`
	}
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &no))
	require.Equal(t, baselineNoMemory, no.Arm["mode"])
	require.Equal(t, baselineNoMemory, no.Baseline.Name)
	require.Zero(t, no.Baseline.Fits)
	require.Zero(t, no.Baseline.AnswerTokens)
	require.False(t, no.Import.Ran)
	require.Zero(t, no.SearchN)
	require.NotContains(t, out.stdout, "WHERE DOES")

	// The full context of a bundle that is not stored is the same error as any arm's.
	code, out = runArgs(t, cmdEval, cmdEvalRun, "--no-import", "--slug", "nobody", flagQuestions, set, flagBaseline, baselineFullContext, flagContextTokens, "8000")
	require.Equal(t, 1, code, out.stderr)
}

// evalQuestions is a made-up question set of two: one answerable, one negative.
func evalQuestions(t *testing.T) string {
	t.Helper()
	set := filepath.Join(t.TempDir(), "questions.json")
	body := `[{"id":"q1","question":"WHERE DOES THE LIGHTHOUSE KEEP ITS OARS","category":"exact",` +
		`"gold":["smoke/concepts/harbor-lighthouse.md"]},` +
		`{"id":"n1","question":"a question about nothing the bundle holds","category":"negative"}]`
	require.NoError(t, os.WriteFile(set, []byte(body), 0o600))
	return set
}

// Without an embeddings endpoint the word search answers; neither a question nor a path is in the document.
func TestEvalRunByWords(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	out, raw := filepath.Join(t.TempDir(), "out"), filepath.Join(t.TempDir(), "answers.json")
	code, printed := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, smoke, flagQuestions, evalQuestions(t), flagMode, modeFTS, "--out", out, "--raw", raw)
	require.Equal(t, 0, code, printed.stderr)
	doc := mustJSON(t, printed)
	assert.EqualValues(t, 1, doc["schema"])
	assert.EqualValues(t, 1, doc["answerable"])
	assert.EqualValues(t, 1, doc["negative"])
	arm, ok := doc["arm"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, modeFTS, arm["mode"])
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

// A corpus with a line that looks like a secret is refused before anything is
// written, each finding on stderr, never a value; with --allow-secrets the run goes on.
func TestEvalRunRefusesWhatLooksLikeASecret(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	corpus := filepath.Join(t.TempDir(), "leaky")
	require.NoError(t, os.MkdirAll(corpus, 0o700))
	require.NoError(t, os.CopyFS(corpus, os.DirFS(smoke)))
	line := "ghp_" + "A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	require.NoError(t, os.WriteFile(filepath.Join(corpus, "leaky.md"),
		[]byte("# Leaky\n\nA note beside the concepts, with a key in it: "+line+".\n"), 0o600))

	code, printed := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, corpus, flagQuestions, evalQuestions(t), flagMode, modeFTS)
	assert.Equal(t, 1, code, printed.stderr)
	assert.Empty(t, printed.stdout, "no document: the run did not start")
	assert.Contains(t, printed.stderr, "leaky.md:3 (an API key)")
	assert.NotContains(t, printed.stderr, "A1b2", "the value never reaches stderr")
	assert.Contains(t, printed.stderr, "--allow-secrets")
	assert.NotContains(t, printed.stderr, "what it wrote stands", "nothing was written")

	code, printed = runArgs(t, cmdEval, cmdEvalRun, flagCorpus, corpus, flagQuestions, evalQuestions(t), flagMode, modeFTS, "--allow-secrets")
	require.Equal(t, 0, code, printed.stderr)
	doc := mustJSON(t, printed)
	assert.Equal(t, "eval-leaky", doc["corpus"].(map[string]any)["slug"], "the default slug is the directory's name")
}

// The all arm rides the words through `--mode fts`; the rare-word queries are counted, never written.
func TestEvalRunByWordsUnderTheAllArm(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	code, printed := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, smoke, flagQuestions, evalQuestions(t), flagMode, modeFTS, flagArm, "all")
	require.Equal(t, 0, code, printed.stderr)
	doc := mustJSON(t, printed)
	arm, ok := doc["arm"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, modeFTS, arm["mode"])
	assert.Equal(t, "all", arm["fusion"])
	shape, ok := doc["shape"].(map[string]any)
	require.True(t, ok)
	all, ok := shape["all"].(map[string]any)
	require.True(t, ok)
	for _, n := range []string{"rare2", "rare3"} {
		rare, ok := all[n].(map[string]any)
		require.True(t, ok, n)
		assert.EqualValues(t, 2, rare["questions"], n)
		assert.EqualValues(t, 1, rare["answerable"], n)
	}
	assert.NotContains(t, printed.stdout, "WHERE DOES")
}

// With --no-import a stored bundle is asked by --slug alone: the document says the bundle and no files.
func TestEvalRunNoImportWithoutACorpus(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	set := evalQuestions(t)
	code, first := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, smoke, "--slug", "kept", flagQuestions, set, flagMode, modeFTS)
	require.Equal(t, 0, code, first.stderr)

	code, again := runArgs(t, cmdEval, cmdEvalRun, "--no-import", "--slug", "kept", flagQuestions, set, flagMode, modeFTS)
	require.Equal(t, 0, code, again.stderr)
	doc := mustJSON(t, again)
	corpus, ok := doc["corpus"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "kept", corpus["slug"])
	assert.EqualValues(t, 0, corpus["files"])
	assert.Equal(t, mustJSON(t, first)["rank"], doc["rank"], "the same bundle answers the same")
	stored, ok := doc["import"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, false, stored["ran"])
}

// A vector arm needs an embeddings endpoint, and --rerank a rerank endpoint: failures, not usage errors.
func TestEvalRunRefusesWhatTheConfigurationCannot(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	set := evalQuestions(t)

	code, out := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, smoke, flagQuestions, set, flagMode, "vector")
	assert.Equal(t, 1, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_EMBEDDINGS_BASE_URL")
	assert.Empty(t, out.stdout)

	code, out = runArgs(t, cmdEval, cmdEvalRun, flagCorpus, smoke, flagQuestions, set, flagMode, modeFTS, "--rerank", "made/model")
	assert.Equal(t, 1, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_RERANK_BASE_URL")
}

// A run that named a reranker and had no answer in its order exits 1 with one
// line — the model and the modes' counts, never a question — and writes no document.
func TestEvalRunExitsOneWhenItsRerankerOrderedNothing(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(endpoint.Close)
	t.Setenv("CAPSA_RERANK_BASE_URL", endpoint.URL+"/v1")
	out := filepath.Join(t.TempDir(), "out")
	code, printed := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, smoke, flagQuestions, evalQuestions(t), flagMode, modeFTS, "--rerank", "made/model", "--out", out)
	assert.Equal(t, 1, code, printed.stderr)
	assert.Empty(t, printed.stdout)
	assert.Contains(t, printed.stderr, "the reranker ordered no answer: made/model; modes: fts 2\n")
	assert.NotContains(t, printed.stderr, "WHERE DOES")
	assert.NoFileExists(t, filepath.Join(out, "last.json"), "a figure without what the run asked for is not kept")
}

// evalKept writes a made-up question set and two hit lists: the second has one
// gold moved out of its first five. It answers the three paths.
func evalKept(t *testing.T) (set, before, after string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	set = write("questions.json", `[
		{"id":"q1","question":"WHERE DOES THE LIGHTHOUSE KEEP ITS OARS","category":"exact","gold":["made/a.md"]},
		{"id":"q2","question":"which oar is the longest one","category":"morph","gold":["made/b.md"]},
		{"id":"q3","question":"what the ledger lists","category":"morph","gold":["made/d.md"]},
		{"id":"q4","question":"WHO RINGS THE FERRY BELL","category":"xling","gold":["made/e.md"]},
		{"id":"q5","question":"a plain question","category":"multi","gold":["made/f.md"]},
		{"id":"n1","question":"a question about nothing","category":"negative"}]`)
	const common = `"q1":{"paths":["x","a"],"mode":"vector"},"q2":{"paths":["b"]},` +
		`"q4":{"paths":["e"]},"q5":{"paths":["f"]},"n1":{"paths":[]}`
	before = write("before-hits.json", `{"raw":{`+common+`,"q3":{"paths":["x","y","z","d"],"mode":"vector"}}}`)
	after = write("after-hits.json", `{"raw":{`+common+`,"q3":{"paths":["x","y","z","v","w","d"],"mode":"vector"}}}`)
	return set, before, after
}

// `capsa eval score` makes a document of a kept answer, with no question in it;
// `capsa eval compare` sets one against the other: the gate exits 1 at
// --max-drop-r5 0 and 0 at 1 for one question dropped.
func TestEvalScoreAndCompare(t *testing.T) {
	clearSettings(t)
	set, before, after := evalKept(t)
	scored := filepath.Join(t.TempDir(), "scored")
	b, a := filepath.Join(scored, "before.json"), filepath.Join(scored, "after.json")

	code, out := runArgs(t, cmdEval, cmdEvalScore, flagQuestions, set, before, "--out", b)
	require.Equal(t, 0, code, out.stderr)
	doc := mustJSON(t, out)
	assert.EqualValues(t, 1, doc["schema"])
	assert.Equal(t, "before-hits.json", doc["source"])
	assert.EqualValues(t, 5, doc["answerable"])
	assert.InDelta(t, 100.0, doc["metrics"].(map[string]any)["R@5"], 1e-9)
	assert.Equal(t, map[string]any{"vector": float64(2)}, doc["modes"], "the answers that name their mode")
	assert.NotContains(t, out.stdout, "LIGHTHOUSE", "no question in the document")
	written, err := os.ReadFile(b)
	require.NoError(t, err)
	assert.JSONEq(t, out.stdout, string(written))

	code, out = runArgs(t, cmdEval, cmdEvalScore, flagQuestions, set, after, "--out", a)
	require.Equal(t, 0, code, out.stderr)

	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--max-drop-r5", "0")
	assert.Equal(t, 1, code, out.stdout)
	assert.Contains(t, out.stdout, "REGRESSION: R@5 dropped 1 questions and MRR@10 0.083; at most 0 allowed")
	assert.Contains(t, out.stderr, "eval compare: REGRESSION", "the reason is on stderr")
	for _, args := range [][]string{{"compare", b, a, "--max-drop-r5", "1"}, {"compare", b, a}} {
		code, out = runArgs(t, append([]string{cmdEval}, args...)...)
		assert.Equal(t, 0, code, out.stdout)
		assert.Contains(t, out.stdout, "no regression")
		assert.Contains(t, out.stdout, "before before.json, after after.json: 5 answerable questions")
	}

	// AFTER defaults to the last run under BEFORE's directory.
	require.NoError(t, os.WriteFile(filepath.Join(scored, "last.json"), written, 0o644))
	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, "--json")
	require.Equal(t, 0, code, out.stderr)
	cmp := mustJSON(t, out)
	assert.Equal(t, "last.json", cmp["after"])
	assert.Equal(t, false, cmp["regression"], "a document against itself")
	assert.EqualValues(t, 1, cmp["max_drop_questions"])
	paired, ok := cmp["paired"].([]any)
	require.True(t, ok)
	at5, ok := paired[1].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"cut": float64(5), "both": float64(5), "only_before": float64(0), "only_after": float64(0)}, at5)

	for _, args := range [][]string{
		{cmdEvalScore, "kept.json"},
		{cmdEvalScore, flagQuestions, fileQuestions},
		{cmdEvalCompare, b, "--max-drop-r5", "-1"},
		{cmdEvalCompare, b, a, "c.json"},
		{cmdEvalCompare},
	} {
		code, out := runArgs(t, append([]string{cmdEval}, args...)...)
		assert.Equal(t, 2, code, "eval %s: %s", strings.Join(args, " "), out.stderr)
	}
	code, out = runArgs(t, cmdEval, cmdEvalCompare, set, a)
	assert.Equal(t, 1, code, out.stdout)
	assert.Contains(t, out.stderr, "not a document of capsa eval")
	assert.NotContains(t, out.stderr, "LIGHTHOUSE", "a private file is not quoted")
}

// The help of `capsa eval` and of its three commands is each under 60 lines.
func TestEvalHelpIsShort(t *testing.T) {
	total := 0
	for _, args := range [][]string{{cmdEval}, {cmdEval, cmdEvalRun}, {cmdEval, cmdEvalScore}, {cmdEval, cmdEvalCompare}} {
		code, out := runArgs(t, append(slices.Clone(args), "--help")...)
		require.Equal(t, 0, code, out.stderr)
		n := len(strings.Split(strings.TrimRight(out.stdout, "\n"), "\n"))
		assert.Less(t, n, 60, "eval %s:\n%s", strings.Join(args, " "), out.stdout)
		total += n
	}
	assert.Less(t, total, 60, "the four helps together")
}

// With --split a document carries three columns, and the gate of a comparison
// is on the holdout's: a dropped question counts there, and not on the dev half.
// A document split as another set than the file's is refused. Files alone.
func TestEvalCompareGatesOnTheHoldout(t *testing.T) {
	clearSettings(t)
	set, before, after := evalKept(t)
	scored := filepath.Join(t.TempDir(), "scored")
	b, a := filepath.Join(scored, "before.json"), filepath.Join(scored, "after.json")
	splitFile := func(name, set, dev, holdout string) string {
		path := filepath.Join(t.TempDir(), name)
		body := `{"schema":1,"set":"` + set + `","seed":42,"dev_share":0.2,"strata":["category"],"dev":[` + dev + `],"holdout":[` + holdout + `]}`
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	devDropped := splitFile("dev.json", "made", `"q3"`, `"q1","q2","q4","q5","n1"`)
	holdoutDropped := splitFile("holdout.json", "made", `"q1"`, `"q2","q3","q4","q5"`)
	other := splitFile("other.json", "another", `"q1"`, `"q2","q3","q4","q5"`)

	code, out := runArgs(t, cmdEval, cmdEvalScore, flagQuestions, set, before, "--out", b, "--split", devDropped)
	require.Equal(t, 0, code, out.stderr)
	cols, ok := mustJSON(t, out)["split"].(map[string]any)
	require.True(t, ok, out.stdout)
	assert.Equal(t, "made", cols["set"])
	assert.EqualValues(t, 1, cols["dev"].(map[string]any)["answerable"])
	assert.EqualValues(t, 4, cols["holdout"].(map[string]any)["answerable"])
	assert.InDelta(t, 100.0, cols["holdout"].(map[string]any)["R@5"], 1e-9)
	assert.EqualValues(t, 5, cols["all"].(map[string]any)["answerable"])
	// The whole set's figures are the document's own.
	assert.Equal(t, mustJSON(t, out)["metrics"].(map[string]any)["R@5"], cols["all"].(map[string]any)["R@5"])

	code, out = runArgs(t, cmdEval, cmdEvalScore, flagQuestions, set, after, "--out", a)
	require.Equal(t, 0, code, out.stderr)

	// The dropped question is a dev one: the holdout did not move.
	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--split", devDropped, "--max-drop-r5", "0")
	require.Equal(t, 0, code, out.stdout)
	assert.Contains(t, out.stdout, "the gate is on the holdout — split made (seed 42, strata category)")
	assert.Contains(t, out.stdout, "drop: R@5 0 questions")
	assert.Contains(t, out.stdout, "no regression")

	// The same two documents, the dropped question a holdout one: exit 1.
	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--split", holdoutDropped, "--max-drop-r5", "0")
	assert.Equal(t, 1, code, out.stdout)
	assert.Contains(t, out.stderr, "eval compare: REGRESSION: R@5 dropped 1 questions and MRR@10 0.083; at most 0 allowed")

	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--split", holdoutDropped, "--max-drop-r5", "1", "--json")
	require.Equal(t, 0, code, out.stderr)
	hold, ok := mustJSON(t, out)["holdout"].(map[string]any)
	require.True(t, ok, out.stdout)
	assert.Equal(t, "made (seed 42, strata category)", hold["split"])
	assert.Equal(t, false, hold["regression"])

	// The document was split as "made": a file naming another set is refused.
	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--split", other)
	assert.Equal(t, 1, code, out.stdout)
	assert.Contains(t, out.stderr, "another set")
}

// A gate file written before the run judges the comparison, and the exit code
// is its verdict. A document run under another content of the file is refused.
// Files alone: no server, no configuration.
func TestEvalCompareByAGateFile(t *testing.T) {
	clearSettings(t)
	set, before, after := evalKept(t)
	dir := t.TempDir()
	b, a := filepath.Join(dir, "before.json"), filepath.Join(dir, "after.json")
	split := filepath.Join(dir, "split.json")
	require.NoError(t, os.WriteFile(split, []byte(`{"schema":1,"set":"made","seed":42,"dev_share":0.2,"strata":["category"],"dev":["q1"],"holdout":["q2","q3","q4","q5"]}`), 0o600))
	code, out := runArgs(t, cmdEval, cmdEvalScore, flagQuestions, set, before, "--out", b)
	require.Equal(t, 0, code, out.stderr)
	code, out = runArgs(t, cmdEval, cmdEvalScore, flagQuestions, set, after, "--out", a)
	require.Equal(t, 0, code, out.stderr)

	// A gate, and the after document as a run writes it under it.
	const decision = `"decision":"a pass: nothing changes; a fail: the arm is not proposed"`
	gate := func(threshold string) (path, body string) {
		body = `{"schema":1,"name":"the words hold","set":"made","metric":"R@5","arm":"fts","max_drop_questions":` + threshold + `,` + decision + `}`
		path = filepath.Join(dir, "gate-"+threshold+".json")
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path, body
	}
	under := func(body string) {
		raw, err := os.ReadFile(a)
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, json.Unmarshal(raw, &doc))
		sum := sha256.Sum256([]byte(body))
		doc["arm"] = map[string]any{"mode": modeFTS, "limit": 50}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(body), &record))
		record["file"], record["sha256"] = "gate.json", hex.EncodeToString(sum[:])
		doc["gate"] = record
		raw, err = json.Marshal(doc)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(a, raw, 0o600))
	}

	// One question left the first five on the holdout: a regression at 0.
	zero, body := gate("0")
	under(body)
	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--split", split, "--gate", zero)
	assert.Equal(t, 1, code, out.stdout)
	assert.Contains(t, out.stdout, "gate the words hold: REGRESSION — R@5 dropped 1 questions on the holdout, at most 0 allowed")
	assert.Contains(t, out.stdout, "decision, written before the run: a pass: nothing changes; a fail: the arm is not proposed")
	assert.Contains(t, out.stderr, "error: eval compare: gate the words hold: REGRESSION — R@5 dropped 1 questions on the holdout, at most 0 allowed\n")
	assert.Contains(t, out.stderr, "decision, written before the run: a pass: nothing changes")

	// The same documents under a gate that allows one: no regression.
	one, body := gate("1")
	under(body)
	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--split", split, "--gate", one, "--json")
	require.Equal(t, 0, code, out.stderr)
	hold, ok := mustJSON(t, out)["holdout"].(map[string]any)
	require.True(t, ok, out.stdout)
	verdict, ok := hold["gate"].(map[string]any)
	require.True(t, ok, out.stdout)
	assert.Equal(t, "the words hold", verdict["name"])
	assert.Equal(t, false, verdict["regression"])
	assert.EqualValues(t, 1, verdict["max_drop_questions"])

	// The file was edited after the run: its hash is another one now.
	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--split", split, "--gate", zero)
	assert.Equal(t, 1, code, out.stdout)
	assert.Contains(t, out.stderr, "after.json records the hash of another content of it")

	// A gate judges the holdout alone, and carries its own threshold.
	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--gate", one)
	assert.Equal(t, 2, code, out.stdout)
	assert.Contains(t, out.stderr, "--gate judges the holdout's column: name the split with --split")
	code, out = runArgs(t, cmdEval, cmdEvalCompare, b, a, "--split", split, "--gate", one, "--max-drop-r5", "0")
	assert.Equal(t, 2, code, out.stdout)
	assert.Contains(t, out.stderr, "--gate carries its threshold")
	// A gate for another set than the split's is refused, before anything is asked of the store.
	other := filepath.Join(dir, "other.json")
	require.NoError(t, os.WriteFile(other, []byte(strings.Replace(body, `"set":"made"`, `"set":"another"`, 1)), 0o600))
	// No store is asked: the address is one nothing listens on.
	t.Setenv(envDatabaseURL, "postgres://capsa@127.0.0.1:1/capsa")
	code, out = runArgs(t, cmdEval, cmdEvalRun, flagQuestions, set, "--slug", "evaltest", "--no-import", flagMode, modeFTS, "--split", split, "--gate", other)
	assert.Equal(t, 2, code, out.stdout)
	assert.Contains(t, out.stderr, "--gate is written for the set another and --split is made's")
}

// quoted is a figure the README takes from the benchmark document: how the
// README writes it, and how the document does.
var quoted = []struct{ readme, says string }{
	{"| 30 % | 50 % | 59 % | 67 % | 0.419 |", "| 30 % | 50 % | **59 %** | 67 % | 0.419 |"},
	{"| 51 % | 74 % | 80 % | 86 % | 0.641 |", "| 51 % | 74 % | **80 %** | 86 % | 0.641 |"},
	{"| 64 % | 89 % | 90 % | 90 % | 0.761 |", "| 64 % | 89 % | **90 %** | 90 % | 0.761 |"},
	{"61.6 %", "| Word | 61.6 % | 68.1 % |"},
	{"72.7 % by words", "| Word | 72.7 % | 79.0 % |"},
	{"64.4 %", "| Vector | 64.4 % | 70.6 % |"},
	{"75.3 % by vectors", "| Vector | 75.3 % | 81.3 % |"},
	{"898 concepts", "imported as 898 concepts, 5,758 chunks"},
	{"70 answerable", "70 answerable, each with one gold file"},
	{"55 ms", "the word search's 55 ms"},
	{"293 ms", "The vector search is 293 ms against the word search's 55 ms"},
	{"3.0 ms", "| A page, 20 rows | **3.0 ms** | 3.8 ms |"},
	{"101 ms", "a `memory_put` is the store's 101 ms to the millisecond"},
	{"1.1 ms", "| **1.1 ms** | 1.5 ms |"},
	{"829 ms", "the vector arm's 829 ms is the store's 293 ms"},
	{"46 s", "The slowest call of that morning took 46 s"},
	{"116 ms", "the word search is 116 ms through the product and 55 ms at the store"},
	// The `cheap` row's three figures and the `best` row's, as the benchmark's presets table writes them.
	{"1 434 ms", "| `v1` · 1024 · `rerank-3-lite` | 1 434 ms / 9.5 s |"},
	{"84.3 % / 0.701", "| **84.3 % / 0.701** | 0.04 | 0.68 s / 0.91 s |"},
	{"0.68 s / 0.91 s", "| **84.3 % / 0.701** | 0.04 | 0.68 s / 0.91 s |"},
	{"0.04", "| **84.3 % / 0.701** | 0.04 | 0.68 s / 0.91 s |"},
	{"90.0 % / 0.761", "| 90.0 % / 0.761 | 0.14, plus the query's embedding | 1 434 ms / 9.5 s |"},
	{"11.8 MB", "11.8 MB for the benchmark's 5,758 chunks"},
	{"23.6 MB", "against 23.6 MB at 1024"},
	{"28 %", "293 (−28 %) under"},
	// The width of the default model, and its two rows on the public sets beside the former default's.
	{"the first place is lost on seven questions of 70 and won on none", "The first place is lost on seven questions of 70 and won on none (0 / 34 / 7 at R@1)"},
	{"the default model reaches 0.379 and 0.755", "NFCorpus nDCG@10 0.379 at 1024 against 0.369 at 512, SciFact 0.755 against 0.756"},
	{"0.379 against 0.369", "NFCorpus nDCG@10 0.379 at 1024 against 0.369 at 512"},
	{"0.755 against 0.756", "SciFact 0.755 against 0.756"},
	// The benchmark gives the public sets' nDCG@10 to more decimals than the README prints.
	{"nDCG@10 0.297", "the word search 0.297 and 0.642"},
	{"on SciFact 0.642", "and 0.642"},
	{"reaches 0.325 and 0.671", "A small local model reaches nDCG@10 0.325 and 0.671"},
	// The resource benchmark: the README rounds, and writes the 32-client stage.
	{"capsa 16 to 37 MiB", "capsa goes from 16.2 MiB to 37.2"},
	{"the previous store 68 to 831 MiB", "the store before 0.5.0 from 68.2 MiB (the 10,000 vector run, idle) to 830.6"},
	{"a search by words at p95", "| 1,000 | Word | 37.2 | 522.5 | 1189.96 |"},
}

// decimalFigure is a number written with a decimal point.
var decimalFigure = regexp.MustCompile(`\d+(?:[ ,]\d{3})*\.\d+`)

// decimalsAgree holds, for one quoted figure, that every decimal of the
// README's form is the benchmark's, found in order: the document may carry
// decimals the README does not quote.
func decimalsAgree(t *testing.T, q struct{ readme, says string }) {
	t.Helper()
	a, b := decimalFigure.FindAllString(q.readme, -1), decimalFigure.FindAllString(q.says, -1)
	next := 0
	for _, form := range a {
		d := len(form) - strings.IndexByte(form, '.') - 1
		scale := math.Pow(10, float64(d))
		want := figure(t, form)
		found := false
		for ; next < len(b) && !found; next++ {
			found = math.Abs(want-math.Round(figure(t, b[next])*scale)/scale) < 1e-9
		}
		assert.True(t, found, "the benchmark: the README prints %s, the document's string holds %v", form, b)
	}
}

// figure is a decimal as a number, its thousands' separators aside.
func figure(t *testing.T, s string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(strings.NewReplacer(" ", "", ",", "").Replace(s), 64)
	require.NoError(t, err)
	return v
}

// The README's numbers are held by the benchmark document: a figure changed
// on one side alone fails here and names both. Files alone: no server, no
// configuration.
func TestReadmeQuotesTheBenchmark(t *testing.T) {
	readme := squashed(readmeBytes(t, "../../README.md"))
	benchmark := squashed(readmeBytes(t, filepath.Join("..", "..", "docs", "benchmark.md")))
	for _, q := range quoted {
		assert.Contains(t, readme, squashed(q.readme), "README.md, «Quality and cost», against docs/benchmark.md")
		assert.Contains(t, benchmark, squashed(q.says), "docs/benchmark.md, which README.md's «Quality and cost» quotes: %s", q.readme)
		decimalsAgree(t, q)
	}
}

// rowNumber is a number as a document prints it: digits, with a thousands'
// separator and a decimal part or without one.
var rowNumber = regexp.MustCompile(`\d+(?:[ ,]\d{3})*(?:\.\d+)?`)

// rowName is a day or a version of three parts: a name, not a figure.
var rowName = regexp.MustCompile(`\d{4}-\d{2}-\d{2}|\d+\.\d+\.\d+`)

// rowFigures is every number a text carries, a day and a version aside.
func rowFigures(s string) []string {
	out := rowNumber.FindAllString(rowName.ReplaceAllString(s, " "), -1)
	for i, f := range out {
		out[i] = strings.NewReplacer(" ", "", ",", "").Replace(f)
	}
	return out
}

// docSection is a document from one of its headings to the next heading of
// the same level.
func docSection(t *testing.T, doc, heading string) string {
	t.Helper()
	_, rest, found := strings.Cut(doc, heading+"\n")
	require.True(t, found, "the heading %q", heading)
	section, _, found := strings.Cut(rest, "\n## ")
	require.True(t, found, "a heading follows %q", heading)
	return section
}

// The decision's row quotes the benchmark's own figures: every number its
// reason carries is in the benchmark's section on the two stores, written as
// it is there and never rounded anew. Files alone: no server, no configuration.
func TestDesignQuotesTheBenchmark(t *testing.T) {
	design := readmeBytes(t, "../../docs/design.md")
	var row string
	for line := range strings.SplitSeq(design, "\n") {
		if strings.HasPrefix(line, "| 2026-12-10 | The store moves to PostgreSQL 17") {
			row = line
		}
	}
	cells := strings.Split(row, "|")
	require.Len(t, cells, 6, "docs/design.md, §7: the row of the move — a day, a decision, a reason, a rejected")
	quoted := rowFigures(cells[2] + " " + cells[3])
	require.NotEmpty(t, quoted, "docs/design.md, §7: the row of the move quotes figures")
	twoStores := docSection(t, readmeBytes(t, "../../docs/benchmark.md"), "## The two stores on one corpus (2026-12-10)")
	held := map[string]bool{}
	for _, f := range rowFigures(twoStores) {
		held[f] = true
	}
	for _, f := range quoted {
		assert.True(t, held[f], "docs/design.md, §7 prints %s: docs/benchmark.md, «The two stores on one corpus», does not", f)
	}
}

// readmeBytes reads a document of the tree, or fails the test.
func readmeBytes(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(raw)
}

// squashed is a text as a figure is compared in it: no space of any kind, no markdown emphasis.
func squashed(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r), r == '*', r == ' ':
			return -1
		}
		return r
	}, s)
}

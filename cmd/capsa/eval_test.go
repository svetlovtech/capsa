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
	"time"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/internal/usage"
)

// Command and flag names of `capsa eval`, its two baselines and the search mode.
const (
	fileQuestions       = "q.json"
	flagQuestions       = "--questions"
	cmdEval             = "eval"
	cmdEvalCompare      = "compare"
	cmdEvalReplay       = "replay"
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
		// The bigram asks the two legs, alone or beside a page arm that rides the words.
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagMode, modeFTS, flagArm, "bigram-025"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagMode, modeFTS, flagArm, "title-top,bigram-025"},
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
		// The reviewed set is asked in place of a question file, each case in the mode it was kept in,
		// over the product's own arm; it names the base.
		{cmdEval, cmdEvalRun, "--cases", "x", flagQuestions, fileQuestions},
		{cmdEval, cmdEvalRun, "--cases", "x", flagMode, modeFTS},
		{cmdEval, cmdEvalRun, "--cases", "x", "--slug", "y"},
		{cmdEval, cmdEvalRun, "--cases", "x", flagArm, "w-06"},
		{cmdEval, cmdEvalRun, "--cases", "x", "--prior", priorRRF60},
		{cmdEval, cmdEvalRun, "--cases", "x", flagBaseline, baselineNoMemory},
	} {
		code, out := runArgs(t, tc...)
		assert.Equal(t, 2, code, "%s: %s", strings.Join(tc, " "), out.stderr)
	}
	// The reviewed set with no question file passes the usage: it fails on what is stored, not on a flag.
	code, out := runArgs(t, cmdEval, cmdEvalRun, "--cases", "nope")
	assert.Equal(t, 1, code, "%s", out.stderr)
	assert.NotContains(t, out.stderr, "--questions")
	assert.NotContains(t, out.stderr, flagMode)
	// A fusion with everything as it should be fails on the configuration, not on the flag; a list too.
	code, out = runArgs(t, cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "rrf-60+cut-05")
	assert.Equal(t, 1, code, "%s", out.stderr)
	assert.NotContains(t, out.stderr, flagArm)
	code, out = runArgs(t, cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagArm, "rrf-60,w-06+cut-05", "--gate", ",")
	assert.Equal(t, 1, code, "%s", out.stderr)
	assert.NotContains(t, out.stderr, flagArm)
	assert.NotContains(t, out.stderr, "--gate")
	// A word arm beside a page arm passes by the words: it fails on what is named, not on the flag.
	code, out = runArgs(t, cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagMode, modeFTS, flagArm, "all,title-top")
	assert.Equal(t, 1, code, "%s", out.stderr)
	assert.NotContains(t, out.stderr, flagArm)
}

// By the words every arm of a list is asked apart: an arm over the words stands beside a page arm that
// rides the mode, and the bigram and a fusion — the two legs — refuse the list they are in. By the
// vectors every list stands.
func TestEvalRunArmsByTheWordsAreAskedApart(t *testing.T) {
	for _, tc := range []struct {
		arms  string
		byFTS bool
	}{
		{"all", true},
		{"title-top", true},
		{"all,title-top", true},
		{"ppr-term,substr,title-top", true},
		{"elbow-10,fold-lex-05,demote-lex-05,title-top", true},
		{"bigram-025", false},
		{"all,bigram-025", false},
		{"title-top,rrf-60", false},
		{"all,cap-2", false},
	} {
		fused, err := parseArms(tc.arms)
		require.NoError(t, err, tc.arms)
		err = (&evalRunFlags{mode: modeFTS}).checkArms(fused)
		if tc.byFTS {
			assert.NoError(t, err, "%s by the words", tc.arms)
			continue
		}
		require.Error(t, err, "%s asks the vectors", tc.arms)
		assert.Contains(t, err.Error(), "--mode "+modeFTS, "%s: the message names what goes by the words", tc.arms)
	}
	for _, arms := range []string{"bigram-025", "rrf-60", "all,title-top"} {
		fused, err := parseArms(arms)
		require.NoError(t, err, arms)
		assert.NoError(t, (&evalRunFlags{mode: "vector"}).checkArms(fused), "%s by the vectors", arms)
	}
	// A reranker is refused beside any arm, the words' too.
	fused, err := parseArms("all,title-top")
	require.NoError(t, err)
	assert.Error(t, (&evalRunFlags{mode: modeFTS, rerank: "a-model"}).checkArms(fused))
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

// rerankTokens is what the counting reranker's answers report of an exchange.
const rerankTokens = 7

// countingReranker answers /rerank as a generic endpoint does — every document scored, the first highest, and
// rerankTokens an exchange — and counts its exchanges and the texts they carried.
func countingReranker(t *testing.T) (*httptest.Server, *providerCounts) {
	t.Helper()
	counts := &providerCounts{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Documents []string `json:"documents"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		counts.mu.Lock()
		counts.batches++
		counts.texts += len(req.Documents)
		counts.mu.Unlock()
		results := make([]map[string]any, 0, len(req.Documents))
		for i := range req.Documents {
			results = append(results, map[string]any{keyIndex: i, "relevance_score": len(req.Documents) - i})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "usage": map[string]any{"total_tokens": rerankTokens}})
	}))
	t.Cleanup(srv.Close)
	return srv, counts
}

// A run's calls are counted as a server's and an import's are: the arm's service is wired as every service of the
// CLI is — the meter bound to the store — so every exchange with a provider stands on a usage row, one call an
// exchange, with the texts and the tokens the answer reported. A run that asks no provider grows no row.
func TestEvalRunGrowsTheUsageRows(t *testing.T) {
	tests := []struct {
		name       string
		mode       string
		args       []string // beside --corpus, --questions and --mode
		embeddings bool     // the run stands an embeddings endpoint
		rerank     bool     // the run stands a rerank endpoint and names its model
		role       string   // of every row; "" when no provider is asked and no row stands
		model      string   // of every row
		kinds      []string // the rows', each once
		tokens     int64    // an exchange, as the provider's answers report them; zero when they report none
	}{
		{name: "the product's vector arm", mode: "vector", embeddings: true, role: "embeddings", model: "bge-m3",
			kinds: []string{"document", "query"}},
		{name: "a reranker on every question", mode: modeFTS, args: []string{"--rerank", "made/model"}, rerank: true, role: "rerank",
			model: "made/model", kinds: []string{"search"}, tokens: rerankTokens},
		{name: "by the words", mode: modeFTS},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearSettings(t)
			home, _, dsn := teststore.StoreOnDB(t)
			t.Setenv(envDatabaseURL, dsn)
			smoke := smokeBundle(t)  // before the first runArgs: each call changes the working directory
			var seen *providerCounts // what the provider the run asked was asked for
			var host string
			if tt.embeddings {
				endpoint, counts := countingProvider(t)
				t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", endpoint.URL+"/v1")
				t.Setenv(envEmbeddingsModel, tt.model)
				t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")
				seen, host = counts, usage.HostOf(endpoint.URL)
			}
			if tt.rerank {
				endpoint, counts := countingReranker(t)
				t.Setenv("CAPSA_RERANK_BASE_URL", endpoint.URL+"/v1")
				seen, host = counts, usage.HostOf(endpoint.URL)
			}
			code, printed := runArgs(t, slices.Concat([]string{cmdEval, cmdEvalRun, flagCorpus, smoke, flagQuestions, evalQuestions(t), flagMode, tt.mode}, tt.args)...)
			require.Equal(t, exitOK, code, printed.stderr)

			rows, err := home.UsageRows(t.Context(), time.Now().Add(-24*time.Hour), 100)
			require.NoError(t, err)
			if tt.role == "" {
				assert.Empty(t, rows, "no provider was asked: no row stands")
				return
			}
			seen.mu.Lock()
			batches, texts := seen.batches, seen.texts
			seen.mu.Unlock()
			require.Positive(t, batches, "the provider was asked")
			var calls, carried int64
			kinds := map[string]bool{}
			for _, row := range rows {
				assert.Equal(t, tt.role, row.Role, "%+v", row)
				assert.Equal(t, tt.model, row.Model, "%+v", row)
				assert.Equal(t, host, row.Host, "the endpoint's host alone, never the address: %+v", row)
				assert.Zero(t, row.Errors, "%+v", row)
				assert.Equal(t, row.Calls*tt.tokens, row.Tokens, "the tokens the answers reported: %+v", row)
				if tt.tokens == 0 {
					assert.Equal(t, row.Calls, row.NoUsage, "an answer that reports no tokens is counted under no_usage: %+v", row)
				} else {
					assert.Zero(t, row.NoUsage, "%+v", row)
				}
				kinds[row.Kind] = true
				calls += row.Calls
				carried += row.Texts
			}
			assert.Len(t, rows, len(tt.kinds))
			for _, kind := range tt.kinds {
				assert.True(t, kinds[kind], "a row of the %s kind", kind)
			}
			assert.EqualValues(t, batches, calls, "one call an exchange the provider saw")
			assert.EqualValues(t, texts, carried, "the texts the exchanges carried")
		})
	}
}

// An arm of the words is refused where the normalisation is off, before the import writes the corpus: the store
// would refuse the arm after it, and the report would have cost the import for nothing. The other arms do not ask
// the normaliser and run as they do.
func TestEvalRunRefusesAnArmOfTheWordsWhereTheNormalisationIsOff(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	set := evalQuestions(t)
	t.Setenv("CAPSA_FTS_NORM", "0")

	for _, arm := range []string{"dual-token", "prf-words"} {
		code, out := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, smoke, "--slug", "words-off", flagQuestions, set, flagMode, modeFTS, "--arm", arm)
		assert.Equal(t, 1, code, out.stderr)
		assert.Contains(t, out.stderr, "CAPSA_FTS_NORM", arm)
		assert.Empty(t, out.stdout, arm)
	}
	// Nothing was written: the bundle the runs named is not stored.
	code, out := runArgs(t, cmdEval, cmdEvalRun, "--no-import", "--slug", "words-off", flagQuestions, set, flagMode, modeFTS)
	assert.Equal(t, 1, code, out.stderr)
	assert.Contains(t, out.stderr, "the bundle is not stored")
	// The product's own arm asks the words as written and is not refused for the setting.
	code, out = runArgs(t, cmdEval, cmdEvalRun, flagCorpus, smoke, flagQuestions, set, flagMode, modeFTS)
	assert.Equal(t, 0, code, out.stderr)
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

// The help of `capsa eval` and of its four commands is each under 60 lines, and the five
// together under 72: a flag costs a line — `--restrict` took the one that was left, `--cases`
// took one more, and `replay` its command's own lines and one in `eval`'s list.
func TestEvalHelpIsShort(t *testing.T) {
	total := 0
	for _, args := range [][]string{{cmdEval}, {cmdEval, cmdEvalRun}, {cmdEval, cmdEvalScore}, {cmdEval, cmdEvalCompare}, {cmdEval, cmdEvalReplay}} {
		code, out := runArgs(t, append(slices.Clone(args), "--help")...)
		require.Equal(t, 0, code, out.stderr)
		n := len(strings.Split(strings.TrimRight(out.stdout, "\n"), "\n"))
		assert.Less(t, n, 60, "eval %s:\n%s", strings.Join(args, " "), out.stdout)
		total += n
	}
	assert.Less(t, total, 72, "the five helps together")
}

// `capsa eval replay` reads the last.json documents under a directory and its immediate
// subdirectories and sets two by two the ones that scored the same questions: one row a pair,
// before and after in name order, with the four figures and the days. A third document over
// other questions makes no row. Files alone.
func TestEvalReplay(t *testing.T) {
	clearSettings(t)
	set, before, after := evalKept(t)
	out := filepath.Join(t.TempDir(), "out")
	for name, hits := range map[string]string{"a": before, "b": after} {
		code, o := runArgs(t, cmdEval, cmdEvalScore, flagQuestions, set, hits, "--out", filepath.Join(out, name, "last.json"))
		require.Equal(t, 0, code, o.stderr)
	}
	// A document over other questions: no pair with the two.
	other := filepath.Join(t.TempDir(), "other.json")
	require.NoError(t, os.WriteFile(other, []byte(`[{"id":"q1","question":"WHERE DOES THE LIGHTHOUSE KEEP ITS OARS","category":"exact","gold":["made/a.md"]}]`), 0o600))
	code, o := runArgs(t, cmdEval, cmdEvalScore, flagQuestions, other, before, "--out", filepath.Join(out, "c", "last.json"))
	require.Equal(t, 0, code, o.stderr)

	code, o = runArgs(t, cmdEval, cmdEvalReplay, out, "--json")
	require.Equal(t, 0, code, o.stderr)
	rows := mustJSONArray(t, o)
	require.Len(t, rows, 1, o.stdout)
	row := rows[0]
	assert.Equal(t, filepath.ToSlash(filepath.Join(out, "a", "last.json")), row["before"])
	assert.Equal(t, filepath.ToSlash(filepath.Join(out, "b", "last.json")), row["after"])
	assert.Regexp(t, `^\d{4}-\d{2}-\d{2}$`, row["before_day"], "the day the document was written")
	assert.Equal(t, row["before_day"], row["after_day"])
	assert.EqualValues(t, 5, row["answerable"])
	assert.Equal(t, map[string]any{"won": float64(0), "lost": float64(1), "p": float64(1)}, row["sign"])
	assert.EqualValues(t, 100.0, row["before_r5"])
	assert.EqualValues(t, 80.0, row["after_r5"])
	assert.Contains(t, row["paired_verdict"], "not distinguishable on this stand")
	assert.NotContains(t, o.stdout, "LIGHTHOUSE", "no question in the document")

	code, o = runArgs(t, cmdEval, cmdEvalReplay, out, filepath.Join(out, "c", "last.json"))
	require.Equal(t, 0, code, o.stderr)
	assert.Contains(t, o.stdout, filepath.ToSlash(filepath.Join(out, "a", "last.json"))+"  ")
	assert.Contains(t, o.stdout, "paired verdict")
	assert.NotContains(t, o.stdout, filepath.ToSlash(filepath.Join(out, "c", "last.json")), "a document over other questions makes no row")

	// A file as it is; a document that is not one, and a missing path, are refused.
	code, o = runArgs(t, cmdEval, cmdEvalReplay, filepath.Join(out, "a", "last.json"), "--json")
	require.Equal(t, 0, code, o.stderr)
	assert.Len(t, mustJSONArray(t, o), 0, "one document: no pair")
	code, o = runArgs(t, cmdEval, cmdEvalReplay, set)
	assert.Equal(t, 1, code, o.stdout)
	assert.Contains(t, o.stderr, "not a document of capsa eval")
	assert.NotContains(t, o.stderr, "LIGHTHOUSE")
	code, _ = runArgs(t, cmdEval, cmdEvalReplay, filepath.Join(out, "nope"))
	assert.Equal(t, 1, code)
	code, _ = runArgs(t, cmdEval, cmdEvalReplay)
	assert.Equal(t, 2, code)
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

// quotedPair is one quotation a document takes from the benchmark: how the
// quoting document writes it, and how the benchmark's row does.
type quotedPair struct {
	readme, says string
}

// quoted is a figure the README takes from the benchmark document: how the
// README writes it, and how the document does.
var quoted = []quotedPair{
	// The word search through the product: its two rows, as the benchmark writes them.
	{"| 25.7 % | 42.9 % | 52.9 % | 62.9 % | 0.375 |", "| `CAPSA_FTS_NORM=0`: the word search over a chunk's text under `simple` | 25.7 % | 42.9 % | **52.9 %** | 62.9 % | 0.375 |"},
	{"| 30.0 % | 52.9 % | 60.0 % | 64.3 % | 0.427 |", "| The word search, the default: the normalised words, an English word reduced to its stem — 2026-12-12 | 30.0 % | 52.9 % | **60.0 %** | 64.3 % | 0.427 |"},
	// The call the rows were measured with, and its day.
	{"one `memory_search` a question with `limit: 50`, no embeddings endpoint, no reranker", "**The words through the product** — on PostgreSQL, one `memory_search` a question with `limit: 50`, no embeddings endpoint, no reranker,"},
	{"2026-12-11", "no embeddings endpoint, no reranker, 2026-12-11:"},
	{"898 concepts", "imported as 898 concepts, 5,758 chunks"},
	{"70 answerable", "70 answerable, each with one gold file"},
}

// decimalFigure is a number written with a decimal point.
var decimalFigure = regexp.MustCompile(`\d+(?:[ ,]\d{3})*\.\d+`)

// decimalsAgree holds, for one quoted figure, that every decimal of the
// README's form is the benchmark's, found in order: the document may carry
// decimals the README does not quote.
func decimalsAgree(t *testing.T, q quotedPair) {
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

// decimalsAreEqual holds, for one quoted figure, that every decimal of the
// design's form is, as a number, the benchmark's next one in order: 0.42 is
// 0.420, and 60.0 is not 60.04 — the cell is never rounded anew. It answers
// whether the pair agrees; the quoting test and TestDecimalsAreEqual assert.
func decimalsAreEqual(t *testing.T, q quotedPair) bool {
	t.Helper()
	a, b := decimalFigure.FindAllString(q.readme, -1), decimalFigure.FindAllString(q.says, -1)
	next := 0
	for _, form := range a {
		found := false
		for ; next < len(b) && !found; next++ {
			found = figure(t, form) == figure(t, b[next])
		}
		if !found {
			return false
		}
	}
	return true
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

// designQuoted is a figure design.md §7 quotes from the benchmark document:
// `in` is the decision's words that name its row of §7, and `pair` is the
// quotation — the cell as the row's reason writes it, and the benchmark's
// row. The quotation is read from that row's reason cell alone: a figure of
// another row, or of the named row's other cells, fails, and a quotation §7
// carries in another row is not the row's.
var designQuoted = []struct {
	in   string
	pair quotedPair
}{
	// The word search's row: the default since 2026-12-12, an earlier rule, an
	// identifier whole, and the search over the text with the normalisation off.
	{
		in: "Word search is BM25",
		pair: quotedPair{
			readme: "60.0 % R@5 and MRR@10 0.427 under the default since 2026-12-12 — the normalised words, an English word reduced to its stem",
			says:   "| The word search, the default: the normalised words, an English word reduced to its stem — 2026-12-12 | 30.0 % | 52.9 % | **60.0 %** | 64.3 % | 0.427 |",
		},
	},
	{
		in: "Word search is BM25",
		pair: quotedPair{
			readme: "58.6 % and 0.410 under an earlier rule, an identifier whole",
			says:   "| The word search over the normalised words, an identifier whole: the rule of every base made before | 27.1 % | 52.9 % | 58.6 % | 65.7 % | 0.410 |",
		},
	},
	{
		in: "Word search is BM25",
		pair: quotedPair{
			readme: "52.9 % and 0.375 with `CAPSA_FTS_NORM=0`",
			says:   "| `CAPSA_FTS_NORM=0`: the word search over a chunk's text under `simple` | 25.7 % | 42.9 % | **52.9 %** | 62.9 % | 0.375 |",
		},
	},
	// The hybrid's row, on the part of SciFact the CI gate asks.
	{
		in: "The hybrid of the vectors and the words is",
		pair: quotedPair{
			readme: "89.0 % R@5, above the vector leg and the word leg",
			says:   "| The product's hybrid | 74.3 % | 85.7 % | 89.0 % | 92.0 % | 0.806 | 82.8 % | 88.3 % | 89.2 % |",
		},
	},
}

// design.md §7 quotes the benchmark's rows: a figure its reasons carry is in
// the reason cell of the row its decision names, written as it is there and
// never rounded anew, and read from that row alone — a quotation §7 carries
// in another row satisfies nothing. §7 is read alone — the active rows of the
// section, with the document's HTML comments out — so a quotation kept as a
// comment fails the test. Files alone: no server, no configuration.
func TestDesignQuotesTheBenchmark(t *testing.T) {
	section := designDecisions(readmeBytes(t, "../../docs/design.md"))
	benchmark := squashed(readmeBytes(t, filepath.Join("..", "..", "docs", "benchmark.md")))
	for _, q := range designQuoted {
		row := designRow(section, q.in)
		require.NotEmpty(t, row, "docs/design.md, §7: the decision %q names no row alone", q.in)
		assert.Contains(t, squashed(designReasonCell(row)), squashed(q.pair.readme), "docs/design.md, §7, the reason cell of %s, against docs/benchmark.md", q.in)
		assert.Contains(t, benchmark, squashed(q.pair.says), "docs/benchmark.md, which design.md §7 quotes: %s", q.pair.readme)
		assert.True(t, decimalsAreEqual(t, q.pair), "docs/design.md §7, a figure of the row it names, never rounded anew: %s", q.pair.readme)
	}
}

// designDecisions' table: the section it cuts holds the four rows design.md
// quotes, and a quotation the document keeps in an HTML comment or carries
// after the section's end is not read. Files alone: no server, no
// configuration.
func TestDesignDecisions(t *testing.T) {
	design := squashed(designDecisions(readmeBytes(t, "../../docs/design.md")))
	require.NotEmpty(t, design)
	for _, q := range designQuoted {
		assert.Contains(t, design, squashed(q.pair.readme), "docs/design.md, §7: %s", q.pair.readme)
	}
	const row = "| 2026-12-12 | the row | 60.0 % R@5 and MRR@10 0.427 under the default since 2026-12-12 |"
	tests := []struct {
		name  string
		text  string
		found bool
	}{
		{"the active row of §7 is read", "## 7. Decisions\n\n" + row + "\n\n## 8. Phases\n\n", true},
		{"a quotation in an HTML comment is not read", "## 7. Decisions\n\n<!-- " + row + " -->\n\n## 8. Phases\n\n", false},
		{"a quotation after §7 is not read", "## 7. Decisions\n\n## 8. Phases\n\n" + row + "\n", false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.found, strings.Contains(squashed(designDecisions(tt.text)), squashed(row)), tt.name)
	}
}

// designRow's table: the decision's words name the one row that carries
// them, a name no row carries names nothing, and a name two rows carry names
// nothing either. Files alone: no server, no configuration.
func TestDesignRow(t *testing.T) {
	named := "| 2026-12-04 | Word search is BM25 on the store's own index | its cell | rejected |"
	other := "| 2026-12-10 | The hybrid of the vectors and the words is the default | its cell | rejected |"
	section := designDecisions("## 7. Decisions\n\n" + named + "\n\n" + other + "\n\n## 8. Phases\n\n")
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"the row the decision names", "Word search is BM25", named},
		{"the other row by its own words", "The hybrid of the vectors and the words is", other},
		{"a name no row carries", "Word search over the normalised words", ""},
		{"a name two rows carry", "its cell", ""},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, designRow(section, tt.in), tt.name)
	}
}

// A quotation §7 carries in another row is not the row the decision names:
// the check reads the named row's own cell, so a figure moved to another row
// of the section fails the quoting test while the text stands in §7.
func TestDesignRowHoldsAQuotationToItsRow(t *testing.T) {
	named := "| 2026-12-04 | Word search is BM25 on the store's own index | 58.6 % and 0.410 under an earlier rule, an identifier whole | rejected |"
	other := "| 2026-12-10 | The hybrid of the vectors and the words is the default | 60.0 % R@5 and MRR@10 0.427 under the default | rejected |"
	section := designDecisions("## 7. Decisions\n\n" + named + "\n\n" + other + "\n\n## 8. Phases\n\n")
	row := squashed(designRow(section, "Word search is BM25"))
	require.NotEmpty(t, row)
	assert.Contains(t, row, squashed("58.6 % and 0.410 under an earlier rule, an identifier whole"))
	assert.NotContains(t, row, squashed("60.0 % R@5 and MRR@10 0.427 under the default"))
}

// A quotation the named row carries in another cell is not its reason cell's:
// the check reads the reason cell alone, so a figure moved to the row's
// rejected cell fails the quoting test while the text stands in the row.
func TestDesignRowHoldsAQuotationToItsReasonCell(t *testing.T) {
	named := "| 2026-12-04 | Word search is BM25 on the store's own index | its reason | 58.6 % and 0.410 under an earlier rule, an identifier whole |"
	section := designDecisions("## 7. Decisions\n\n" + named + "\n\n## 8. Phases\n\n")
	row := designRow(section, "Word search is BM25")
	require.NotEmpty(t, row)
	assert.NotContains(t, squashed(designReasonCell(row)), squashed("58.6 % and 0.410 under an earlier rule, an identifier whole"))
}

// decimalsAreEqual's table: the four rows design.md quotes agree figure for
// figure, and a benchmark figure carried to another decimal is not the cell's
// — 60.0 is not 60.04.
func TestDecimalsAreEqual(t *testing.T) {
	tests := []struct {
		name string
		q    quotedPair
		want bool
	}{
		{"the default's row", designQuoted[0].pair, true},
		{"an earlier rule, an identifier whole", designQuoted[1].pair, true},
		{"the search over the text", designQuoted[2].pair, true},
		{"the hybrid's row", designQuoted[3].pair, true},
		{"60.0 is not 60.04", quotedPair{
			readme: "60.0 % R@5 and MRR@10 0.427",
			says:   "| the word search, the default | 30.0 % | 52.9 % | 60.04 % | 64.3 % | 0.427 |",
		}, false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, decimalsAreEqual(t, tt.q), tt.name)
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
		case unicode.IsSpace(r), r == '*', r == ' ':
			return -1
		}
		return r
	}, s)
}

// designDecisions cuts §7 out of design.md: from the heading "## 7. Decisions"
// to the next line that begins a section, with every HTML comment taken out —
// the test reads the active rows of the section, never a quotation the
// document keeps as a comment or carries in a section after.
func designDecisions(text string) string {
	const section = "## 7. Decisions"
	start := strings.Index(text, section)
	if start < 0 {
		return ""
	}
	seven := text[start:]
	if end := strings.Index(seven[len(section):], "\n## "); end >= 0 {
		seven = seven[:len(section)+end]
	}
	var kept strings.Builder
	for {
		open := strings.Index(seven, "<!--")
		if open < 0 {
			kept.WriteString(seven)
			return kept.String()
		}
		kept.WriteString(seven[:open])
		shut := strings.Index(seven[open:], "-->")
		if shut < 0 {
			return kept.String()
		}
		seven = seven[open+shut+len("-->"):]
	}
}

// designRow is the row of §7 that a decision names: the one line of the
// section that carries the decision's words as a row of its own. Empty when
// no line carries them, or when more than one does — a name two rows hold
// names no row.
func designRow(section, in string) string {
	var row string
	for line := range strings.SplitSeq(section, "\n") {
		if !strings.Contains(line, in) {
			continue
		}
		if row != "" {
			return ""
		}
		row = line
	}
	return row
}

// designReasonCell is the reason cell of one row of §7: the third cell of the
// table line, the one a row's reasons are written in. Empty on a line that is
// not a row of the section's four cells.
func designReasonCell(row string) string {
	cells := strings.Split(row, "|")
	if len(cells) < 5 {
		return ""
	}
	return cells[3]
}

// A question set whose examples name their passage: `capsa eval run` judges every hit at run time —
// the report carries the figures by passage with their count, beside the figures by file — and the raw
// file carries a flag a hit, never a text of the fixture.
func TestEvalRunJudgesAPassage(t *testing.T) {
	clearSettings(t)
	scratch(t)
	fixture, err := filepath.Abs("../../internal/eval/testdata/passage/headings")
	require.NoError(t, err)
	out, raw := filepath.Join(t.TempDir(), "out"), filepath.Join(t.TempDir(), "answers.json")
	code, printed := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, filepath.Join(fixture, "bundle"), "--slug", "passage-headings",
		flagQuestions, filepath.Join(fixture, "questions.json"), flagMode, modeFTS, "--out", out, "--raw", raw)
	require.Equal(t, 0, code, printed.stderr)
	doc := mustJSON(t, printed)
	passage, ok := doc["passage"].(map[string]any)
	require.True(t, ok, "the figures by passage")
	assert.EqualValues(t, 2, passage["judged"])
	assert.Contains(t, passage, "R@5")
	assert.Len(t, passage["rank"], 2)
	answers, err := os.ReadFile(raw)
	require.NoError(t, err)
	assert.Contains(t, string(answers), `"passage": [`, "a flag a hit")
	// The fixture's sentences reach neither the report nor the raw file.
	for _, text := range []string{"The desk closes by Friday", "Bring a photo ID", "Refunds reach the card", "when do I get my refund"} {
		assert.NotContains(t, printed.stdout, text)
		assert.NotContains(t, string(answers), text)
	}
}

// The two arms of the words ride `--mode fts` in one process, each apart: the dual index is made by the run after
// its import and the word leg's feedback asks the leg twice — a document an arm, over the smoke corpus. The corpus
// stands in a database of its own (the setting's default), and each arm answers its gold document from there: the
// arms read the databases their search asks, never the home alone, where no chunk of the corpus is.
func TestEvalRunUnderTheArmsOfTheWords(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	code, printed := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, smoke, flagQuestions, evalQuestions(t), flagMode, modeFTS,
		"--arm", "dual-token,prf-words")
	require.Equal(t, 0, code, printed.stderr)
	var docs []map[string]any
	require.NoError(t, json.Unmarshal([]byte(printed.stdout), &docs), printed.stdout)
	require.Len(t, docs, 2)
	for i, name := range []string{"dual-token", "prf-words"} {
		arm, ok := docs[i]["arm"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, name, arm["fusion"], "a document an arm, in the order asked")
		assert.Equal(t, modeFTS, arm["mode"])
		// The positive question's gold document is among the arm's answer, from the corpus's own database: R@5 is
		// a hundred times the share of the answerable questions found within five hits.
		assert.EqualValues(t, 1, docs[i]["answerable"], name)
		metrics, ok := docs[i]["metrics"].(map[string]any)
		require.True(t, ok, name)
		assert.Equal(t, 100.0, metrics["R@5"], "%s: the gold document retrieved", name)
	}
}

// The pseudo-relevance feedback finds a document the first pass alone cannot, through the command. The fixture's index
// counts thirty six chunks, so a term three of them hold stands in the frequency band (`eval.PRFBandLow`..`PRFBandHigh`,
// a term's share of the indexed chunks): the question's words reach two documents on its subject and neither is the gold
// one, which shares a term with them and not one word with the question — the first pass cannot rank it, and `--mode fts`
// alone leaves it out of the five hits; the term joins the query, and `--arm prf-words` retrieves it.
func TestEvalRunFindsThroughTheGrownQuery(t *testing.T) {
	clearSettings(t)
	scratch(t)
	fixture, err := filepath.Abs("../../internal/eval/testdata/prf/band")
	require.NoError(t, err)
	run := func(arms ...string) map[string]any {
		code, printed := runArgs(t, append([]string{cmdEval, cmdEvalRun, flagCorpus, filepath.Join(fixture, "bundle"), flagQuestions,
			filepath.Join(fixture, "questions.json"), flagMode, modeFTS, "--slug", "prf-band"}, arms...)...)
		require.Equal(t, 0, code, printed.stderr)
		doc := mustJSON(t, printed)
		assert.EqualValues(t, 1, doc["answerable"], "the question with a gold document")
		return doc
	}
	r5 := func(doc map[string]any) any {
		metrics, ok := doc["metrics"].(map[string]any)
		require.True(t, ok)
		return metrics["R@5"]
	}
	assert.Equal(t, 0.0, r5(run()), "the first pass alone: the gold document is not among the five hits")
	grown := run("--arm", "prf-words")
	arm, ok := grown["arm"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "prf-words", arm["fusion"])
	assert.Equal(t, 100.0, r5(grown), "the term the first pass's documents hold joins the query: the gold document is retrieved")
}

// The arm of the acronyms rides `--mode fts` through the command. The import reads the pair `Cargo Manifest (CM)` out of
// the corpus into the table of the acronyms, and the arm asks a question again with its acronym grown by the table: the
// gold document, named by the long form alone, shares no word with the question and the first pass does not return it; an
// acronym the table does not know (`ZQ`) leaves its question as it came. The corpus stands in a database of its own (the
// setting's default), and the arm reads the table there — the databases its search asks, never the home alone.
func TestEvalRunUnderTheArmOfTheAcronyms(t *testing.T) {
	clearSettings(t)
	scratch(t)
	fixture, err := filepath.Abs("../../internal/eval/testdata/acronyms")
	require.NoError(t, err)
	run := func(arms ...string) map[string]any {
		code, printed := runArgs(t, append([]string{cmdEval, cmdEvalRun, flagCorpus, filepath.Join(fixture, "bundle"), flagQuestions,
			filepath.Join(fixture, "questions.json"), flagMode, modeFTS, "--slug", "acronyms"}, arms...)...)
		require.Equal(t, 0, code, printed.stderr)
		doc := mustJSON(t, printed)
		assert.EqualValues(t, 2, doc["answerable"], "the two questions with a gold document")
		return doc
	}
	r5 := func(doc map[string]any) any {
		metrics, ok := doc["metrics"].(map[string]any)
		require.True(t, ok)
		return metrics["R@5"]
	}
	assert.Equal(t, 50.0, r5(run()), "the first pass alone: the gold document named by the long form alone is not among the hits")
	grown := run("--arm", "acronyms")
	arm, ok := grown["arm"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "acronyms", arm["fusion"])
	assert.Equal(t, modeFTS, arm["mode"])
	assert.Equal(t, map[string]any{"fts": float64(1), "fts+acronyms": float64(1)}, arm["modes"],
		"the known acronym grows its question; the unknown one is answered as it came")
	assert.Equal(t, 100.0, r5(grown), "the long form's words join the query: the gold document is retrieved")
}

// Two databases' tables are made one a form at a time: a first form both know is kept once, and a second form one of
// them alone knows is kept — never dropped with the list it came in.
func TestLongFormsOfTwoStoresAreMergedAFormAtATime(t *testing.T) {
	one := map[string][]string{"mcp": {"Model Context Protocol"}}
	mergeLongForms(one, map[string][]string{"mcp": {"Model Context Protocol", "Multi Chip Package"}, "who": {"World Health Organization"}})
	assert.Equal(t, map[string][]string{"mcp": {"Model Context Protocol", "Multi Chip Package"}, "who": {"World Health Organization"}}, one)
}

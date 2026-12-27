package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/internal/teststore"
)

const (
	slugEvaltest      = "evaltest"
	nameTest          = "test"
	goldLighthouse    = "evaltest/lighthouse.md"
	conceptLighthouse = "lighthouse"
	conceptOars       = "oars"
	conceptLedger     = "ledger"
	secretValue       = "set"
)

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

// filesOfTheCorpus are three made-up concepts: their paths and their files.
var filesOfTheCorpus = map[string]string{
	conceptLighthouse: "---\ntype: Note\n---\n# The lighthouse\n\nThe lighthouse keeps its oars under the stair.\n",
	conceptOars:       "---\ntype: Note\n---\n# The oars\n\nEvery oar is numbered, and the longest one is ash.\n",
	conceptLedger:     "---\ntype: Note\n---\n# The ledger\n\nThe ledger of the harbour lists the ferries and their bells.\n",
}

// set is a made-up question set over the corpus: two answerable questions and
// a negative. Its texts are distinctive enough that a document found carrying
// one of them is caught.
var set = []Question{
	{ID: "q1", Question: "WHERE DOES THE LIGHTHOUSE KEEP ITS OARS", Category: categoryExact, Gold: []string{goldLighthouse}},
	{ID: "q2", Question: "which oar is the longest one", Category: categoryMorph, Gold: []string{"evaltest/oars.md"}},
	{ID: "n1", Question: "a question about a subject the corpus never mentions", Category: categoryNegative},
}

// corpusDir writes the files to a directory of the test's own.
func corpusDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for path, body := range filesOfTheCorpus {
		require.NoError(t, os.WriteFile(filepath.Join(dir, path+".md"), []byte(body), 0o600))
	}
	return dir
}

// serviceOf is a service over the harness's server, with the fake embedder
// or with no provider at all — the word search's service.
func serviceOf(t *testing.T, withVectors bool) *service.Service {
	t.Helper()
	var provider embed.Provider
	if withVectors {
		provider = embedtest.NewFake(store.VectorDim)
	}
	return service.New(teststore.Store(t), provider, slog.New(slog.DiscardHandler), service.Config{})
}

// stored seeds the bundle through the service, as an agent's writes would.
func stored(t *testing.T, svc *service.Service) {
	t.Helper()
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for path, body := range filesOfTheCorpus {
		_, _, err := svc.PutConcept(t.Context(), writer, slugEvaltest, path, body)
		require.NoError(t, err)
	}
}

// mcpSearch asks `memory_search` over the MCP handler, on a real server, the
// way a client does: the paths of the answer, in its order, in the mode named
// — absent, the handler answers its default, the hybrid.
func mcpSearch(t *testing.T, url, token, query, mode string) []string {
	t.Helper()
	arguments := map[string]any{"query": query, "limit": DefaultLimit}
	if mode != "" {
		arguments["mode"] = mode
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": "memory_search", "arguments": arguments,
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": nameTest, "version": "0"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}})
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "memory_search")
	req.Header.Set("Authorization", "Bearer "+token)
	// The client carries a Timeout: a handler that never answers fails the test inside the minute, by
	// name, where the suite's timeout would end the binary naming no test.
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	text := string(raw)
	if strings.HasPrefix(text, "event:") || strings.HasPrefix(text, "data:") {
		lines := []string{}
		for l := range strings.SplitSeq(text, "\n") {
			if strings.HasPrefix(l, "data:") {
				lines = append(lines, strings.TrimSpace(l[5:]))
			}
		}
		require.NotEmpty(t, lines)
		text = lines[len(lines)-1]
	}
	var env struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &env))
	require.Nil(t, env.Error, "the handler's error")
	require.False(t, env.Result.IsError, "the tool's isError")
	var out struct {
		Hits []struct {
			Path string `json:"path"`
		} `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(env.Result.StructuredContent, &out))
	paths := make([]string, 0, len(out.Hits))
	for _, h := range out.Hits {
		paths = append(paths, h.Path)
	}
	return paths
}

// The run asks what `memory_search` answers: for every question the command's
// order is the handler's, through the service with the fake embedder and
// through the one with no provider — the two ways a run searches.
func TestRunAsksWhatMemorySearchAnswers(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		vectors bool
	}{{ModeVector, true}, {ModeFTS, false}} {
		t.Run(tc.mode, func(t *testing.T) {
			svc := serviceOf(t, tc.vectors)
			stored(t, svc)
			plain, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
			require.NoError(t, err)
			srv := httptest.NewServer(mcp.New(svc, &mcp.Options{Version: nameTest, Logger: slog.New(slog.DiscardHandler)}).Handler())
			t.Cleanup(srv.Close)
			want := map[string][]string{}
			for _, q := range set {
				want[q.ID] = mcpSearch(t, srv.URL+"/mcp", plain, q.Question, serviceMode(tc.mode))
			}
			rep, err := Run(t.Context(), svc, &Options{Corpus: corpusDir(t), Questions: set, Slug: slugEvaltest, Mode: tc.mode, NoImport: true})
			require.NoError(t, err)
			require.Len(t, rep.raw, len(set))
			for id, paths := range want {
				assert.Equal(t, paths, rep.raw[id].Paths, "question %s", id)
			}
			assert.Equal(t, map[string]int{tc.mode: 3}, rep.Arm.Modes)
			assert.Equal(t, DefaultLimit, rep.Arm.Limit)
			assert.Equal(t, int64(3), rep.Corpus.Concepts)
			assert.Equal(t, 3, rep.Corpus.Files)
			assert.Equal(t, 2, rep.Answerable)
			assert.Equal(t, 1, rep.Negative)
			assert.Equal(t, 3, rep.SearchN)
		})
	}
}

// A run imports the corpus under its slug — the plain files become concepts
// — and `--no-import` then reads it; a slug that is not stored is refused.
func TestRunImportsTheCorpusThenReadsIt(t *testing.T) {
	svc := serviceOf(t, false)
	dir := corpusDir(t)
	rep, err := Run(t.Context(), svc, &Options{Corpus: dir, Questions: set, Slug: slugEvaltest, Mode: ModeFTS, Wrap: true, Actor: nameTest})
	require.NoError(t, err)
	assert.True(t, rep.Import.Ran)
	assert.Equal(t, 3, rep.Import.Concepts)
	assert.Equal(t, 3, rep.Import.Created)
	assert.Equal(t, int64(3), rep.Corpus.Concepts)
	assert.Equal(t, Schema, rep.Schema)
	assert.Equal(t, ModeFTS, rep.Arm.Mode)

	again, err := Run(t.Context(), svc, &Options{Corpus: dir, Questions: set, Slug: slugEvaltest, Mode: ModeFTS, NoImport: true})
	require.NoError(t, err)
	assert.False(t, again.Import.Ran)
	assert.Equal(t, 0, again.Import.Created, "nothing was imported: no count")

	_, err = Run(t.Context(), svc, &Options{Corpus: dir, Questions: set, Slug: "nope", Mode: ModeFTS, NoImport: true})
	require.ErrorIs(t, err, ErrNoBundle)

	// The indexing step runs after the import, and its counts are the import's.
	steps := 0
	rep, err = Run(t.Context(), svc, &Options{Corpus: dir, Questions: set, Slug: slugEvaltest, Mode: ModeFTS,
		IndexStep: func(_ context.Context) (IndexStep, error) { steps++; return IndexStep{Embedded: 7, Failed: 2}, nil }})
	require.NoError(t, err)
	assert.Equal(t, 1, steps)
	assert.Equal(t, 7, rep.Import.Embedded)
	assert.Equal(t, 2, rep.Import.Failed)
	assert.True(t, rep.Import.Ran)
	assert.GreaterOrEqual(t, rep.Import.WallSeconds, 0.0)
}

// An ftsRecorder is the harness's store with the word search's filter kept:
// the bundles each search was limited to, as the service asked it.
type ftsRecorder struct {
	store.Store
	bundles [][]string
}

func (r *ftsRecorder) SearchFTS(ctx context.Context, text string, f *store.Filter, limit int) ([]store.Hit, error) {
	r.bundles = append(r.bundles, f.BundleIDs)
	return r.Store.SearchFTS(ctx, text, f, limit)
}

// A run asks as the process itself does — every bundle — and, with Restrict,
// as a token made for the bundle alone: the word search is asked with that
// bundle's restriction, as it is over `/mcp` to such a token.
func TestRunRestrictsItsSearchToTheBundle(t *testing.T) {
	rec := &ftsRecorder{Store: teststore.Store(t)}
	svc := service.New(rec, nil, slog.New(slog.DiscardHandler), service.Config{})
	dir := corpusDir(t)
	// The same files under another slug, beside the corpus: the same words.
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for path, body := range filesOfTheCorpus {
		_, _, err := svc.PutConcept(t.Context(), writer, "foreign", path, body)
		require.NoError(t, err)
	}
	every, err := Run(t.Context(), svc, &Options{Corpus: dir, Questions: set, Slug: slugEvaltest, Mode: ModeFTS, Wrap: true, Actor: nameTest})
	require.NoError(t, err)
	assert.False(t, every.Arm.Restricted)
	for _, bundles := range rec.bundles {
		assert.Empty(t, bundles, "the process asks over every bundle")
	}
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	i := slices.IndexFunc(bundles, func(b service.BundleInfo) bool { return b.Slug == slugEvaltest })
	require.GreaterOrEqual(t, i, 0)

	rec.bundles = nil
	own, err := Run(t.Context(), svc, &Options{Corpus: dir, Questions: set, Slug: slugEvaltest, Mode: ModeFTS, NoImport: true, Restrict: true, Actor: nameTest})
	require.NoError(t, err)
	assert.True(t, own.Arm.Restricted)
	for id, r := range own.Rank {
		require.Positive(t, r)
		assert.GreaterOrEqual(t, every.Rank[id], r, "the foreign copies can take earlier places")
		assert.Empty(t, own.raw[id].OtherBundles)
		assert.NotEmpty(t, every.raw[id].OtherBundles)
	}
	require.NotEmpty(t, rec.bundles)
	for _, limited := range rec.bundles {
		assert.Equal(t, []string{bundles[i].ID}, limited, "the bundle's id is the search's restriction")
	}
}

// A search that fails ends the run, and the error names the question by its
// number — an empty question is refused by the service.
func TestRunStopsAtAFailingSearch(t *testing.T) {
	svc := serviceOf(t, false)
	stored(t, svc)
	_, err := Run(t.Context(), svc, &Options{Corpus: corpusDir(t), Slug: slugEvaltest, Mode: ModeFTS, NoImport: true,
		Questions: append([]Question{{ID: "q0", Question: "   ", Gold: []string{goldLighthouse}}}, set...)})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "question 1 of 4")
}

// countingReranker keeps the search's order and counts its calls. One that is
// down fails on every call; one that is uneven fails every second call, so an
// answer that fell back comes after one in the reranker's order.
type countingReranker struct {
	calls  int
	down   bool
	uneven bool
}

func (r *countingReranker) Name() string { return "counting-reranker" }

func (r *countingReranker) Rerank(_ context.Context, _ string, texts []string) ([]rerank.Score, error) {
	r.calls++
	if r.down || (r.uneven && r.calls%2 == 0) {
		return nil, errors.New("the reranker is down")
	}
	out := make([]rerank.Score, 0, len(texts))
	for i := range texts {
		out = append(out, rerank.Score{Index: i, Value: float32(len(texts) - i)})
	}
	return out, nil
}

// answerable is the question set's two questions whose answer is in the corpus.
var answerable = []Question{set[0], set[1]}

// reranked is a service over the harness's server, with the fake embedder and a
// reranker behind the two switches of the modes.
func reranked(t *testing.T, rr rerank.Provider, words, vector bool) *service.Service {
	t.Helper()
	return service.New(teststore.Store(t), embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler),
		service.Config{Reranker: rr, RerankWords: words, RerankVector: vector})
}

// A run that names a reranker asks for it on every question of its arm, whatever
// the switch of the mode says; the same run with no reranker named asks the service
// as configured. The arm names a reranker only when an answer came in its order.
func TestRunNamesARerankerOnlyWhenItOrderedAnAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, reranker, mode string
		calls                int
	}{{"named", "counting-reranker", ModeVector + "+rerank", len(answerable)}, {"as configured", "", ModeVector, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			rr := &countingReranker{}
			svc := reranked(t, rr, true, false)
			stored(t, svc)
			rep, err := Run(t.Context(), svc, &Options{Corpus: corpusDir(t), Questions: answerable, Slug: slugEvaltest, Mode: ModeVector, NoImport: true, Reranker: tc.reranker})
			require.NoError(t, err)
			assert.Equal(t, tc.calls, rr.calls)
			assert.Equal(t, map[string]int{tc.mode: len(answerable)}, rep.Arm.Modes)
			raw, err := json.Marshal(rep)
			require.NoError(t, err)
			if tc.reranker == "" {
				assert.NotContains(t, string(raw), `"reranker"`, "no answer came in a reranker's order")
				return
			}
			assert.Contains(t, string(raw), `"reranker":"counting-reranker"`)
		})
	}
}

// A run that named a reranker and had no answer in its order is refused: the
// error names the model and the modes' counts, never a question. A run where
// some answers fell back passes, and the modes show the mix.
func TestRunIsRefusedWhenItsRerankerOrderedNothing(t *testing.T) {
	down := &countingReranker{down: true}
	svc := reranked(t, down, true, true)
	stored(t, svc)
	opts := &Options{Corpus: corpusDir(t), Questions: answerable, Slug: slugEvaltest, Mode: ModeVector, NoImport: true, Reranker: down.Name()}
	_, err := Run(t.Context(), svc, opts)
	require.ErrorIs(t, err, ErrRerankerOrderedNothing)
	assert.EqualError(t, err, "capsa eval: the reranker ordered no answer: counting-reranker; modes: vector 2")
	assert.Equal(t, len(answerable), down.calls, "asked on every question")

	uneven := &countingReranker{uneven: true}
	svc = reranked(t, uneven, false, false)
	stored(t, svc)
	rep, err := Run(t.Context(), svc, opts)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{ModeVector: 1, ModeVector + "+rerank": 1}, rep.Arm.Modes)
	assert.Equal(t, uneven.Name(), rep.Arm.Reranker, "one answer in its order names it, and a later fallback keeps the name")
}

// A fusion's legs are asked without a reranker, whatever the switches say: the
// fusion ranks what the two searches returned.
func TestRunAsksAFusionsLegsWithoutTheReranker(t *testing.T) {
	rr := &countingReranker{}
	svc := reranked(t, rr, true, true)
	stored(t, svc)
	rep, err := Run(t.Context(), svc, &Options{Corpus: corpusDir(t), Questions: answerable, Slug: slugEvaltest, Mode: ModeVector, NoImport: true,
		Arm: &Fusion{Fusion: ArmRRF60}})
	require.NoError(t, err)
	assert.Zero(t, rr.calls)
	assert.Equal(t, map[string]int{FusionMode: len(answerable)}, rep.Arm.Modes)
	assert.Empty(t, rep.Arm.Reranker)
}

// The document is aggregates and ids: no question, no gold path, no answer
// path and no mode's text of a file — on a made-up set, marshalled and read
// back. The answers are written only where WriteRaw is told, 0600.
func TestReportCarriesNoPrivateMaterial(t *testing.T) {
	svc := serviceOf(t, true)
	stored(t, svc)
	rep, err := Run(t.Context(), svc, &Options{Corpus: corpusDir(t), Questions: set, Slug: slugEvaltest, Mode: ModeVector, NoImport: true,
		Version: nameTest, Commit: "0123abcd", Configuration: map[string]string{"CAPSA_EMBEDDINGS_MODEL": "made/model", "CAPSA_EMBEDDINGS_API_KEY": secretValue}})
	require.NoError(t, err)
	require.NotEmpty(t, rep.raw["q1"].Paths, "the arm has paths to keep out")
	raw, err := json.MarshalIndent(rep, "", "  ")
	require.NoError(t, err)
	doc := string(raw)
	for _, q := range set {
		assert.NotContains(t, doc, q.Question)
		for _, g := range q.Gold {
			assert.NotContains(t, doc, g)
			assert.NotContains(t, doc, strings.TrimSuffix(g, ".md"))
		}
	}
	for _, h := range rep.raw {
		for _, p := range h.Paths {
			assert.NotContains(t, doc, p+"/")
			assert.NotContains(t, doc, `"`+p+`.md`)
		}
	}
	// The arm's knobs are what was configured, and a secret as "set"; a reranker
	// is named only when an answer came in its order.
	assert.NotContains(t, doc, `"reranker"`)
	assert.Contains(t, doc, `"commit": "0123abcd"`)
	assert.Contains(t, doc, `"CAPSA_EMBEDDINGS_MODEL": "made/model"`)
	assert.Contains(t, doc, `"CAPSA_EMBEDDINGS_API_KEY": "set"`)
	assert.Contains(t, doc, `"schema": 1`)

	out := t.TempDir()
	path, err := Write(out, rep)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(out, rep.At.Format("20060102T150405Z")+"-vector.json"), path)
	written, err := os.ReadFile(path)
	require.NoError(t, err)
	last, err := os.ReadFile(filepath.Join(out, LastFile))
	require.NoError(t, err)
	assert.Equal(t, string(written), string(last), "last.json is the run's document")
	var back Report
	require.NoError(t, json.Unmarshal(last, &back))
	assert.Equal(t, rep.Rank, back.Rank)
	assert.Equal(t, rep.Metrics, back.Metrics)
	assert.Nil(t, back.raw, "the answers are not in the document")

	rawPath := filepath.Join(out, "answers.json")
	require.NoError(t, os.WriteFile(rawPath, []byte("old"), 0o644))
	require.NoError(t, WriteRaw(rawPath, rep))
	info, err := os.Stat(rawPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "whatever the file was")
	arm, err := LoadArm(rawPath)
	require.NoError(t, err)
	assert.Equal(t, rep.raw, arm, "the runner's shape, read back")
}

// The nearest rank: of the sorted samples, the first at or past the share.
func TestPercentileIsTheNearestRank(t *testing.T) {
	samples := []float64{50, 10, 40, 20, 30}
	assert.InDelta(t, 30.0, percentile(samples, 50), 1e-9, "the third of five")
	assert.InDelta(t, 50.0, percentile(samples, 95), 1e-9, "the fifth of five")
	assert.InDelta(t, 10.0, percentile(samples, 1), 1e-9, "the first")
	assert.InDelta(t, 50.0, percentile(samples[:1], 95), 1e-9, "the one there is")
	assert.InDelta(t, 0.0, percentile(nil, 50), 1e-9)
	assert.Equal(t, []float64{50, 10, 40, 20, 30}, samples, "the samples are not sorted in place")
}

func TestSlugOfADirectory(t *testing.T) {
	assert.Equal(t, "eval-my-corpus-v2", Slug("/somewhere/My Corpus.v2"))
	assert.Equal(t, "eval-agentops-okf", Slug("/tmp/x/agentops-okf"))
	assert.Equal(t, "eval-", Slug("/x/ЁЖ"))
	assert.Len(t, Slug("/x/"+strings.Repeat("d", 200)), 100)
	assert.Equal(t, "eval-a", Slug("/x/— A —"), "a run of what a slug cannot hold is one dash")
}

// A wall is written as it is measured, in milliseconds to one decimal; the
// import's in seconds to one decimal.
func TestWallsAreFiguresOfOneDecimal(t *testing.T) {
	svc := serviceOf(t, false)
	stored(t, svc)
	rep, err := Run(t.Context(), svc, &Options{Corpus: corpusDir(t), Questions: set, Slug: slugEvaltest, Mode: ModeFTS, NoImport: true,
		IndexStep: func(context.Context) (IndexStep, error) { time.Sleep(2 * time.Millisecond); return IndexStep{}, nil }})
	require.NoError(t, err)
	assert.InDelta(t, round1(rep.SearchP50Ms), rep.SearchP50Ms, 1e-9)
	assert.InDelta(t, round1(rep.SearchP95Ms), rep.SearchP95Ms, 1e-9)
	assert.GreaterOrEqual(t, rep.Import.WallSeconds, 0.0)
}

// A question that is not there is a refusal by its shape, never by its text.
func TestErrorsNameNoQuestion(t *testing.T) {
	svc := serviceOf(t, false)
	_, err := Run(t.Context(), svc, &Options{Corpus: filepath.Join(t.TempDir(), "no-such-dir"), Slug: slugEvaltest, Mode: ModeFTS, Questions: set})
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrNoBundle)
	assert.NotContains(t, err.Error(), set[0].Question)
}

// A run over the reviewed set asks each case in the mode it was kept in, judges it by its file and
// writes its result on the case; a case whose section left its file is target missing and is not
// asked; a case solved at the run before and not at this one is listed as regressed. The run asks
// one hit a question, so a file that stands second is not solved. The questions are invented for
// this test.
func TestRunOverTheReviewedSetWritesEachCaseResult(t *testing.T) {
	st := teststore.Store(t)
	svc := service.New(st, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	stored(t, svc)
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	admin := &store.Token{ID: "tok-admin", Name: "admin", Scopes: []string{store.ScopeAdmin}}
	keep := func(query, mode, path, section string) service.EvalCaseView {
		t.Helper()
		require.NoError(t, st.QueryLog(t.Context(), "tok-reader", "memory_search", query, bundles[0].ID, mode, time.Millisecond, 0, nil, nil, nil))
		entries, err := svc.RecentQueries(t.Context(), 10)
		require.NoError(t, err)
		for i := range entries {
			if entries[i].Query == query {
				view, _, err := svc.KeepEvalCase(t.Context(), admin, "admin:ada", entries[i].ID, path, section)
				require.NoError(t, err)
				return *view
			}
		}
		t.Fatalf("the search is not logged")
		return service.EvalCaseView{}
	}
	bells := "---\ntype: Note\n---\n# The harbour\n\nFerries and bells.\n\n## Bells\n\nThe bell rings at noon.\n"
	_, _, err = svc.PutConcept(t.Context(), &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead, store.ScopeWrite}}, slugEvaltest, "harbour", bells)
	require.NoError(t, err)
	solved := keep("WHERE DOES THE LIGHTHOUSE KEEP ITS OARS", ModeFTS, "lighthouse", "")
	lost := keep("which oar is the longest one", ModeFTS, "ledger", "")
	byVector := keep("which oar is the longest one", ModeVector, "oars", "")
	gone := keep("a question about the bells", ModeFTS, "harbour", "Bells")
	// The section is renamed in its file: the case's target is gone from the base.
	_, _, err = svc.PutConcept(t.Context(), &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead, store.ScopeWrite}}, slugEvaltest, "harbour", strings.Replace(bells, "## Bells", "## Whistles", 1))
	require.NoError(t, err)
	// The run before solved the case this one does not: by the words the lighthouse stands first.
	_, err = st.SetEvalCaseResults(t.Context(), bundles[0].ID, []store.EvalCaseResultWrite{{ID: lost.ID, Result: store.EvalCaseSolved}}, time.Now().UTC())
	require.NoError(t, err)

	opts := &Options{Cases: slugEvaltest, Slug: slugEvaltest, NoImport: true, Actor: nameTest, Limit: 1}
	rep, err := Run(t.Context(), svc, opts)
	require.NoError(t, err)
	require.NotNil(t, rep.Cases, "the cases block")
	assert.Equal(t, slugEvaltest, rep.Cases.Bundle)
	assert.Equal(t, 4, rep.Cases.Cases)
	assert.Equal(t, 1, rep.Cases.TargetMissing)
	assert.Equal(t, 2, rep.Cases.Solved)
	assert.Equal(t, 1, rep.Cases.NotSolved)
	assert.Equal(t, []int64{lost.ID}, rep.Cases.Regressed, "solved before, not now")
	assert.Equal(t, 3, rep.SearchN, "the case whose target is gone is not asked")
	assert.Equal(t, map[string]int{ModeFTS: 2, ModeVector: 1}, rep.Arm.Modes, "each in the mode it was kept in")
	assert.Equal(t, 1, rep.Rank[strconv.FormatInt(byVector.ID, 10)], "the vector case is asked of the vectors")
	assert.Equal(t, 1, rep.Rank[strconv.FormatInt(solved.ID, 10)])
	assert.NotContains(t, rep.Rank, strconv.FormatInt(gone.ID, 10))

	cases, err := svc.EvalCases(t.Context(), admin, slugEvaltest)
	require.NoError(t, err)
	byID := map[int64]service.EvalCaseView{}
	for _, c := range cases {
		byID[c.ID] = c
	}
	assert.Equal(t, store.EvalCaseSolved, byID[solved.ID].Result)
	assert.Equal(t, store.EvalCaseNotSolved, byID[lost.ID].Result)
	assert.True(t, byID[lost.ID].Regressed)
	assert.Equal(t, store.EvalCaseTargetMissing, byID[gone.ID].Result)
	assert.False(t, byID[gone.ID].Regressed, "a target gone is no regression")
	assert.Equal(t, store.EvalCaseSolved, byID[byVector.ID].Result)
	assert.NotNil(t, byID[byVector.ID].ResultAt)

	// The document carries ids and counts alone: no question and no path.
	doc, err := json.Marshal(rep)
	require.NoError(t, err)
	for _, text := range []string{"LIGHTHOUSE", "longest one", "bells", "lighthouse", "ledger", "harbour"} {
		assert.NotContains(t, string(doc), text)
	}
	// A case regressed once is not regressed again by the run after it.
	again, err := Run(t.Context(), svc, &Options{Cases: slugEvaltest, Slug: slugEvaltest, NoImport: true, Actor: nameTest, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []int64{}, again.Cases.Regressed)
}

// loggedCase keeps a case from a logged search of the base: the search is written to the log, and the
// case is kept from its entry.
func loggedCase(t *testing.T, st store.Store, svc *service.Service, admin *store.Token, bundleID, query, mode, path, section string) service.EvalCaseView {
	t.Helper()
	require.NoError(t, st.QueryLog(t.Context(), "tok-reader", "memory_search", query, bundleID, mode, time.Millisecond, 0, nil, nil, nil))
	entries, err := svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	for i := range entries {
		if entries[i].Query == query {
			view, _, err := svc.KeepEvalCase(t.Context(), admin, "admin:ada", entries[i].ID, path, section)
			require.NoError(t, err)
			return *view
		}
	}
	t.Fatalf("the search is not logged")
	return service.EvalCaseView{}
}

// casesOf is the base's reviewed set by the id of a case.
func casesOf(t *testing.T, svc *service.Service, admin *store.Token) map[int64]service.EvalCaseView {
	t.Helper()
	cases, err := svc.EvalCases(t.Context(), admin, slugEvaltest)
	require.NoError(t, err)
	byID := map[int64]service.EvalCaseView{}
	for i := range cases {
		byID[cases[i].ID] = cases[i]
	}
	return byID
}

// A split that names no case fails the run before any result is written, so the comparison the next
// run makes is the one the run before left. A base whose every case lost its target is refused
// nothing: nothing is asked, each case is written target missing and the run answers the counts.
// The questions are invented for this test.
func TestRunOverTheReviewedSetWritesNoResultOfAFailedSplitAndEveryTargetMissing(t *testing.T) {
	st := teststore.Store(t)
	svc := service.New(st, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	stored(t, svc)
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	admin := &store.Token{ID: "tok-admin", Name: "admin", Scopes: []string{store.ScopeAdmin}}
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	bells := "---\ntype: Note\n---\n# The harbour\n\n\n## Bells\n\nThe bell rings at noon.\n\n## Whistles\n\nThe whistle sounds at dawn.\n"
	put := func(body string) {
		t.Helper()
		_, _, err := svc.PutConcept(t.Context(), writer, slugEvaltest, "harbour", body)
		require.NoError(t, err)
	}
	put(bells)
	still := loggedCase(t, st, svc, admin, bundles[0].ID, "a question about the bells", ModeFTS, "harbour", "Bells")
	gone := loggedCase(t, st, svc, admin, bundles[0].ID, "a question about the whistles", ModeFTS, "harbour", "Whistles")
	// The second section is renamed in its file: its case's target is gone from the base.
	put(strings.Replace(bells, "## Whistles", "## Horns", 1))

	_, err = Run(t.Context(), svc, &Options{Cases: slugEvaltest, Slug: slugEvaltest, NoImport: true, Actor: nameTest, Limit: 1,
		Split: &Split{Set: "cases", Dev: []string{"q1"}, Holdout: []string{"q2"}}})
	require.ErrorIs(t, err, ErrNotInSplit)
	byID := casesOf(t, svc, admin)
	assert.Equal(t, store.EvalCaseUnrun, byID[still.ID].Result, "a split that names no case leaves the result as it stood")
	assert.Equal(t, store.EvalCaseUnrun, byID[gone.ID].Result)

	// The first section is renamed too: no case has a target, and the run writes each of them.
	put(strings.Replace(strings.Replace(bells, "## Whistles", "## Horns", 1), "## Bells", "## Chimes", 1))
	rep, err := Run(t.Context(), svc, &Options{Cases: slugEvaltest, Slug: slugEvaltest, NoImport: true, Actor: nameTest, Limit: 1})
	require.NoError(t, err)
	require.NotNil(t, rep.Cases, "the cases block")
	assert.Equal(t, 2, rep.Cases.Cases)
	assert.Equal(t, 2, rep.Cases.TargetMissing)
	assert.Equal(t, 0, rep.Cases.Solved+rep.Cases.NotSolved)
	assert.Empty(t, rep.Cases.Regressed)
	assert.Equal(t, 0, rep.SearchN, "nothing is asked")
	byID = casesOf(t, svc, admin)
	for _, id := range []int64{still.ID, gone.ID} {
		assert.Equal(t, store.EvalCaseTargetMissing, byID[id].Result)
		require.NotNil(t, byID[id].ResultAt)
		assert.False(t, byID[id].Regressed, "a target gone is no regression")
	}
}

// A run over the reviewed set is refused beside a question file, a baseline, a fusion or a prior,
// and over a base that keeps no case — before anything is asked.
func TestRunOverTheReviewedSetIsRefusedAlone(t *testing.T) {
	svc := serviceOf(t, false)
	stored(t, svc)
	for _, tc := range []struct {
		name string
		opts *Options
		want error
	}{
		{"a question file", &Options{Cases: slugEvaltest, Slug: slugEvaltest, NoImport: true, Questions: set}, ErrCasesWithQuestions},
		{"a baseline", &Options{Cases: slugEvaltest, Slug: slugEvaltest, NoImport: true, Baseline: BaselineNone}, ErrCasesOwnArm},
		{"a prior", &Options{Cases: slugEvaltest, Slug: slugEvaltest, NoImport: true, Prior: &Prior{}}, ErrCasesOwnArm},
		{"no case", &Options{Cases: slugEvaltest, Slug: slugEvaltest, NoImport: true}, ErrNoCases},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Run(t.Context(), svc, tc.opts)
			require.ErrorIs(t, err, tc.want)
		})
	}
}

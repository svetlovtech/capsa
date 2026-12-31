package mcp

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

const toolMemoryRead = "memory_read"

// Two sections of the chunker's own size (700 to 1,400 bytes: a chunk each, neither cut), the second the
// query's own words: the fake's vector of the query is the second chunk's.
const (
	alphaText = "The alpha release goes to the canary ring first. "
	betaText  = "The beta release waits for a week of the canary's metrics. "
)

var (
	alphaSection = strings.Repeat(alphaText, 20)
	betaSection  = strings.Repeat(betaText, 20)
	betaWords    = "Beta " + betaSection
)

// readArgs asks the deploy document by its second section's words.
var readArgs = `{"bundle":"ops","paths":["notes/deploy"],"query":"` + betaWords + `"}`

// readBase seeds what memory_read answers about: a document of two sections, each a chunk, and one of a
// single section.
func readBase(t *testing.T, f *fixture) {
	t.Helper()
	f.put(t, opsBundle, "notes/deploy", "---\ntype: Note\ntitle: Deploy\n---\n# Alpha\n\n"+alphaSection+"\n\n# Beta\n\n"+betaSection+"\n")
	f.put(t, opsBundle, "notes/rollback", "---\ntype: Note\ntitle: Rollback\n---\n# Rollback\n\nA rollback reinstates the last deploy image.\n")
}

// memory_read answers, by the vectors, the chunk of the document nearest to the query: its heading, its
// text, its score, the document's title and version — and nothing the budget did not take. A section looks
// inside one heading alone, and one that is not there is the entry's error.
func TestMemoryReadAnswersTheNearestChunk(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	readBase(t, f)

	res := e.must(toolMemoryRead, readArgs)
	assert.Equal(t, "vector", res["mode"])
	assert.NotContains(t, res, "fallback_reason")
	docs := packObjects(t, res, "documents")
	require.Len(t, docs, 1)
	d := docs[0]
	assert.Equal(t, "notes/deploy", d["path"])
	assert.Equal(t, "Deploy", d["title"])
	assert.Equal(t, "Beta", d["heading"])
	assert.Contains(t, d["passage"], betaText, "the second section's chunk answers")
	assert.NotContains(t, d["passage"], alphaText)
	assert.Greater(t, d["score"], float64(0.99), "the query's vector is the chunk's own")
	assert.Equal(t, float64(1), d["version"])
	assert.Equal(t, []string{"heading", "passage", "path", "score", "title", "version"}, keysOf(d))
	for _, key := range []string{"truncated", "dropped", "dropped_paths", "query_runes"} {
		assert.NotContains(t, res, key)
	}

	// Under Alpha the first chunk answers, whatever the query.
	inSection := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/deploy"],"query":"`+betaWords+`","section":"Alpha"}`)
	docs = packObjects(t, inSection, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Alpha", docs[0]["heading"])
	assert.Contains(t, docs[0]["passage"], alphaText, "the first section's chunk answers")
	assert.NotContains(t, docs[0]["passage"], betaText)

	// A section that is not there is the entry's error: no heading, passage or score beside it.
	ghost := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/deploy","notes/rollback"],"query":"rollback","section":"Ghost"}`)
	docs = packObjects(t, ghost, "documents")
	require.Len(t, docs, 2)
	for _, d := range docs {
		assert.Equal(t, "no section of the document is: Ghost", d["error"])
		assert.Equal(t, []string{"error", "path", "title", "version"}, keysOf(d))
	}
}

// A document whose chunks have no vector the configured identity made is not ranked: its first chunk
// answers with pending, in the call's vector mode.
func TestMemoryReadAnswersPendingForADocumentNotRanked(t *testing.T) {
	repo := teststore.Store(t)
	none := service.New(repo, nil, slog.New(slog.DiscardHandler), service.Config{})
	writing := newFixtureWith(t, repo, none)
	readBase(t, writing)
	// The same tokens over a service with a provider: the documents stand as the writes left them, unembedded.
	withVectors := service.New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	f := &fixture{svc: withVectors, plain: writing.plain, wake: writing.wake}
	f.srv = New(withVectors, &Options{Version: testVersion, Wake: f.wake})

	res := f.endpoint(t, f.plain[tokenReader]).must(toolMemoryRead, readArgs)
	assert.Equal(t, "vector", res["mode"], "a provider is configured: the mode is the vectors'")
	docs := packObjects(t, res, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, true, docs[0]["pending"], "no vector of the configured identity: the first chunk answers, and says so")
	assert.Equal(t, "Alpha", docs[0]["heading"])
	assert.Contains(t, docs[0]["passage"], alphaText, "the first chunk answers")
	assert.NotContains(t, docs[0]["passage"], betaText)
	assert.Equal(t, []string{"heading", "passage", "path", "pending", "title", "version"}, keysOf(docs[0]))
}

// Without an embeddings provider the words order the document's chunks: the chunk with the query's terms
// answers, and fallback_reason says why, as a search does. A query the words of the document do not meet
// leaves the first chunk to answer, with no score.
func TestMemoryReadFallsToTheWords(t *testing.T) {
	f := newFixtureWithoutProvider(t)
	e := f.endpoint(t, f.plain[tokenReader])
	readBase(t, f)

	res := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/deploy"],"query":"beta metrics week"}`)
	assert.Equal(t, "word", res["mode"])
	assert.Equal(t, "no embedding provider configured", res["fallback_reason"])
	docs := packObjects(t, res, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Beta", docs[0]["heading"], "the words' order: the chunk with the query's terms")
	assert.Greater(t, docs[0]["score"], float64(0))

	res = e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/deploy"],"query":"kubernetes"}`)
	docs = packObjects(t, res, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Alpha", docs[0]["heading"])
	assert.Equal(t, []string{"heading", "passage", "path", "title", "version"}, keysOf(docs[0]), "no score, and pending is the vectors' word")
}

// With the breaker open — a provider that ran out of its time — the words answer without the provider
// being asked, and the reason is the breaker's.
func TestMemoryReadWithTheBreakerOpen(t *testing.T) {
	srv := newSilent(t)
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: store.VectorDim, Timeout: 200 * time.Millisecond, Attempts: 1})
	require.NoError(t, err)
	svc := service.New(teststore.Store(t), emb, slog.New(slog.DiscardHandler), service.Config{})
	f := &fixture{srv: New(svc, &Options{Version: testVersion}), svc: svc, plain: map[string]string{}}
	plain, _, err := svc.Tokens().CreateToken(t.Context(), testCompany, tokenWriter, []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	f.plain[tokenWriter] = plain
	f.put(t, "kb", "a", "---\ntype: Note\n---\n# One\n\n"+strings.Repeat("canary one ", 100)+"\n\n# Two\n\n"+strings.Repeat("canary two ", 100)+"\n")
	e := f.endpoint(t, plain)
	// The stub's vector of a query is the axis of its place in its batch: the query is nearest to the first
	// chunk, though only the second names it.
	const args = `{"bundle":"kb","paths":["a"],"query":"two"}`

	res := e.must(toolMemoryRead, args)
	assert.Equal(t, "vector", res["mode"])
	docs := packObjects(t, res, "documents")
	require.Len(t, docs, 1)
	assert.Contains(t, docs[0]["passage"], "canary one")

	// The provider runs out of its time: the words answer, and the breaker opens.
	srv.hung.Store(true)
	res = e.must(toolMemoryRead, args)
	assert.Equal(t, "word", res["mode"])
	assert.Contains(t, res["fallback_reason"], "embedding provider failed:")

	// Inside the pause the provider is not asked: the reason is the breaker's, and the answer comes at once.
	calls := srv.calls.Load()
	began := time.Now()
	res = e.must(toolMemoryRead, args)
	assert.Less(t, time.Since(began), 100*time.Millisecond, "no wait: the provider is not asked")
	assert.Equal(t, "word", res["mode"])
	assert.Contains(t, res["fallback_reason"], "embedding provider not asked: it failed")
	assert.Equal(t, calls, srv.calls.Load(), "the server is asked nothing")
	docs = packObjects(t, res, "documents")
	require.Len(t, docs, 1)
	assert.Contains(t, docs[0]["passage"], "canary two", "the words' order over the document's chunks")
}

// The passage is cut to the bytes asked — 0 asks none — and the byte budget cuts the passages first, then
// drops the documents from the end, saying what it took.
func TestMemoryReadCutsToTheBytesAndTheBudget(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	readBase(t, f)

	none := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/deploy"],"query":"beta","passage_bytes":0}`)
	docs := packObjects(t, none, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, []string{"heading", "path", "score", "title", "version"}, keysOf(docs[0]), "no passage")
	assert.Equal(t, "Beta", docs[0]["heading"], "the heading is answered without the passage")

	cut := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/deploy"],"query":"beta","passage_bytes":20}`)
	docs = packObjects(t, cut, "documents")
	require.Len(t, docs, 1)
	passage, _ := docs[0]["passage"].(string)
	assert.True(t, strings.HasPrefix(passage, "The beta release wai"), passage)
	assert.Contains(t, passage, " …(+", "a cut passage ends with the marker")
	assert.Less(t, len(passage), 60, "the bytes asked and the marker alone")
	assert.NotContains(t, cut, "truncated", "the bytes asked are not the budget's cut")

	// A server whose budget is smaller than the passages: they are cut to one number of bytes that fits,
	// and no document goes.
	long := strings.Repeat("b", 300)
	small := &Server{opts: f.srv.opts}
	small.opts.MaxResultBytes = 420
	out := readOutput{Mode: "vector", Documents: []service.ReadDocument{
		{Path: "notes/deploy", Title: "Deploy", Heading: "Beta", Passage: long, Score: 1, Version: 1},
		{Path: "notes/rollback", Title: "Rollback", Heading: "Rollback", Passage: long, Score: 1, Version: 1},
	}}
	texts := []string{long, long}
	small.fitRead(&out, texts, 800)
	assert.True(t, small.fits(&out), "the answer is within the budget")
	assert.True(t, out.Truncated)
	assert.Len(t, out.Documents, 2, "the passages were cut before a document went")
	assert.Less(t, len(out.Documents[0].Passage), 300)
	assert.Zero(t, out.Dropped)

	// Not even the cut passages fit: the documents go from the end, counted and named.
	small.opts.MaxResultBytes = 200
	out = readOutput{Mode: "vector", Documents: []service.ReadDocument{
		{Path: "notes/deploy", Title: "Deploy", Heading: "Beta", Passage: long, Score: 1, Version: 1},
		{Path: "notes/rollback", Title: "Rollback", Heading: "Rollback", Passage: long, Score: 1, Version: 1},
	}}
	small.fitRead(&out, texts, 800)
	assert.True(t, small.fits(&out), "the answer is within the budget")
	assert.Len(t, out.Documents, 1)
	assert.Equal(t, "notes/deploy", out.Documents[0].Path, "the first asked stays")
	assert.Equal(t, 1, out.Dropped)
	assert.Equal(t, []string{"notes/rollback"}, out.DroppedPaths)
}

// A wrong path in the list is that entry's error — the others are answered, in the order asked, the same
// path twice alike. A wrong bundle is the call's error, a foreign one as an unknown one, as every read
// answers them; a token without the scope is refused before anything is read.
func TestMemoryReadNamesAWrongPath(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	readBase(t, f)

	res := e.must(toolMemoryRead, `{"bundle":"ops","paths":["ghost","notes/rollback","notes/deploy","notes/deploy"],"query":"rollback"}`)
	docs := packObjects(t, res, "documents")
	require.Len(t, docs, 4, "one entry a path, as asked")
	assert.Equal(t, "ghost", docs[0]["path"])
	assert.Equal(t, "not found", docs[0]["error"])
	assert.Equal(t, []string{"error", "path"}, keysOf(docs[0]))
	assert.Equal(t, "notes/rollback", docs[1]["path"])
	assert.Equal(t, "A rollback reinstates the last deploy image.", docs[1]["passage"])
	assert.Equal(t, "notes/deploy", docs[2]["path"])
	assert.Contains(t, docs[2]["passage"], "release", "the document is answered by one of its chunks")
	assert.Equal(t, docs[2], docs[3], "the same path twice is answered twice alike")

	assert.Contains(t, e.fails(toolMemoryRead, `{"bundle":"ghost","paths":["a"],"query":"x"}`), "bundle not found: ghost")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	f.put(t, "beta", "a", "---\ntype: Note\n---\nbeta\n")
	assert.Contains(t, f.endpoint(t, restricted).fails(toolMemoryRead, `{"bundle":"beta","paths":["a"],"query":"x"}`), "bundle not found: beta")
	assert.Equal(t, "vector", f.endpoint(t, restricted).must(toolMemoryRead, readArgs)["mode"], "a bundle the token may read answers")

	// The arguments the schema could not refuse.
	assert.Contains(t, e.fails(toolMemoryRead, `{"bundle":"ops","paths":["a"],"query":"   "}`), "query")
	assert.Contains(t, e.fails(toolMemoryRead, `{"bundle":"ops","paths":["a"],"query":"x","section":"  "}`), "section")
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Contains(t, f.endpoint(t, writeOnly).fails(toolMemoryRead, readArgs), `no "read" scope`)
}

// The listing carries the tool in the house order — after memory_context, before memory_get — and its
// annotations say it is read-only.
func TestMemoryReadIsListedAfterTheContext(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	names := mustNames(t, e)
	i := slices.Index(names, toolMemoryRead)
	require.NotEqual(t, -1, i, "the tool is listed")
	assert.Equal(t, toolMemoryContext, names[i-1], "after memory_context")
	assert.Equal(t, toolMemoryGet, names[i+1], "before memory_get")
}

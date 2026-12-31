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

	// Inside the pause the provider is not asked: the reason is the breaker's, and the provider's call
	// count stands — the wall clock is nobody's to read, a slow machine being one too.
	calls := srv.calls.Load()
	res = e.must(toolMemoryRead, args)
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

// The sections are resolved from the document's own outline, not from a chunk's headings: the chunker packs
// the sections after the first under the one before them, and the section asked is its own text alone — a
// document of two short sections answers each by name, and one that is not in the body is the entry's error.
func TestMemoryReadNamesASectionTheOutlineHolds(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/small", "---\ntype: Note\ntitle: Small\n---\n# Alpha\n\nfirst alpha line\n\n# Beta\n\nbeta line here\n")

	// The precondition: both sections share one chunk, headed by the first.
	whole := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/small"],"query":"alpha"}`)
	docs := packObjects(t, whole, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Alpha", docs[0]["heading"])
	assert.Contains(t, docs[0]["passage"], "first alpha line")
	assert.Contains(t, docs[0]["passage"], "beta line here", "the chunk holds both sections")

	// The section asked is its own text alone, whatever chunk it was packed under.
	for _, c := range []struct{ section, line, other string }{
		{"Beta", "beta line here", "first alpha line"},
		{"Alpha", "first alpha line", "beta line here"},
	} {
		bySection := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/small"],"query":"alpha","section":"`+c.section+`"}`)
		docs = packObjects(t, bySection, "documents")
		require.Len(t, docs, 1, c.section)
		assert.Equal(t, c.section, docs[0]["heading"], c.section)
		assert.Contains(t, docs[0]["passage"], c.line, c.section)
		assert.NotContains(t, docs[0]["passage"], c.other, "%s: the passage is the section's own text", c.section)
	}

	// The breadcrumb's last link names a section of its own: the text is that section's, and the heading
	// the breadcrumb whole.
	f.put(t, opsBundle, "notes/deep", "---\ntype: Note\ntitle: Deep\n---\n# Top\n\n"+strings.Repeat("top line. ", 80)+"\n\n## Interior\n\ninterior line here\n")
	deep := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/deep"],"query":"interior","section":"Interior"}`)
	docs = packObjects(t, deep, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Top > Interior", docs[0]["heading"], "the heading is the breadcrumb whole")
	assert.Contains(t, docs[0]["passage"], "interior line here")
	assert.NotContains(t, docs[0]["passage"], "top line", "the parent section's text stays out")
}

// The same heading text under two parents is two sections, and the one asked is the outline's own:
// the words rank the chunk that packs the other parent's section first, and the read keeps to the
// chunk the outline gives the section — the passage is that section's text alone, never a section
// that wrote the same heading line under another parent.
func TestMemoryReadKeepsRepeatedHeadingsApart(t *testing.T) {
	f := newFixtureWithoutProvider(t)
	e := f.endpoint(t, f.plain[tokenReader])
	// Three chunks: Port alone, Port > Shared alone, and Starboard packed with its own Shared — the
	// packed chunk carries the "## Shared" line, and the words of its section outrank the rest.
	body := "---\ntype: Note\ntitle: Twain\n---\n# Port\n\n" + strings.Repeat("port line. ", 70) +
		"\n\n## Shared\n\nport shared keeps the " + strings.Repeat("eastern shared line. ", 35) +
		"\n\n# Starboard\n\n" + strings.Repeat("starboard line. ", 25) +
		"\n\n## Shared\n\nstarboard shared carries the " + strings.Repeat("western shared line. ", 25) + "\n"
	f.put(t, opsBundle, "notes/twain", body)

	// The precondition: the words rank the packed chunk first, and the whole document answers it.
	res := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/twain"],"query":"western shared"}`)
	docs := packObjects(t, res, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Starboard", docs[0]["heading"], "the words rank the packed chunk")
	assert.Contains(t, docs[0]["passage"], "western shared line")

	// The section asked is its outline place's own: the packed chunk of the other parent is not
	// read, though its text alone meets the query.
	for _, c := range []struct{ section, line, other string }{
		{"Port > Shared", "eastern shared line", "western shared line"},
		{"Starboard > Shared", "western shared line", "eastern shared line"},
	} {
		res = e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/twain"],"query":"western shared","section":"`+c.section+`"}`)
		docs = packObjects(t, res, "documents")
		require.Len(t, docs, 1, c.section)
		assert.Equal(t, c.section, docs[0]["heading"], c.section)
		assert.Contains(t, docs[0]["passage"], c.line, c.section)
		assert.NotContains(t, docs[0]["passage"], c.other, "%s: the other parent's section stays out", c.section)
		assert.NotContains(t, docs[0]["passage"], "port line", "%s: the parent's text stays out", c.section)
	}

	// The ranked hit the section keeps is answered with its own score: the words' own chunk of the
	// section, not the first chunk's none.
	res = e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/twain"],"query":"eastern shared","section":"Port > Shared"}`)
	docs = packObjects(t, res, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Port > Shared", docs[0]["heading"])
	assert.Contains(t, docs[0]["passage"], "eastern shared line")
	assert.Greater(t, docs[0]["score"], float64(0), "the section's chunk was ranked")

	// A bare name addresses the outline's first: Port's Shared, not the packed one.
	res = e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/twain"],"query":"western shared","section":"Shared"}`)
	docs = packObjects(t, res, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Port > Shared", docs[0]["heading"], "the outline's first Shared")
	assert.Contains(t, docs[0]["passage"], "eastern shared line")
	assert.NotContains(t, docs[0]["passage"], "western shared line")
}

// A section longer than a chunk is cut, and the section after it lands with the cut's second piece —
// packed into its chunk, or into one of its own when the cut piece fills a chunk whole. The read of
// the section after is that section's text alone either way: the chunker heads a cut chunk with the
// cut section's own breadcrumb, and the walk keeps such a chunk where the one before ended.
func TestMemoryReadKeepsTheSectionAfterALongOneApart(t *testing.T) {
	const betaBody = "beta carries the query's own words here."
	for _, c := range []struct {
		name string
		body string
	}{
		{"the cut's second piece and beta share a chunk",
			"---\ntype: Note\ntitle: Cutter\n---\n# Alpha\n\n" + strings.Repeat("alpha filler line. ", 100) +
				"\n\n# Beta\n\n" + strings.Repeat(betaBody+" ", 3) + "\n"},
		{"the cut's second piece is a chunk of its own",
			"---\ntype: Note\ntitle: Cutter\n---\n# Alpha\n\n" + strings.Repeat("alpha filler line. ", 150) +
				"\n\n# Beta\n\n" + strings.Repeat(betaBody+" ", 3) + "\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixtureWithoutProvider(t)
			e := f.endpoint(t, f.plain[tokenReader])
			f.put(t, opsBundle, "notes/cutter", c.body)

			byBeta := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/cutter"],"query":"beta","section":"Beta"}`)
			docs := packObjects(t, byBeta, "documents")
			require.Len(t, docs, 1)
			assert.Equal(t, "Beta", docs[0]["heading"])
			assert.Contains(t, docs[0]["passage"], betaBody, "the section after the cut answers its own text")
			assert.NotContains(t, docs[0]["passage"], "alpha filler", "the long section's cut stays out")

			byAlpha := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/cutter"],"query":"beta","section":"Alpha"}`)
			docs = packObjects(t, byAlpha, "documents")
			require.Len(t, docs, 1)
			assert.Equal(t, "Alpha", docs[0]["heading"])
			assert.Contains(t, docs[0]["passage"], "alpha filler")
			assert.NotContains(t, docs[0]["passage"], betaBody)
		})
	}
}

// A named task is read as the document it is: its chunks are ranked like any document's — the words answer
// the chunk the query's terms are in, and the vectors say pending only when no vector of the configured
// identity stands. The ordinary searches keep the tasks out; a read of one named document admits it.
func TestMemoryReadsANamedTask(t *testing.T) {
	taskFile := "---\ntype: Task\nstatus: open\ntitle: Ship\n---\n# One\n\n" + strings.Repeat("first task line. ", 45) + "\n\n# Two\n\nkubernetes, " + strings.Repeat("the second task waits. ", 32) + "\n"

	// The words: the chunk the query's term is in answers, not the task's first.
	f := newFixtureWithoutProvider(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "tasks/ship", taskFile)
	byWords := e.must(toolMemoryRead, `{"bundle":"ops","paths":["tasks/ship"],"query":"kubernetes"}`)
	docs := packObjects(t, byWords, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Two", docs[0]["heading"], "the words rank the document's chunks")
	assert.Contains(t, docs[0]["passage"], "kubernetes")
	assert.Greater(t, docs[0]["score"], float64(0))

	// The vectors: the chunk with the vector nearest the query answers, pending stays away.
	w := newFixture(t)
	we := w.endpoint(t, w.plain[tokenReader])
	w.put(t, opsBundle, "tasks/ship", taskFile)
	byVectors := we.must(toolMemoryRead, `{"bundle":"ops","paths":["tasks/ship"],"query":"kubernetes"}`)
	assert.Equal(t, "vector", byVectors["mode"])
	docs = packObjects(t, byVectors, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Two", docs[0]["heading"])
	assert.NotContains(t, docs[0], "pending", "the task's chunk was ranked")
	assert.Greater(t, docs[0]["score"], float64(0))
}

// An identifier glued in lower case is one term of the query and the stem of nothing in the normalised
// words: the words as written answer it, a search's standby, with the plain index's score — the passage is
// not the first chunk's with no score.
func TestMemoryReadAsksTheWordsAsWritten(t *testing.T) {
	f := newFixtureWithoutProvider(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/glued", "---\ntype: Note\ntitle: Glued\n---\n# Notes\n\nuse memoryList to list the memories\n")

	asWritten := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/glued"],"query":"memorylist"}`)
	docs := packObjects(t, asWritten, "documents")
	require.Len(t, docs, 1)
	assert.Equal(t, "Notes", docs[0]["heading"])
	assert.Contains(t, docs[0]["passage"], "memoryList")
	assert.Greater(t, docs[0]["score"], float64(0), "the plain index's score, not the first chunk's none")
}

// The row of a read of several documents names every document the answer holds — a path that errored and
// one the byte budget dropped are not among them — and an uninspected call counts each kept document an
// opening, once: the dropped and the errored are no read of it. An inspected call counts nothing and
// leaves no row.
func TestMemoryReadKeysAndCountsTheDocumentsItKeeps(t *testing.T) {
	f, e := threeNotes(t)
	rows := func() int {
		page, err := f.svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		return len(page.Journal)
	}
	last := func() store.JournalEntry {
		page, err := f.svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		require.NotEmpty(t, page.Journal)
		return page.Journal[len(page.Journal)-1]
	}
	key := func(p string) string { return opsBundle + "/" + p }
	readsOf := func(e *endpoint, p string) float64 {
		page := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","fields":["path","reads"]}`)
		for _, row := range packObjects(t, page, "concepts") {
			if row["path"] == p {
				return row["reads"].(map[string]any)["opened"].(float64)
			}
		}
		return -1
	}

	// Every document answered is named; a path that errored is not, and is no read of it.
	e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/a","notes/ghost","notes/c"],"query":"note"}`)
	assert.Equal(t, []string{key("notes/a"), key("notes/c")}, last().Targets)
	assert.Equal(t, key("notes/a"), last().Target, "the first document the answer holds")
	assert.Equal(t, float64(1), readsOf(e, "notes/a"), "the answer's document is an opening")
	assert.Equal(t, float64(1), readsOf(e, "notes/c"))
	assert.Equal(t, float64(0), readsOf(e, "notes/b"), "the document the call did not name")

	// The byte budget drops documents from the end: a dropped document is not named and counts no
	// opening, a kept one is named and counts one. The budget is the answer that holds the three with
	// no passage: with the flag the cut raises (truncated) it is over it at every cap, and the
	// documents go until the answer is under it again.
	probeThree := e.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"],"query":"note","passage_bytes":0,"inspect":true}`)
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: jsonBytes(probeThree) + 8})
	wide := f.endpoint(t, f.plain[tokenReader])
	before := map[string]float64{}
	for _, p := range []string{"notes/a", "notes/b", "notes/c"} {
		before[p] = readsOf(e, p)
	}
	got := wide.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c"],"query":"note"}`)
	row := last() // the read's own row, before any list makes one
	dropped, ok := got["dropped"].(float64)
	require.True(t, ok && dropped > 0, "the budget drops a document")
	gone := map[string]bool{}
	for _, p := range got["dropped_paths"].([]any) {
		gone[p.(string)] = true
	}
	require.Len(t, got["documents"].([]any), 3-int(dropped), "the answer holds the kept documents alone")
	for _, d := range packObjects(t, got, "documents") {
		p := d["path"].(string)
		if gone[p] {
			continue
		}
		assert.Contains(t, row.Targets, key(p), "%s: a kept document is named", p)
		assert.Equal(t, before[p]+1, readsOf(e, p), "%s: a kept document is one opening", p)
	}
	for p := range gone {
		assert.NotContains(t, row.Targets, key(p), "%s: a dropped document is not named", p)
		assert.Equal(t, before[p], readsOf(e, p), "%s: a dropped document is no read of it", p)
	}
	// An inspected call is a look: no row, and no opening.
	opened := readsOf(wide, "notes/a")
	count := rows()
	inspected := wide.must(toolMemoryRead, `{"bundle":"ops","paths":["notes/a"],"query":"note","inspect":true}`)
	require.Len(t, listed(t, inspected), 1)
	assert.Equal(t, count, rows(), "an inspected call leaves no row")
	assert.Equal(t, opened, readsOf(wide, "notes/a"), "inspect counts nothing")
}

// The cap the budget cuts the passages by is the largest that fits: a passage's size does not grow with
// the cap — a cut one ends in a marker and a whole one does not — so the breakpoints stand beside the
// search by halves, and the answer is never a smaller cap than the largest that fits. The budget stands
// at the answer that holds the short passage whole and the long one cut by one byte, so every larger cap
// is over it, and the largest cap that fits is the crossing itself.
func TestMemoryReadCutsToTheLargestCapThatFits(t *testing.T) {
	f := newFixture(t)
	small := &Server{opts: f.srv.opts}
	title := strings.Repeat("t", 500) // a long title: the answer's weight beside the passages
	long, short := strings.Repeat("x", 800), strings.Repeat("y", 201)
	const passageBytes = 800
	at := func(c int) readOutput {
		return readOutput{Mode: "vector", Truncated: true, Documents: []service.ReadDocument{
			{Path: "a", Title: title, Passage: packPassage(long, c), Score: 1, Version: 1},
			{Path: "b", Title: title, Passage: packPassage(short, c), Score: 1, Version: 1},
		}}
	}
	// The budget at the answer of cap 201, where the short passage turns whole: a cap above cuts the
	// long passage by one byte less and is over the budget by the byte the marker loses — and the
	// search by halves alone, refused at 200, never asks above the 199 it stepped down to.
	small.opts.MaxResultBytes = jsonBytes(at(201))

	out := at(passageBytes)
	texts := []string{long, short}
	small.fitRead(&out, texts, passageBytes)
	require.True(t, small.fits(&out), "the answer is within the budget")
	require.Len(t, out.Documents, 2, "nothing was dropped")
	require.True(t, out.Truncated)

	largest := 0
	for c := passageBytes; c >= 0; c-- {
		if small.fits(at(c)) {
			largest = c
			break
		}
	}
	require.Positive(t, largest, "a cap that fits stands")
	require.Equal(t, 201, largest, "the cap the short passage turns whole at")
	assert.Equal(t, packPassage(long, largest), out.Documents[0].Passage, "the answer is the largest cap that fits")
	assert.Equal(t, packPassage(short, largest), out.Documents[1].Passage, "the answer is the largest cap that fits")
}

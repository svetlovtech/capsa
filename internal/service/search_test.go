package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

func quietService(t *testing.T, provider embed.Provider, cfg Config) *Service {
	t.Helper()
	return New(store.New(testdb.New(t)), provider, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg)
}

// seedMany stores n single-chunk concepts that all match the query words.
func seedMany(t *testing.T, svc *Service, n int) {
	t.Helper()
	writer := token(t, svc, store.ScopeWrite)
	for i := range n {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", fmt.Sprintf("notes/%03d", i),
			fmt.Sprintf("---\ntype: Note\ntitle: note %03d\n---\nДеплой идёт через ansible, заметка %03d.\n", i, i))
		require.NoError(t, err)
	}
}

// The answer honours the limit asked for: 0 is the default, anything else is
// clamped to 1..MaxLimit (the tool schema promises 1–50). A limit below the
// default used to be raised to it, so `limit: 1` answered eight hits.
func TestSearchHonoursTheLimitAskedFor(t *testing.T) {
	fake := embed.NewFake(store.VectorDim)
	svc := quietService(t, fake, Config{})
	seedMany(t, svc, 60)
	reader := token(t, svc, store.ScopeRead)
	for _, tc := range []struct {
		limit, want int
	}{
		{1, 1}, {5, 5}, {50, 50}, {60, 50}, {0, 8}, {-3, 1},
	} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Limit: tc.limit})
		require.NoError(t, err)
		assert.Equal(t, "vector", res.Mode)
		assert.Len(t, res.Hits, tc.want, "limit %d", tc.limit)
	}

	// The full-text fallback honours it the same way.
	fake.Err = errors.New("provider down")
	for _, limit := range []int{1, 5, 50} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Limit: limit})
		require.NoError(t, err)
		assert.Equal(t, "fts", res.Mode)
		assert.Len(t, res.Hits, limit, "limit %d", limit)
	}
}

// The limit is the answer's, not the candidate pool's: the pool the reranker
// and the diversifier work on stays as wide as before, and only the answer is
// cut to the limit.
func TestSearchLimitCutsOnlyTheAnswer(t *testing.T) {
	// The reranker sees the candidate pool, never the limit.
	rr := &fakeReranker{order: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}}
	svc := quietService(t, embed.NewFake(store.VectorDim), Config{Reranker: rr, RerankCandidates: 20})
	seedMany(t, svc, 60)
	reader := token(t, svc, store.ScopeRead)
	for _, limit := range []int{1, 5} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Limit: limit})
		require.NoError(t, err)
		assert.Equal(t, "vector+rerank", res.Mode)
		assert.Len(t, res.Hits, limit)
		assert.Equal(t, 20, rr.seen, "limit %d: twenty candidates went to the reranker", limit)
	}

	// The diversifier keeps its window on the real paths: three concepts of
	// several equal chunks each answer three hits of five asked for — one a
	// concept; a page of fewer distinct concepts ends shorter than the limit.
	plain := quietService(t, embed.NewFake(store.VectorDim), Config{})
	writer := token(t, plain, store.ScopeWrite)
	body := strings.Repeat("Деплой идёт через ansible. ", 200)
	require.Greater(t, len(chunkInputs(body)), 2, "a long body is several chunks")
	for _, name := range []string{fixtureAlpha, fixtureBeta, "gamma"} {
		_, _, err := plain.PutConcept(t.Context(), writer, "kb", name, "---\ntype: Note\ntitle: "+name+"\n---\n"+body)
		require.NoError(t, err)
	}
	res, err := plain.Search(t.Context(), writer, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Limit: 5})
	require.NoError(t, err)
	require.Len(t, res.Hits, 3)
	assert.Len(t, firstAppearances(storeHitsOf(res.Hits)), 3, "three concepts: one hit each, and no second chunk at any limit")
}

// conceptHits is a list of hits over the concepts named, in order: each id
// is the next chunk of its concept, on a path of its own.
func conceptHits(ids ...int64) []store.Hit {
	out := make([]store.Hit, len(ids))
	ord := map[int64]int{}
	for i, id := range ids {
		out[i] = store.Hit{ConceptID: id, Ord: ord[id], Path: fmt.Sprintf("notes/%03d", id)}
		ord[id]++
	}
	return out
}

// storeHitsOf is an answer's hits as the store's: the path is what a file is
// read by here.
func storeHitsOf(hits []Hit) []store.Hit {
	out := make([]store.Hit, len(hits))
	for i := range hits {
		out[i] = store.Hit{Path: hits[i].Path}
	}
	return out
}

// idsOf is the concepts of a list of hits, in its order.
func idsOf(hits []store.Hit) []int64 {
	out := make([]int64, 0, len(hits))
	for i := range hits {
		out = append(out, hits[i].ConceptID)
	}
	return out
}

// firstAppearances is the paths of a list of hits in the order their files
// first appear in it — the rank the benchmark reads a file by
// (internal/eval/score.go: distinct(hits.Paths)).
func firstAppearances(hits []store.Hit) []string {
	seen := make(map[string]struct{}, len(hits))
	out := make([]string, 0, len(hits))
	for i := range hits {
		path := hits[i].Path
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		out = append(out, path)
	}
	return out
}

// diversifyBefore is the rule as it was until the page became one of files:
// two chunks of one concept among the first five hits of an answer. It is
// kept for the invariance alone — the benchmark's figures were measured
// under it.
func diversifyBefore(hits []store.Hit, limit int) []store.Hit {
	const window, perConceptMax = 5, 2
	out := make([]store.Hit, 0, min(limit, len(hits)))
	perConcept := map[int64]int{}
	for i := range hits {
		if len(out) >= limit {
			break
		}
		h := &hits[i]
		if len(out) < window {
			if perConcept[h.ConceptID] >= perConceptMax {
				continue
			}
			perConcept[h.ConceptID]++
		}
		out = append(out, *h)
	}
	return out
}

// diversify keeps one chunk of a concept among the first eight hits of an
// answer: a page of eight holds eight distinct files whenever the answer has
// them, the ninth may repeat, and a list of fewer distinct concepts ends
// shorter than the limit — one hit a concept, at any limit.
func TestDiversify(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hits  []store.Hit
		limit int
		want  []int64
	}{
		{"the default page is eight files", conceptHits(1, 1, 1, 2, 2, 3, 3, 3, 4, 5, 6, 7, 8, 9), 8, []int64{1, 2, 3, 4, 5, 6, 7, 8}},
		{"the ninth may repeat", conceptHits(1, 1, 2, 3, 4, 5, 6, 7, 8, 1, 9), 12, []int64{1, 2, 3, 4, 5, 6, 7, 8, 1, 9}},
		{"a repeat before the eighth file is held back", conceptHits(1, 1, 2, 1, 3, 3, 4, 5, 6, 7, 2, 8, 9), 12, []int64{1, 2, 3, 4, 5, 6, 7, 8, 9}},
		{"the limit cuts the page", conceptHits(1, 1, 2, 2, 3, 3), 2, []int64{1, 2}},
		{"fewer concepts than the limit: the page is shorter", conceptHits(1, 1, 1, 2, 2, 3, 3, 3), 8, []int64{1, 2, 3}},
		{"fewer concepts than the limit, at the largest limit", conceptHits(1, 1, 1, 2, 2, 3, 3, 3), 50, []int64{1, 2, 3}},
		{"one concept", conceptHits(1, 1, 1, 1), 8, []int64{1}},
		{"nothing", nil, 8, []int64{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, idsOf(diversify(tc.hits, tc.limit)))
		})
	}
}

// No figure of the benchmark moves with the rule. A hit that is the first of
// its concept is never skipped — under the rule as it was (two chunks among
// the first five) and under the rule of the page of files — so at the
// benchmark's limit (50) a list's distinct paths stand in the same order
// under both, the search's own; at a smaller limit the files both pages hold
// stand in that order too. The rank R@k is read from is the search's.
func TestDiversifyKeepsTheRankOfEveryFile(t *testing.T) {
	// A long concept at the top of the order, then singles, with doubles
	// scattered: the shape of a vector order over long files.
	long := conceptHits(1, 1, 1, 1, 1, 1, 1, 2, 3, 1, 4, 5, 5, 6, 7, 8, 9, 10, 11, 12, 13, 2, 14, 15, 16, 17, 18, 19, 20, 5, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30)
	doubles := conceptHits(1, 2, 1, 3, 2, 4, 4, 5, 6, 1, 7, 8, 8, 9, 10, 3, 11, 12, 13, 14, 2, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24)
	for _, tc := range []struct {
		name  string
		hits  []store.Hit
		limit int
		same  bool
	}{
		{"a long concept at the top, at the benchmark's limit", long, 50, true},
		{"doubles throughout, at the benchmark's limit", doubles, 50, true},
		{"the default page", long, 8, false},
		{"a page of three", doubles, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := firstAppearances(diversifyBefore(tc.hits, tc.limit))
			after := firstAppearances(diversify(tc.hits, tc.limit))
			assert.True(t, len(before) <= len(after) && slices.Equal(before, after[:min(len(before), len(after))]),
				"the files both pages hold stand in the search's order: before %v, after %v", before, after)
			if tc.same {
				assert.Equal(t, firstAppearances(tc.hits), after, "every file of the list, in the order the search ranked them")
				assert.Equal(t, before, after)
			}
		})
	}
}

// A page of eight hits holds eight files, on the server. Twelve concepts of
// three chunks each, all near one query: with no limit the search answers
// eight hits of eight distinct paths and `limit: 3` answers three, on the
// vector leg and on the word leg. A hit's text is one chunk as the chunker
// made it, so the page carries exactly as many chunks of text as it has
// hits — the size eight hits always had; no text grew.
func TestSearchPageHoldsOneChunkAConcept(t *testing.T) {
	fake := embed.NewFake(store.VectorDim)
	svc := quietService(t, fake, Config{})
	writer := token(t, svc, store.ScopeWrite)
	one := strings.Repeat("Деплой ansible alpha beta gamma delta. ", 24) + "\n"
	body := one + "\n" + one + "\n" + one
	chunks := map[string]bool{}
	for _, c := range chunkInputs(body) {
		chunks[c.Text] = true
	}
	require.Len(t, chunks, 1, "three chunks of one text: a concept is three paragraphs alike")
	chunkBytes := len(chunkInputs(body)[0].Text)
	for i := range 12 {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", fmt.Sprintf("notes/%02d", i),
			fmt.Sprintf("---\ntype: Note\ntitle: note %02d\n---\n"+body, i))
		require.NoError(t, err)
	}
	reader := token(t, svc, store.ScopeRead)
	for _, leg := range []struct{ name, mode, want string }{{"the vectors", ModeVector, ModeVector}, {"the words", ModeWord, modeFTS}} {
		t.Run(leg.name, func(t *testing.T) {
			for _, tc := range []struct{ limit, want int }{{0, 8}, {3, 3}} {
				res, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Limit: tc.limit, Mode: leg.mode})
				require.NoError(t, err)
				assert.Equal(t, leg.want, res.Mode, "limit %d", tc.limit)
				require.Len(t, res.Hits, tc.want, "limit %d", tc.limit)
				assert.Len(t, firstAppearances(storeHitsOf(res.Hits)), tc.want, "limit %d: a page of eight distinct paths", tc.limit)
				textBytes := 0
				for _, h := range res.Hits {
					assert.True(t, chunks[h.Text], "limit %d: a hit's text is one chunk as the chunker made it", tc.limit)
					textBytes += len(h.Text)
				}
				assert.Equal(t, tc.want*chunkBytes, textBytes, "limit %d: the page carries one chunk of text a hit, no more", tc.limit)
			}
		})
	}
}

// onePerConcept keeps, of a search's chunks in their order, the best chunk of
// each concept: the first n concepts, a concept once.
func TestOnePerConcept(t *testing.T) {
	hit := func(ids ...int64) []store.Hit {
		out := make([]store.Hit, len(ids))
		for i, id := range ids {
			out[i] = store.Hit{ConceptID: id, Ord: i}
		}
		return out
	}
	ids := func(hits []store.Hit) []int64 {
		out := make([]int64, 0, len(hits))
		for _, h := range hits {
			out = append(out, h.ConceptID)
		}
		return out
	}
	for _, tc := range []struct {
		name string
		hits []store.Hit
		n    int
		want []int64
	}{
		{"a concept's chunks are one candidate", hit(1, 1, 2, 1, 3, 3, 4), 10, []int64{1, 2, 3, 4}},
		{"the first n concepts", hit(1, 1, 2, 1, 3, 3, 4), 3, []int64{1, 2, 3}},
		{"fewer concepts than candidates", hit(1, 1), 20, []int64{1}},
		{"nothing", nil, 20, []int64{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ids(onePerConcept(tc.hits, tc.n)))
		})
	}
}

// The reranker judges documents, not chunks: it is given the best chunk of
// each of the first RerankCandidates concepts. A long concept whose chunks
// fill the top of the vector order sends one chunk, and the other candidates
// are other concepts — under the first-twenty-chunks rule they could not be
// judged at all.
func TestSearchRerankerSeesOneChunkPerConcept(t *testing.T) {
	rr := &fakeReranker{order: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}}
	svc := quietService(t, embed.NewFake(store.VectorDim), Config{Reranker: rr, RerankCandidates: 20})
	writer := token(t, svc, store.ScopeWrite)
	// One long concept whose every chunk carries the query's rare word, so its
	// chunks rank ahead of the short concepts' — more than twenty of them.
	body := strings.Repeat("Деплой идёт через ansible, длинная заметка. ", 800)
	require.Greater(t, len(chunkInputs(body)), 20, "the long concept is more than twenty chunks")
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/long", "---\ntype: Note\ntitle: длинная\n---\n"+body)
	require.NoError(t, err)
	seedMany(t, svc, 30)

	res, err := svc.Search(t.Context(), token(t, svc, store.ScopeRead), &Query{Text: "деплой ansible длинная", Bundle: "kb", Limit: 5})
	require.NoError(t, err)
	assert.Equal(t, "vector+rerank", res.Mode)
	require.Len(t, rr.texts, 20, "twenty candidates went to the reranker")
	long, others := 0, map[string]bool{}
	for _, text := range rr.texts {
		if strings.Contains(text, "длинная") {
			long++
			continue
		}
		_, number, found := strings.Cut(text, "заметка ")
		require.True(t, found, "a short concept's chunk names its note")
		others[strings.TrimSpace(number)] = true
	}
	assert.Equal(t, 1, long, "the long concept sends one chunk")
	assert.Len(t, others, 19, "the rest are nineteen other concepts, each once")
}

// paragraph is one chunk of prose: above the chunker's minimum and below its
// maximum, so a paragraph is a chunk of its own. A marker goes in front.
func paragraph(t *testing.T, marker string) string {
	t.Helper()
	text := strings.Repeat("alpha beta gamma delta epsilon ", 25)
	if marker != "" {
		text = marker + " " + text
	}
	require.Greater(t, len(text), okf.DefaultChunkOptions().Min)
	require.Less(t, len(text), okf.DefaultChunkOptions().Max)
	return text + "\n"
}

// stopChunk marks a chunk the provider cannot take.
const stopChunk = "STOP-CHUNK-7d2"

// picky is a provider that refuses every text carrying the marker — alone or
// in a batch — and answers the others: what a model that cannot take one
// text does, once the client's split has narrowed the batch to that one. It
// answers at once, so no clock is involved. calls holds the size of every
// call. off: the marker refuses nothing any more. With cancel set, the call
// number at ends the caller's time, as a request's own deadline does.
type picky struct {
	*embed.Fake
	calls  []int
	off    bool
	cancel context.CancelFunc
	at     int
}

// errRefused carries no word of the text it refuses (rule 1).
var errRefused = errors.New("provider refused the text")

func (p *picky) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	p.calls = append(p.calls, len(texts))
	if p.cancel != nil && len(p.calls) == p.at {
		p.cancel()
		return nil, ctx.Err()
	}
	if !p.off {
		for _, t := range texts {
			if strings.Contains(t, stopChunk) {
				return nil, errRefused
			}
		}
	}
	return p.Fake.Embed(ctx, texts, kind)
}

// poisonBundle is a bundle of seven chunks, a, b and c, with the marker in
// b's second: the fifth chunk in the listing's order.
func poisonBundle(t *testing.T, svc *Service) *store.Bundle {
	t.Helper()
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n" + paragraph(t, "") + "\n" + paragraph(t, ""),
		fileNameB: "---\ntype: Note\ntitle: B\n---\n" + paragraph(t, "") + "\n" + paragraph(t, stopChunk) + "\n" + paragraph(t, ""),
		"c.md":    "---\ntype: Note\ntitle: C\n---\n" + paragraph(t, "") + "\n" + paragraph(t, ""),
	})
	st, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	require.Equal(t, 7, st.Pending, "two, three and two chunks; b's second is the one the provider refuses")
	b, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	return b
}

// One chunk the provider cannot take does not hold the queue back. The batch
// that carries it fails; the pass tries that batch one chunk at a time,
// stores what it takes, and leaves the chunk pending — for the next pass,
// not for the rest of this one: the pass walks the pending chunks in order
// and the refused one sits behind it. The result counts it and names its
// concept. Before, the failed call stored nothing, and every chunk behind it
// waited for a model that never came.
func TestIndexPassLeavesAPoisonChunkPending(t *testing.T) {
	picky := &picky{Fake: embed.NewFake(store.VectorDim)}
	svc, repo := newService(t, picky)
	b := poisonBundle(t, svc)

	// Batches of three: the refused chunk is in the second batch, and the
	// pass goes on to the third without coming back to it.
	pass, err := svc.IndexPass(t.Context(), 3)
	require.NoError(t, err, "a refused chunk is no failure of the pass")
	assert.Equal(t, IndexResult{Embedded: 6, Failed: 1, First: errRefused, FailedPaths: []string{"b"}}, pass)
	assert.Equal(t, []int{3, 3, 1, 1, 1, 1}, picky.calls,
		"the first batch; the second, refused, then its three chunks alone; then the third: one call, the last chunk — the refused one is not asked for again")
	pending, err := repo.ListPendingChunks(t.Context(), 10, "fake")
	require.NoError(t, err)
	require.Len(t, pending, 1, "the refused chunk alone still waits")
	assert.Equal(t, store.ChunkKey{ConceptID: mustID(t, svc, "kb", "b"), Ord: 1}, store.ChunkKey{ConceptID: pending[0].ConceptID, Ord: pending[0].Ord}, "b's second chunk")
	assert.Equal(t, "b", pending[0].Path)
	n, err := repo.CountPendingChunks(t.Context(), b.ID, "fake")
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	// The next pass tries it again — and this is the steady state: the chunk
	// is the whole batch, tried once and refused once, and the pass says so,
	// naming it. Nothing could be stored, so the pass gives up on the
	// provider as it must; the chunk it refused is counted beside the error.
	picky.calls = nil
	pass, err = svc.IndexPass(t.Context(), 3)
	require.ErrorIs(t, err, errRefused)
	assert.Equal(t, IndexResult{Failed: 1, First: errRefused, FailedPaths: []string{"b"}}, pass)
	assert.Equal(t, []int{1}, picky.calls, "once: the batch is that one chunk, not tried alone a second time")

	// The model takes it now: it is embedded like any other chunk.
	picky.off = true
	pass, err = svc.IndexPass(t.Context(), 3)
	require.NoError(t, err)
	assert.Equal(t, IndexResult{Embedded: 1}, pass, "nothing refused, nothing to name")
	n, err = repo.CountPendingChunks(t.Context(), b.ID, "fake")
	require.NoError(t, err)
	assert.Zero(t, n)
}

// A provider that fails every text is down, and the pass ends with the
// batch's error — after the first indexProbe chunks alone, not after all of
// them: nothing could be stored, and against an endpoint that times out every
// text alone would cost three timeouts. The chunks stay pending, and the
// worker tries again at its next interval, as it always did.
func TestIndexPassGivesUpOnAProviderThatIsDown(t *testing.T) {
	picky := &picky{Fake: embed.NewFake(store.VectorDim)}
	svc, repo := newService(t, picky)
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n" + paragraph(t, "") + "\n" + paragraph(t, ""),
		fileNameB: "---\ntype: Note\ntitle: B\n---\n" + strings.Repeat(paragraph(t, "")+"\n", 12),
	})
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	down := errors.New("provider down")
	picky.Err = down

	// Fourteen chunks in batches of ten: the first batch, then eight alone,
	// then the pass gives up — the last two of the batch are not tried alone,
	// nor is the second batch. Nothing stored; the eight refused alone are
	// counted and named beside the error.
	pass, err := svc.IndexPass(t.Context(), 10)
	require.Error(t, err)
	require.ErrorIs(t, err, down)
	assert.Contains(t, err.Error(), "embed pending chunks")
	assert.Equal(t, IndexResult{Failed: indexProbe, First: down, FailedPaths: []string{"a", "b"}}, pass)
	assert.Equal(t, append([]int{10}, slices.Repeat([]int{1}, indexProbe)...), picky.calls)
	n, err := repo.ListPendingChunks(t.Context(), 100, "fake")
	require.NoError(t, err)
	assert.Len(t, n, 14, "every chunk still waits")

	// Fewer chunks than the probe: every one is tried alone, and the pass
	// ends the same way.
	picky.calls = nil
	pass, err = svc.IndexPass(t.Context(), 2)
	require.Error(t, err)
	assert.Equal(t, []int{2, 1, 1}, picky.calls, "the batch, then each of its two chunks alone")
	assert.Equal(t, IndexResult{Failed: 2, First: down, FailedPaths: []string{"a"}}, pass)

	// A batch of one is that one text, tried alone already: once.
	picky.calls = nil
	_, err = svc.IndexPass(t.Context(), 1)
	require.Error(t, err)
	assert.Equal(t, []int{1}, picky.calls)
}

// The caller's own time ends the pass at once: with the batch, or with a
// chunk tried alone, nothing more is asked for, and what was stored stands.
func TestIndexPassEndsWithTheCallersContext(t *testing.T) {
	picky := &picky{Fake: embed.NewFake(store.VectorDim)}
	svc, repo := newService(t, picky)
	b := poisonBundle(t, svc)

	ctx, cancel := context.WithCancel(t.Context())
	picky.cancel = cancel
	picky.at = 1 // the batch
	pass, err := svc.IndexPass(ctx, 7)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, IndexResult{}, pass)
	assert.Equal(t, []int{7}, picky.calls, "the batch, and nothing alone after the caller's time ended")

	// Alone, on the way: the first chunk of the batch was stored.
	ctx, cancel = context.WithCancel(t.Context())
	t.Cleanup(cancel)
	picky.cancel = cancel
	picky.calls, picky.at = nil, 3
	pass, err = svc.IndexPass(ctx, 7)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, IndexResult{Embedded: 1}, pass)
	assert.Equal(t, []int{7, 1, 1}, picky.calls, "the batch refused, one chunk alone stored, the next ended the time")
	n, err := repo.CountPendingChunks(t.Context(), b.ID, "fake")
	require.NoError(t, err)
	assert.Equal(t, 6, n, "what was stored stands")

	// A deadline that has passed is the caller's time over too: nothing is
	// asked for.
	picky.calls = nil
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = svc.IndexPass(expired, 7)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Empty(t, picky.calls, "the provider is not asked")
}

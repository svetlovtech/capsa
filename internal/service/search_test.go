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

	// The diversifier keeps its window: three concepts of four equal chunks
	// each answer five hits, and no more than two of them come from one
	// concept among the first five.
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
	require.Len(t, res.Hits, 5)
	perConcept := map[string]int{}
	for _, h := range res.Hits {
		perConcept[h.Path]++
	}
	counts := make([]int, 0, len(perConcept))
	for _, n := range perConcept {
		counts = append(counts, n)
	}
	slices.Sort(counts)
	assert.Equal(t, []int{1, 2, 2}, counts, "no concept gives more than two of the first five")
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
// judged at all (docs/eval/rerank.md).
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

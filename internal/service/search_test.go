package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

func quietService(t *testing.T, provider embed.Provider, cfg Config) *Service { //nolint:gocritic // hugeParam: a fixture's Config by value: the test's own copy
	t.Helper()
	return New(teststore.Store(t), provider, slog.New(slog.DiscardHandler), cfg)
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

// The answer honours the limit asked for: 0 is the default, anything else is clamped
// to 1..MaxLimit (the tool schema promises 1–50).
func TestSearchHonoursTheLimitAskedFor(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc := quietService(t, fake, Config{})
	seedMany(t, svc, 60)
	reader := token(t, svc, store.ScopeRead)
	for _, tc := range []struct {
		limit, want int
	}{
		{1, 1}, {5, 5}, {50, 50}, {60, 50}, {0, 8}, {-3, 1},
	} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Limit: tc.limit, Mode: ModeVector})
		require.NoError(t, err)
		assert.Equal(t, ModeVector, res.Mode)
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

// The limit is the answer's, not the candidate pool's: the pool the reranker and the
// diversifier work on stays wide, and only the answer is cut to the limit.
func TestSearchLimitCutsOnlyTheAnswer(t *testing.T) {
	// The reranker sees the candidate pool, never the limit.
	rr := &fakeReranker{order: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}}
	svc := quietService(t, embedtest.NewFake(store.VectorDim), Config{Reranker: rr, RerankCandidates: 20, RerankWords: true, RerankVector: true})
	seedMany(t, svc, 60)
	reader := token(t, svc, store.ScopeRead)
	for _, limit := range []int{1, 5} {
		res, err := svc.Search(t.Context(), reader, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Limit: limit, Mode: ModeVector})
		require.NoError(t, err)
		assert.Equal(t, "vector+rerank", res.Mode)
		assert.Len(t, res.Hits, limit)
		assert.Equal(t, 20, rr.seen, "limit %d: twenty candidates went to the reranker", limit)
	}

	// The diversifier keeps its window on the real paths: three concepts of several equal
	// chunks each answer three hits of five asked for — one a concept; a page of fewer
	// distinct concepts ends shorter than the limit.
	plain := quietService(t, embedtest.NewFake(store.VectorDim), Config{})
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

// firstAppearances is the paths of a list of hits in the order their files first appear
// in it — the rank the benchmark reads a file by (internal/eval/score.go: distinct).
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

// diversifyBefore is the older rule — two chunks of one concept among the first five hits
// of an answer — kept for the invariance alone: the benchmark's figures were measured under it.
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

// diversify keeps one chunk of a concept among the first eight hits of an answer: a page
// of eight holds eight distinct files whenever the answer has them, the ninth may repeat,
// and a list of fewer distinct concepts ends shorter than the limit.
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

// A limit that is not a count is no panic: a negative one was the capacity of make — a panic, not
// an answer — and a zero one answers nothing before anything is made. A limit over the hits'
// length keeps every hit, and a long document is still cut to its first chunk among the first
// diversityWindow hits.
func TestDiversifyTakesALimitThatIsNotACount(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hits  []store.Hit
		limit int
	}{
		{"a negative limit over hits", conceptHits(1, 2, 3), -1},
		{"a large negative limit over hits", conceptHits(1, 2, 3), -1_000_000_000},
		{"a negative limit over nothing", nil, -1},
		{"a zero limit over hits", conceptHits(1, 2, 3), 0},
		{"a zero limit over nothing", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []store.Hit
			require.NotPanics(t, func() { got = diversify(tc.hits, tc.limit) })
			assert.Empty(t, got)
		})
	}
	hits := conceptHits(1, 2, 3, 4, 5)
	assert.Equal(t, []int64{1, 2, 3, 4, 5}, idsOf(diversify(hits, len(hits)+1)), "a limit over the hits' length keeps every hit")
	assert.Equal(t, []int64{1}, idsOf(diversify(conceptHits(1, 1, 1, 1, 1), 8)), "a long document is still cut to one chunk")
}

// DiversifyAnswer is the search's own rule over the hits of an answer, for a caller that ranks chunks of its own: a concept
// is the hit's base and path, and the page is the one diversify makes of the same shape — the base a part of the key,
// as the base's id is in a search's state.
func TestDiversifyIsTheSearchsRuleOverAnAnswersHits(t *testing.T) {
	view := func(hits []store.Hit) []Hit {
		out := make([]Hit, 0, len(hits))
		for _, h := range hits {
			out = append(out, Hit{Bundle: h.BundleSlug, Path: h.Path, Ord: h.Ord})
		}
		return out
	}
	named := func(hits []Hit) []string {
		out := make([]string, 0, len(hits))
		for _, h := range hits {
			out = append(out, fmt.Sprintf("%s/%s#%d", h.Bundle, h.Path, h.Ord))
		}
		return out
	}
	paths := func(hits []Hit) []string {
		out := make([]string, 0, len(hits))
		for _, h := range hits {
			out = append(out, h.Path)
		}
		return out
	}
	viewPaths := func(hits []store.Hit) []string { return paths(view(hits)) }
	for _, limit := range []int{2, 8, 12} {
		shape := conceptHits(1, 1, 1, 2, 2, 3, 3, 3, 4, 5, 6, 7, 8, 9)
		assert.Equal(t, viewPaths(diversify(shape, limit)), paths(DiversifyAnswer(view(shape), limit)), "limit %d: the page diversify makes", limit)
	}
	assert.Empty(t, DiversifyAnswer(nil, 8), "nothing asked, nothing answered")
	assert.Empty(t, DiversifyAnswer(view(conceptHits(1, 2)), 0), "a limit of zero answers no hit")

	// The same path in two bases is two concepts: a chunk of each stays, as in a search's state.
	two := []Hit{{Bundle: "kb", Path: "one", Ord: 0}, {Bundle: "kb", Path: "one", Ord: 1}, {Bundle: "own", Path: "one", Ord: 0}}
	assert.Equal(t, []string{"kb/one#0", "own/one#0"}, named(DiversifyAnswer(two, 4)))
}

// Each database counts its ids from its own sequence, so the first concept of every base is id 1. A key of a
// search's state carries the base: two such concepts are two among the reranker's candidates, under the diversity
// rule, in the query log's hit keys and in the counts of a show, and a vector leg's cosine is read by it.
func TestAKeyOfASearchStateCarriesTheBase(t *testing.T) {
	// Two chunks of the first concept of each of two bases: the same ids, in another database.
	hits := []store.Hit{
		{BundleID: "a", BundleSlug: "kb", ConceptID: 1, Ord: 0, Path: "one", Score: 0.9},
		{BundleID: "b", BundleSlug: "own", ConceptID: 1, Ord: 0, Path: "uno", Score: 0.8},
		{BundleID: "a", BundleSlug: "kb", ConceptID: 1, Ord: 1, Path: "one", Score: 0.7},
		{BundleID: "b", BundleSlug: "own", ConceptID: 1, Ord: 1, Path: "uno", Score: 0.6},
	}
	named := func(hs []store.Hit) []string {
		out := make([]string, 0, len(hs))
		for _, h := range hs {
			out = append(out, fmt.Sprintf("%s/%s#%d", h.BundleSlug, h.Path, h.Ord))
		}
		return out
	}
	assert.Equal(t, []string{"kb/one#0", "own/uno#0"}, named(onePerConcept(hits, 4)), "two concepts are two candidates")
	assert.Equal(t, []string{"kb/one#0", "own/uno#0"}, named(diversify(hits, 4)), "a chunk of each stays")
	assert.Equal(t, []string{"kb/one", "own/uno"}, hitKeys(hits), "the log's keys name each base")

	svc := New(nil, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), Config{})
	st := searchState{mode: modeHybrid, hits: hits, vecScore: map[hitKey]float32{{bundle: "a", concept: 1, ord: 0}: 0.9}}
	res := svc.search.hitsView(&st, time.Now())
	placed := make([]string, 0, len(res.Hits))
	for _, h := range res.Hits {
		placed = append(placed, h.Source)
	}
	assert.Equal(t, []string{ModeVector, ModeWord, ModeWord, ModeWord}, placed, "the cosine is read by the base and the concept")
	assert.Equal(t, []store.ReadDelta{
		{ConceptID: 1, ShownVector: 1, ShownW: 1000},
		{ConceptID: 1, ShownWord: 1, ShownW: 631},
	}, shownBatches(&st, res)[0].deltas, "each base's first concept is counted once")
}

// The answers of several databases merge by the score of the mode that answered — the cosines, the words' figures or
// the fused shares —, a tie keeping the earlier database's hit, and each hit keeps the registry's row of its database. When one
// leg failed in a database and not in another the union answers by the leg that answered in every database, with
// the failed leg's reason; a database that lost its vectors and another its words is an error.
func TestTheAnswersOfSeveralDatabasesMergeByTheScoreOfTheirMode(t *testing.T) {
	home := store.BundleDatabase{Bundle: store.Bundle{ID: "h", Slug: "home"}}
	own := store.BundleDatabase{Database: "b_own_da1b528", Bundle: store.Bundle{ID: "o", Slug: "own"}}
	rows := []store.BundleDatabase{home, own}
	named := func(hits []store.Hit) []string {
		out := make([]string, 0, len(hits))
		for _, h := range hits {
			out = append(out, fmt.Sprintf("%s%d#%d:%.2f", h.BundleID, h.ConceptID, h.Ord, h.Score))
		}
		return out
	}
	hit := func(bundle string, concept int64, score float32) store.Hit {
		return store.Hit{BundleID: bundle, ConceptID: concept, Score: score}
	}
	for _, tc := range []struct {
		name  string
		mode  string
		first searchState
		next  searchState
		want  []string
	}{
		{"the vectors by their cosine", ModeVector,
			searchState{mode: ModeVector, hits: []store.Hit{hit("h", 1, 0.8), hit("h", 2, 0.6)}},
			searchState{mode: ModeVector, hits: []store.Hit{hit("o", 1, 0.9), hit("o", 2, 0.6)}},
			[]string{"o1#0:0.90", "h1#0:0.80", "h2#0:0.60", "o2#0:0.60"}},
		{"the words by their figure, each database's own", modeFTS,
			searchState{mode: modeFTS, hits: []store.Hit{hit("h", 1, 7), hit("h", 2, 2)}},
			searchState{mode: modeFTS, hits: []store.Hit{hit("o", 1, 5), hit("o", 2, 3)}},
			[]string{"h1#0:7.00", "o1#0:5.00", "o2#0:3.00", "h2#0:2.00"}},
		{"the fused lists by the fused share", modeHybrid,
			searchState{mode: modeHybrid, hits: []store.Hit{hit("h", 1, 0.032), hit("h", 2, 0.016)}},
			searchState{mode: modeHybrid, hits: []store.Hit{hit("o", 1, 0.032), hit("o", 2, 0.016)}},
			[]string{"h1#0:0.03", "o1#0:0.03", "h2#0:0.02", "o2#0:0.02"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.first.vectors = []store.Hit{hit("h", 1, 0.9)}
			tc.next.vecScore = map[hitKey]float32{{bundle: "o", concept: 1}: 0.7}
			st, err := mergeStates([]searchState{tc.first, tc.next}, rows)
			require.NoError(t, err)
			assert.Equal(t, tc.mode, st.mode)
			assert.Equal(t, tc.want, named(st.hits))
			assert.Equal(t, &home, st.stores["h"], "a hit keeps the registry's row of its database")
			assert.Equal(t, &own, st.stores["o"])
			assert.Equal(t, map[hitKey]float32{{bundle: "o", concept: 1}: 0.7}, st.vecScore, "the cosines of every database are one map")
		})
	}

	fused := searchState{mode: modeHybrid, hits: []store.Hit{hit("f", 1, 0.03)}, words: []store.Hit{hit("f", 1, 5)}, vectors: []store.Hit{hit("f", 1, 0.9)}}
	byWords := searchState{mode: modeFTS, fallback: "vector search failed: x", fallbackClass: fallbackVectorFailed,
		hits: []store.Hit{hit("w", 1, 3)}, words: []store.Hit{hit("w", 1, 3)}}
	st, err := mergeStates([]searchState{fused, byWords}, rows)
	require.NoError(t, err)
	assert.Equal(t, modeFTS, st.mode, "the vectors failed in one database: the union answers by the words")
	assert.Equal(t, []string{"f1#0:5.00", "w1#0:3.00"}, named(st.hits))
	assert.Equal(t, "vector search failed: x", st.fallback)
	assert.Equal(t, fallbackVectorFailed, st.fallbackClass)

	byVectors := searchState{mode: ModeVector, fallback: "word search failed: y", fallbackClass: fallbackWordFailed,
		hits: []store.Hit{hit("v", 1, 0.5)}, vectors: []store.Hit{hit("v", 1, 0.5)}}
	st, err = mergeStates([]searchState{fused, byVectors}, rows)
	require.NoError(t, err)
	assert.Equal(t, ModeVector, st.mode, "the words failed in one database: the union answers by the vectors")
	assert.Equal(t, []string{"f1#0:0.90", "v1#0:0.50"}, named(st.hits))
	assert.Equal(t, "word search failed: y", st.fallback)

	_, err = mergeStates([]searchState{byWords, byVectors}, rows)
	require.Error(t, err, "the vectors lost in one database and the words in another")
	assert.EqualError(t, err, "search over several databases: vector search failed: x; word search failed: y")
}

// The nearest words answer in a database whose legs found no row. In the union they stand while no database found a
// row, and the union keeps their mark; a row found anywhere sends them back to nothing, as in one database, where
// they are not asked then.
func TestTheNearestWordsStandInTheUnionWhileNoDatabaseFoundARow(t *testing.T) {
	home := store.BundleDatabase{Bundle: store.Bundle{ID: "h", Slug: "home"}}
	own := store.BundleDatabase{Database: "b_own_da1b528", Bundle: store.Bundle{ID: "o", Slug: "own"}}
	rows := []store.BundleDatabase{home, own}
	hit := func(bundle string, concept int64, score float32) store.Hit {
		return store.Hit{BundleID: bundle, ConceptID: concept, Score: score}
	}
	named := func(hits []store.Hit) []string {
		out := make([]string, 0, len(hits))
		for _, h := range hits {
			out = append(out, fmt.Sprintf("%s%d#%d:%.2f", h.BundleID, h.ConceptID, h.Ord, h.Score))
		}
		return out
	}
	nearHome := searchState{mode: modeFTS, similar: true, hits: []store.Hit{hit("h", 1, 0.67)}}
	nearOwn := searchState{mode: modeFTS, similar: true, hits: []store.Hit{hit("o", 1, 0.66)}}
	st, err := mergeStates([]searchState{nearHome, nearOwn}, rows)
	require.NoError(t, err)
	assert.Equal(t, []string{"h1#0:0.67", "o1#0:0.66"}, named(st.hits), "each database answers by its similarity")
	assert.True(t, st.similar, "the union keeps the mark")
	assert.Equal(t, &home, st.stores["h"], "a hit keeps the registry's row of its database")
	assert.Equal(t, &own, st.stores["o"])

	st, err = mergeStates([]searchState{nearHome, {mode: modeFTS}}, rows)
	require.NoError(t, err)
	assert.Equal(t, []string{"h1#0:0.67"}, named(st.hits))
	assert.True(t, st.similar, "a database that answered nothing does not unmark its neighbour's answer")

	found := searchState{mode: modeFTS, hits: []store.Hit{hit("w", 1, 7)}}
	st, err = mergeStates([]searchState{nearHome, found}, rows)
	require.NoError(t, err)
	assert.Equal(t, []string{"w1#0:7.00"}, named(st.hits), "a row the words found in a database stands alone")
	assert.False(t, st.similar, "and the answer names no fallback")

	// Two modes: the vectors failed in one database and its nearest words answered; the other found a row by its
	// vectors and none by its words. The union answers by the leg that answered everywhere — the words —, and a row
	// found anywhere sends the nearest words back to nothing: the page is empty and names no fallback.
	byVectors := searchState{mode: modeHybrid, hits: []store.Hit{hit("f", 1, 0.03)}, vectors: []store.Hit{hit("f", 1, 0.9)}}
	st, err = mergeStates([]searchState{nearHome, byVectors}, rows)
	require.NoError(t, err)
	assert.Empty(t, st.hits, "a row the vectors found in a database stands alone: nothing of the words answers")
	assert.False(t, st.similar, "and the answer names no fallback")

	// The other database found no row either: the nearest words answer, and the union of two modes keeps the mark.
	st, err = mergeStates([]searchState{nearHome, {mode: modeHybrid}}, rows)
	require.NoError(t, err)
	assert.Equal(t, []string{"h1#0:0.67"}, named(st.hits), "no database found a row: the nearest words answer")
	assert.True(t, st.similar, "and the union of two modes keeps the mark")
}

// No figure of the benchmark moves with the rule. A hit that is the first of its concept
// is never skipped — under both rules — so the distinct paths of a list stand in the
// search's own order under both, at the benchmark's limit (50) and at a smaller one.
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

// A page of eight hits holds eight files, on the server: twelve concepts of three chunks
// each, all near one query — with no limit the search answers eight hits of eight distinct
// paths and `limit: 3` answers three, on the vector leg and on the word leg. A hit's text is
// one chunk as the chunker made it.
func TestSearchPageHoldsOneChunkAConcept(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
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

// The reranker judges documents, not chunks: it is given the best chunk of each of the
// first RerankCandidates concepts. A long concept whose chunks fill the top of the vector
// order sends one chunk, and the other candidates are other concepts.
func TestSearchRerankerSeesOneChunkPerConcept(t *testing.T) {
	rr := &fakeReranker{order: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}}
	svc := quietService(t, embedtest.NewFake(store.VectorDim), Config{Reranker: rr, RerankCandidates: 20, RerankWords: true, RerankVector: true})
	writer := token(t, svc, store.ScopeWrite)
	// One long concept whose every chunk carries the query's rare word, so its
	// chunks rank ahead of the short concepts' — more than twenty of them.
	body := strings.Repeat("Деплой идёт через ansible, длинная заметка. ", 800)
	require.Greater(t, len(chunkInputs(body)), 20, "the long concept is more than twenty chunks")
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/long", "---\ntype: Note\ntitle: длинная\n---\n"+body)
	require.NoError(t, err)
	seedMany(t, svc, 30)

	res, err := svc.Search(t.Context(), token(t, svc, store.ScopeRead), &Query{Text: "деплой ansible длинная", Bundle: "kb", Limit: 5, Mode: ModeVector})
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

// picky is a provider that refuses every text carrying the marker — alone or in a batch —
// and answers the others: what a model that cannot take one text does, once the client's
// split has narrowed the batch to that one. It answers at once, so no clock is involved.
// calls holds the size of every call; off: the marker refuses nothing; cancel: the call at ends
// the caller's time.
type picky struct {
	*embedtest.Fake
	calls  []int
	off    bool
	cancel context.CancelFunc
	at     int
}

// errRefused carries no word of the text it refuses: an error names no content.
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

// One chunk the provider cannot take does not hold the queue back: the batch that carries
// it fails, the pass tries that batch one chunk at a time, stores what it takes, and leaves
// the chunk pending for the next pass, not for the rest of this one. The result counts it.
func TestIndexPassLeavesAPoisonChunkPending(t *testing.T) {
	picky := &picky{Fake: embedtest.NewFake(store.VectorDim)}
	svc, repo := newService(t, picky)
	b := poisonBundle(t, svc)

	// Batches of three: the refused chunk is in the second batch, and the
	// pass goes on to the third without coming back to it.
	pass, err := svc.IndexPass(t.Context(), 3)
	require.NoError(t, err, "a refused chunk is no failure of the pass")
	assert.Equal(t, IndexResult{Sent: 7, Embedded: 6, Failed: 1, First: errRefused, FailedPaths: []string{"b"}}, pass,
		"seven chunks handed, each once: the refused batch's three are not counted again alone")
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

	// The next pass tries it again — the steady state: the chunk is the whole batch, tried
	// once and refused once, and the pass goes on: one chunk the provider will not take ends
	// no pass, and the counters name it.
	picky.calls = nil
	pass, err = svc.IndexPass(t.Context(), 3)
	require.NoError(t, err, "a chunk refused alone is no failure of the pass")
	assert.Equal(t, IndexResult{Sent: 1, Failed: 1, First: errRefused, FailedPaths: []string{"b"}}, pass)
	assert.Equal(t, []int{1}, picky.calls, "once: the batch is that one chunk, not tried alone a second time")

	// The model takes it now: it is embedded like any other chunk.
	picky.off = true
	pass, err = svc.IndexPass(t.Context(), 3)
	require.NoError(t, err)
	assert.Equal(t, IndexResult{Sent: 1, Embedded: 1}, pass, "nothing refused, nothing to name")
	n, err = repo.CountPendingChunks(t.Context(), b.ID, "fake")
	require.NoError(t, err)
	assert.Zero(t, n)
}

// A provider that fails every text is down, and the pass ends with the batch's error — after
// the first indexProbe chunks alone, not after all of them: nothing could be stored, and every
// text alone against an endpoint that times out would cost three timeouts. The chunks stay pending.
func TestIndexPassGivesUpOnAProviderThatIsDown(t *testing.T) {
	picky := &picky{Fake: embedtest.NewFake(store.VectorDim)}
	svc, repo := newService(t, picky)
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n" + paragraph(t, "") + "\n" + paragraph(t, ""),
		fileNameB: "---\ntype: Note\ntitle: B\n---\n" + strings.Repeat(paragraph(t, "")+"\n", 12),
	})
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	down := errors.New("provider down")
	picky.Err = down

	// Fourteen chunks in batches of ten: the first batch, then eight alone, then the pass
	// gives up — the last two of the batch are not tried alone, nor is the second batch.
	pass, err := svc.IndexPass(t.Context(), 10)
	require.Error(t, err)
	require.ErrorIs(t, err, down)
	assert.Contains(t, err.Error(), "embed pending chunks")
	assert.Equal(t, IndexResult{Sent: 10, Failed: indexProbe, First: down, FailedPaths: []string{"a", "b"}}, pass,
		"the batch was handed — its texts left for the provider — and the pass gave up: the second batch never was")
	assert.Equal(t, append([]int{10}, slices.Repeat([]int{1}, indexProbe)...), picky.calls)
	n, err := repo.ListPendingChunks(t.Context(), 100, "fake")
	require.NoError(t, err)
	assert.Len(t, n, 14, "every chunk still waits")

	// Fewer chunks than the probe: every one is tried alone, and the pass ends the same way.
	picky.calls = nil
	pass, err = svc.IndexPass(t.Context(), 2)
	require.Error(t, err)
	assert.Equal(t, []int{2, 1, 1}, picky.calls, "the batch, then each of its two chunks alone")
	assert.Equal(t, IndexResult{Sent: 2, Failed: 2, First: down, FailedPaths: []string{"a"}}, pass)

	// A batch of one is that one text, tried alone already: once each. The pass goes on through the
	// fourteen — a chunk refused alone ends no step — and counts every one; a provider the breaker reads
	// as down is ended by it at the next ask, never by that branch (breaker_test.go).
	picky.calls = nil
	pass, err = svc.IndexPass(t.Context(), 1)
	require.NoError(t, err)
	assert.Equal(t, slices.Repeat([]int{1}, 14), picky.calls, "each chunk its own batch, asked once")
	assert.Equal(t, IndexResult{Sent: 14, Failed: 14, First: down, FailedPaths: []string{"a", "b"}}, pass)
}

// The caller's own time ends the pass at once: with the batch, or with a
// chunk tried alone, nothing more is asked for, and what was stored stands.
func TestIndexPassEndsWithTheCallersContext(t *testing.T) {
	picky := &picky{Fake: embedtest.NewFake(store.VectorDim)}
	svc, repo := newService(t, picky)
	b := poisonBundle(t, svc)

	ctx, cancel := context.WithCancel(t.Context())
	picky.cancel = cancel
	picky.at = 1 // the batch
	pass, err := svc.IndexPass(ctx, 7)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, IndexResult{Sent: 7}, pass, "the batch was handed, and nothing came back")
	assert.Equal(t, []int{7}, picky.calls, "the batch, and nothing alone after the caller's time ended")

	// Alone, on the way: the first chunk of the batch was stored.
	ctx, cancel = context.WithCancel(t.Context())
	t.Cleanup(cancel)
	picky.cancel = cancel
	picky.calls, picky.at = nil, 3
	pass, err = svc.IndexPass(ctx, 7)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, IndexResult{Sent: 7, Embedded: 1}, pass)
	assert.Equal(t, []int{7, 1, 1}, picky.calls, "the batch refused, one chunk alone stored, the next ended the time")
	n, err := repo.CountPendingChunks(t.Context(), b.ID, "fake")
	require.NoError(t, err)
	assert.Equal(t, 6, n, "what was stored stands")

	// A deadline that has passed is the caller's time over too: nothing is asked for.
	picky.calls = nil
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = svc.IndexPass(expired, 7)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Empty(t, picky.calls, "the provider is not asked")
}

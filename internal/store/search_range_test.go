package store

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// The created range on a search (Filter.CreatedAfter, Filter.CreatedBefore):
// what it keeps, and what it costs.

// datedBase is where a dated litter's year starts.
var datedBase = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

// datedYear is how long a dated litter's writes are spread over.
const datedYear = 365 * 24 * time.Hour

// datedAt is when concept i of n was first written: the year's share
// (7i mod n) — 7 shares no factor with a litter's size, so the shares are a
// permutation and any stretch of the year keeps its share of the ranking.
func datedAt(i, n int) time.Time {
	return datedBase.Add(datedShare((7*i)%n, n))
}

// datedShare is the share x/n of the year, as a duration. The product is
// made in whole milliseconds: in nanoseconds a year overflows — in int64 at
// 293 shares, in uint64 at 585 — and the times land where they were not put.
func datedShare(x, n int) time.Duration {
	const yearMillis = int64(datedYear / time.Millisecond)
	return time.Duration(yearMillis*int64(x)/int64(n)) * time.Millisecond
}

// datedVec is concept i's chunk vector: as near to the query unit(0) as
// (n − i) / n — no two as near, so the exact order of the litter is i
// ascending.
func datedVec(i, n int) []float32 {
	c := float32(n-i) / float32(n)
	v := make([]float32, VectorDim)
	v[0] = c
	v[1+i%(VectorDim-1)] = float32(math.Sqrt(1 - float64(c)*float64(c)))
	return v
}

// datedPath is concept i's path; datedIndex reads i back from it.
func datedPath(i int) string { return fmt.Sprintf("notes/%05d", i) }

func datedIndex(t *testing.T, path string) int {
	t.Helper()
	var i int
	_, err := fmt.Sscanf(path, "notes/%05d", &i)
	require.NoError(t, err)
	return i
}

// datedChunk is the text of every chunk of a dated litter: the same words,
// so the word search ranks them all and ties only by the path.
func datedChunk(i int) string { return "строка номер " + datedPath(i) }

// seedDated stores n concepts of the bundle, each with one chunk made by
// "m" and the chunk's text as its stored source, so the literal search
// finds a line in each. `created_at` is the test's own write: the store
// takes the time of a first write from the server's clock, which no test
// turns.
func seedDated(t *testing.T, r *Repo, b *Bundle, n int) {
	t.Helper()
	const per = 100
	for lo := 0; lo < n; lo += per {
		w := newWrite("seed_dated")
		w.Lookup("_b", helixdb.LabelBundle, "id", w.Str("_bid", b.ID))
		for i := lo; i < min(lo+per, n); i++ {
			name, path, at := fmt.Sprintf("c%d", i), datedPath(i), datedAt(i, n).UnixMilli()
			w.Bind(name, helix.G().AddN(helixdb.LabelConcept, helix.Props{
				helix.Prop(conceptKeyProp, helix.ExprVal(b.Slug+"/"+path)), helix.Prop("bundle", helix.ExprVal(b.Slug)),
				helix.Prop("bundle_id", helix.ExprVal(b.ID)), helix.Prop("path", helix.ExprVal(path)),
				helix.Prop("type", helix.ExprVal(typeNote)), helix.Prop("status", helix.ExprVal(okf.StatusStable)),
				helix.Prop("title", helix.ExprVal(path)), helix.Prop(extraVersion, helix.ExprVal(int64(1))),
				helix.Prop(propContent, helix.ExprVal(datedChunk(i))),
				helix.Prop("created_at", helix.ExprVal(at)), helix.Prop("updated_at", helix.ExprVal(at)),
			}))
			w.Bind("e"+name, helix.G().N(helix.NodeVar("_b")).AddE(helixdb.EdgeHasConcept, helix.NodeVar(name), nil))
			w.Bind("k"+name, helix.G().N(helix.NodeVar(name)).AddN(helixdb.LabelChunk, helix.Props{
				helix.Prop(chunkOrdProp, helix.ExprVal(int64(0))), helix.Prop(chunkHeadingProp, helix.ExprVal(path)),
				helix.Prop(chunkTextProp, helix.ExprVal(datedChunk(i))), helix.Prop(chunkPendingProp, helix.ExprVal(false)),
				helix.Prop("embedding", helix.F32Array(datedVec(i, n)...)), helix.Prop("embedding_model", helix.ExprVal("m")),
			}))
			w.Bind("ce"+name, helix.G().N(helix.NodeVar(name)).AddE(helixdb.EdgeHasChunk, helix.NodeVar("k"+name), nil))
		}
		mustSend(t, r, w)
	}
}

// rangeOf is the range that keeps the shares [0, to) of a litter's year: the
// share `to` opens at the instant its bound stops a millisecond short of.
func rangeOf(n, to int) (after, before time.Time) {
	return datedBase.Add(datedShare(0, n)), datedBase.Add(datedShare(to, n) - time.Millisecond)
}

// datedModes are the store's two searches over one filter.
func datedModes(ctx context.Context, r *Repo) []struct {
	name string
	run  func(f *Filter, limit int) ([]Hit, error)
} {
	return []struct {
		name string
		run  func(f *Filter, limit int) ([]Hit, error)
	}{
		{modeVector, func(f *Filter, limit int) ([]Hit, error) {
			f.EmbeddingModel = "m"
			return r.SearchVector(ctx, unit(0), f, limit)
		}},
		{"words", func(f *Filter, limit int) ([]Hit, error) {
			return r.SearchFTS(ctx, "строка номер", f, limit)
		}},
	}
}

// A created range that keeps every concept leaves the answer as it was: in
// both modes the top hits, in their order, are the search's own.
func TestARangeThatKeepsEveryConceptChangesNoHit(t *testing.T) {
	r := newRepo(t)
	kb := seedBundle(t, r, "kb")
	const concepts = 12
	seedDated(t, r, kb, concepts)
	after, before := rangeOf(concepts, concepts)
	for _, m := range datedModes(t.Context(), r) {
		for _, limit := range []int{concepts, concepts / 2} {
			plain, err := m.run(&Filter{}, limit)
			require.NoError(t, err, m.name)
			all, err := m.run(&Filter{CreatedAfter: after, CreatedBefore: before}, limit)
			require.NoError(t, err, m.name)
			require.Len(t, all, limit, "%s: limit %d", m.name, limit)
			assert.Equal(t, hitPaths(plain), hitPaths(all), "%s: limit %d: a range that keeps every concept", m.name, limit)
		}
	}
}

// A created range is a prefilter in both modes: a tenth of the year leaves
// the tenth's concepts alone as candidates — no hit outside, whatever the
// limit — one bound alone keeps its side, a range nothing was written in is
// an empty answer, and the token's restriction holds inside it.
func TestASearchIsNarrowedToTheCreatedRange(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	ops := seedBundle(t, r, slugOps)
	const concepts = 30
	seedDated(t, r, kb, concepts)
	seedDated(t, r, ops, concepts)
	after, before := rangeOf(concepts, concepts/10)
	mid := datedBase.Add(datedYear / 2)
	noneAfter := datedBase.Add(datedYear)
	// 7 × 15 is the middle share of a litter of 30: a concept first written
	// at the bound's own instant is kept — at or after.
	require.True(t, datedAt(15, concepts).Equal(mid), "the fixture: a concept on the bound's instant")
	for _, m := range datedModes(ctx, r) {
		for name, f := range map[string]Filter{
			"a tenth of the year":              {CreatedAfter: after, CreatedBefore: before},
			"written since the year's middle":  {CreatedAfter: mid},
			"written before the year's middle": {CreatedBefore: mid},
		} {
			hits, err := m.run(&f, 50)
			require.NoError(t, err, "%s: %s", m.name, name)
			require.NotEmpty(t, hits, "%s: %s", m.name, name)
			// Both modes rank the litter in the order of its paths — the
			// vectors by their distance, the words by their tie — and a
			// path's two bundles by the older concept first.
			var want []string
			for i := range concepts {
				if keptBy(i, concepts, &f) {
					want = append(want, datedPath(i), datedPath(i))
				}
			}
			got := hitPaths(hits)
			assert.Equal(t, want, got, "%s: %s: the kept concepts alone, in order", m.name, name)
			for i := 0; i < len(hits)-1; i += 2 {
				assert.Less(t, hits[i].ConceptID, hits[i+1].ConceptID, "%s: %s: a path's two bundles, the older concept first", m.name, name)
			}
			narrowed, err := m.run(&f, 1)
			require.NoError(t, err, "%s: %s", m.name, name)
			require.Len(t, narrowed, 1, "%s: %s: the limit", m.name, name)
			assert.Contains(t, want, narrowed[0].Path, "%s: %s: the limit spends itself on a kept concept", m.name, name)
			restricted, err := m.run(&Filter{CreatedAfter: after, CreatedBefore: before, BundleIDs: []string{ops.ID}}, 50)
			require.NoError(t, err, "%s: the restriction inside the range", m.name)
			require.Len(t, restricted, concepts/10, "%s: the restriction holds inside the range", m.name)
			for _, h := range restricted {
				assert.Equal(t, slugOps, h.BundleSlug, "%s: the restriction holds inside the range", m.name)
			}
		}
		hits, err := m.run(&Filter{CreatedAfter: noneAfter}, 50)
		require.NoError(t, err, m.name)
		assert.Empty(t, hits, "%s: a range nothing was written in", m.name)
	}
}

// The literal search is narrowed by the same range, as a filter of its own
// request: the walk reads the concepts in range alone, in the order of
// their keys, across its pages, and one bound alone keeps its side.
func TestALiteralSearchIsNarrowedToTheCreatedRange(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	const concepts = 300
	seedDated(t, r, kb, concepts)
	after, before := rangeOf(concepts, concepts/10)
	mid := datedBase.Add(datedYear / 2)
	q := LiteralQuery{Needle: "строка"}
	for name, f := range map[string]Filter{
		"a tenth of the year":              {CreatedAfter: after, CreatedBefore: before},
		"written since the year's middle":  {CreatedAfter: mid},
		"written before the year's middle": {CreatedBefore: mid},
		"a range nothing was written in":   {CreatedAfter: datedBase.Add(datedYear)},
	} {
		in := f
		in.BundleID = kb.ID
		var want [][2]any
		for i := range concepts {
			if keptBy(i, concepts, &f) {
				want = append(want, [2]any{datedPath(i), 1})
			}
		}
		var got [][2]any
		pos, pages := LiteralPos{}, 0
		for ; ; pages++ {
			require.Less(t, pages, len(want)/7+2, "%s: the walk ends", name)
			page, err := r.SearchLiteral(ctx, kb.Slug, q, &in, pos, 7)
			require.NoError(t, err, name)
			got = append(got, lines(page)...)
			if page.Next == nil {
				break
			}
			pos = *page.Next
		}
		assert.Equal(t, want, got, "%s: the lines of the concepts in range alone, in the order of the keys", name)
	}
}

// keptBy reports whether the filter's range keeps concept i of a litter of n.
func keptBy(i, n int, f *Filter) bool {
	at := datedAt(i, n)
	if !f.CreatedAfter.IsZero() && at.Before(f.CreatedAfter) {
		return false
	}
	if !f.CreatedBefore.IsZero() && at.After(f.CreatedBefore) {
		return false
	}
	return true
}

// The cost of the created range, on a server of the test's own (internal/
// testdb): 300 concepts and 3,000, each one chunk, a range that keeps every
// concept and one that keeps a tenth. Each figure is logged and never
// asserted — no timing a slow machine can break. One litter a test: the
// server is emptied before a test and not inside one, and two litters of the
// same paths answer a search together.
func TestCreatedRangeCostOf300Concepts(t *testing.T)  { createdRangeCost(t, 300) }
func TestCreatedRangeCostOf3000Concepts(t *testing.T) { createdRangeCost(t, 3000) }

func createdRangeCost(t *testing.T, n int) {
	t.Helper()
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	seedDated(t, r, kb, n)
	allAfter, allBefore := rangeOf(n, n)
	tenthAfter, tenthBefore := rangeOf(n, n/10)
	diagnosed := "Concept.created_at"
	before := engineQueries(ctx, t, r.client, diagnosed)
	for _, m := range datedModes(ctx, r) {
		cases := []struct {
			name  string
			f     Filter
			times []time.Duration
			hits  []Hit
		}{
			{"no range", Filter{}, nil, nil},
			{"every concept", Filter{CreatedAfter: allAfter, CreatedBefore: allBefore}, nil, nil},
			{"a tenth", Filter{CreatedAfter: tenthAfter, CreatedBefore: tenthBefore}, nil, nil},
			{"since the middle, one bound", Filter{CreatedAfter: datedBase.Add(datedYear / 2)}, nil, nil},
			{"before the middle, one bound", Filter{CreatedBefore: datedBase.Add(datedYear / 2)}, nil, nil},
		}
		// Every case is warmed before any is measured: the first reads
		// of a graph are the slow ones, and no case may pay for them alone.
		for run := -2; run < 15; run++ {
			for i := range cases {
				start := time.Now()
				hits, err := m.run(&cases[i].f, 20)
				require.NoError(t, err, "%d: %s: %s", n, m.name, cases[i].name)
				if run >= 0 {
					cases[i].times = append(cases[i].times, time.Since(start))
					cases[i].hits = hits
				}
			}
		}
		for ci := range cases {
			c := &cases[ci]
			outside, found := 0, map[int]bool{}
			exact := exactKept(n, 5, &c.f)
			for hi := range c.hits {
				i := datedIndex(t, c.hits[hi].Path)
				if !keptBy(i, n, &c.f) {
					outside++
				}
				found[i] = true
			}
			recall := 0
			for _, i := range exact {
				if found[i] {
					recall++
				}
			}
			// Of the answer's rows, how many stand where the answer
			// without the range has the same concept: 20 of 20 is the
			// search's own answer.
			same := 0
			for j := range c.hits {
				if j < len(cases[0].hits) && cases[0].hits[j].Path == c.hits[j].Path {
					same++
				}
			}
			t.Logf("n=%d %s, %s: p50 %s, p95 %s, hits outside the range %d, rows where the answer without the range has the same concept %d of %d, of the exact first five in range the answer holds %d, the answer is the exact order in range %t",
				n, m.name, c.name, pct(c.times, 50), pct(c.times, 95), outside, same, len(c.hits), recall, slices.Equal(exactKept(n, len(c.hits), &c.f), litterOf(t, c.hits)))
		}
	}
	added := engineAdded(before, engineQueries(ctx, t, r.client, diagnosed))
	t.Logf("n=%d: the diagnostics name %q: %v", n, diagnosed, added)
}

// exactKept is the exact order of a litter under the query unit(0) — i
// ascending — cut to the concepts the filter keeps, the first k.
func exactKept(n, k int, f *Filter) []int {
	var out []int
	for i := 0; i < n && len(out) < k; i++ {
		if keptBy(i, n, f) {
			out = append(out, i)
		}
	}
	return out
}

// litterOf is the answer's rows as the indexes of their concepts.
func litterOf(t *testing.T, hits []Hit) []int {
	t.Helper()
	out := make([]int, 0, len(hits))
	for i := range hits {
		out = append(out, datedIndex(t, hits[i].Path))
	}
	return out
}

// pct is a percentile of the sorted durations.
func pct(times []time.Duration, p int) time.Duration {
	slices.Sort(times)
	return times[len(times)*p/100]
}

// A lower bound with a fraction of a millisecond is taken up to the next one: the millisecond it falls in is
// before it. A whole millisecond compares with the one below, as every bound from below does.
func TestALowerBoundWithAFractionOfAMillisecondGoesUpToTheNext(t *testing.T) {
	whole := time.Date(2026, 3, 4, 5, 6, 7, 800_000_000, time.UTC)
	assert.Equal(t, whole.UnixMilli()-1, lowerBoundMs(whole), "a whole millisecond: the millisecond below")
	assert.Equal(t, whole.UnixMilli(), lowerBoundMs(whole.Add(500*time.Microsecond)), "half a millisecond more: its own millisecond is not admitted")
	assert.Equal(t, whole.UnixMilli(), lowerBoundMs(whole.Add(time.Microsecond)), "a microsecond more: the same")
}

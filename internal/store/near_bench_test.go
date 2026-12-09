package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The cost of the near edges, from the vectors the chunks already carry. A
// vector search is keyed by a parameter alone, so a concept's neighbours are
// two requests in the store: its chunks' vectors read, then sent back as the
// keys of as many searches. The figures are in docs/helixdb.md.

const (
	nearConcepts = 1500
	nearChunks   = 4
	nearSeedPage = 40
	nearEdgePage = 16 // concepts whose edges go in one request
	nearKeep     = 3  // the edges a concept keeps
	nearK        = 13 // three concepts beside the chunks' own
	nearEdge     = "NEAR"
	nearModel    = "m"
)

// nearVector is a unit vector from a fixed seed: every run asks the same
// questions.
func nearVector(seed int64) []float32 {
	rng := rand.New(rand.NewSource(seed))
	v := make([]float32, VectorDim)
	var n float64
	for i := range v {
		x := rng.NormFloat64()
		v[i] = float32(x)
		n += x * x
	}
	n = math.Sqrt(n)
	for i := range v {
		v[i] /= float32(n)
	}
	return v
}

// nearBundle stores an empty bundle, as seedBundle does for a test.
func nearBundle(b *testing.B, r *Repo, slug string) *Bundle {
	b.Helper()
	bundle := &Bundle{ID: newUUID(), Slug: slug, Title: slug, OKFVersion: "0.3", Settings: json.RawMessage(`{}`)}
	w := newWrite("seed_bundle")
	w.Bind("b", helix.G().AddN(helixdb.LabelBundle, helix.Props{
		helix.Prop("id", w.Str("_id", bundle.ID)), helix.Prop("slug", w.Str("_slug", bundle.Slug)),
		helix.Prop("title", w.Str("_title", bundle.Title)), helix.Prop("description", helix.ExprVal("")),
		helix.Prop("okf_version", w.Str("_okf", bundle.OKFVersion)), helix.Prop("settings", helix.ExprVal("{}")),
	}))
	if _, err := r.Send(context.Background(), w); err != nil {
		b.Fatal(err)
	}
	return bundle
}

// nearSeed stores nearConcepts concepts of nearChunks chunks, every chunk
// with a vector, a page of concepts a request, and answers the concepts'
// ids and the time the pages took.
func nearSeed(b *testing.B, r *Repo, bundle *Bundle) ([]int64, time.Duration) {
	b.Helper()
	ctx := context.Background()
	ids := make([]int64, 0, nearConcepts)
	start := time.Now()
	for lo := 0; lo < nearConcepts; lo += nearSeedPage {
		w := newWrite("seed_near")
		w.Lookup("_b", helixdb.LabelBundle, "id", w.Str("_bid", bundle.ID))
		for i := lo; i < lo+nearSeedPage; i++ {
			name := fmt.Sprintf("c%d", i)
			w.Bind(name, helix.G().AddN(helixdb.LabelConcept, helix.Props{
				helix.Prop(conceptKeyProp, helix.ExprVal(bundle.Slug+"/"+name)),
				helix.Prop("bundle", helix.ExprVal(bundle.Slug)),
				helix.Prop("bundle_id", helix.ExprVal(bundle.ID)),
				helix.Prop(propPath, helix.ExprVal(name)),
				helix.Prop(propType, helix.ExprVal(typeNote)),
				helix.Prop(propStatus, helix.ExprVal(okf.StatusStable)),
				helix.Prop(propTitle, helix.ExprVal(name)),
				helix.Prop(extraVersion, helix.ExprVal(int64(1))),
			}))
			w.Bind("e"+name, helix.G().N(helix.NodeVar("_b")).AddE(helixdb.EdgeHasConcept, helix.NodeVar(name), nil))
			for o := range nearChunks {
				chunk := fmt.Sprintf("k%d_%d", i, o)
				w.Bind(chunk, helix.G().N(helix.NodeVar(name)).AddN(helixdb.LabelChunk, helix.Props{
					helix.Prop(chunkOrdProp, helix.ExprVal(int64(o))),
					helix.Prop(chunkHeadingProp, helix.ExprVal("H")),
					helix.Prop(chunkTextProp, helix.ExprVal("t")),
					helix.Prop(chunkPendingProp, helix.ExprVal(false)),
					helix.Prop("embedding", helix.F32Array(nearVector(int64(i*nearChunks+o))...)),
					helix.Prop("embedding_model", helix.ExprVal(nearModel)),
				}))
				w.Bind("e"+chunk, helix.G().N(helix.NodeVar(name)).AddE(helixdb.EdgeHasChunk, helix.NodeVar(chunk), nil))
			}
		}
		ans, err := r.Send(ctx, w)
		if err != nil {
			b.Fatal(err)
		}
		for i := lo; i < lo+nearSeedPage; i++ {
			id, ok := ans.ID(fmt.Sprintf("c%d", i))
			if !ok {
				b.Fatalf("concept %d: no id in the answer", i)
			}
			ids = append(ids, id)
		}
	}
	return ids, time.Since(start)
}

// nearVectorsOf reads a concept's chunks' vectors: one request. The answer's
// bytes are returned with them: the vectors cross the client, not the service.
func nearVectorsOf(ctx context.Context, r *Repo, concept int64) (vecs [][]float32, size int, err error) {
	q := helix.ReadQuery("near_vectors")
	q.VarAs("chunks", helix.G().N(helix.NodeIDs(uint64(concept))).Out(helixdb.EdgeHasChunk).ValueMap("embedding"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("chunks"), &out); err != nil {
		return nil, 0, err
	}
	rows, err := Rows(out["chunks"])
	if err != nil {
		return nil, 0, err
	}
	for i := range rows {
		vecs = append(vecs, rows[i].Vec("embedding"))
	}
	return vecs, len(out["chunks"]), rowErr(rows)
}

// nearSearch is one request of as many searches as vectors, each keyed by
// its own parameter over the bundle's chunks with a vector of the model; it
// answers the request and the names of the searches' answers.
func nearSearch(bundleID string, vecs [][]float32) (*helix.ReadQueryBuilder, []string) {
	q := helix.ReadQuery("near_search")
	k := q.ParamI64("k", int64(nearK))
	of := helix.SourceEq("bundle_id", q.ParamString("_b", bundleID))
	model := q.ParamString("model", nearModel)
	chunks := func() *helix.Traversal {
		return helix.G().NWithLabelWhere(helixdb.LabelConcept, of).
			Where(helix.PredIsIn(propStatus, currentStatuses)).
			Out(helixdb.EdgeHasChunk).
			Where(helix.PredAnd(helix.PredIsNotNull("embedding"), helix.PredEq("embedding_model", model)))
	}
	names := make([]string, 0, len(vecs))
	for i, v := range vecs {
		name := fmt.Sprintf("hits%d", i)
		names = append(names, name)
		q.VarAs(name, chunks().VectorSearchNodesWithin(helixdb.LabelChunk, "embedding",
			q.ParamArray(fmt.Sprintf("vec%d", i), v, helix.ParamTypeF32()), k).
			Bind("hit").In(helixdb.EdgeHasChunk).
			ProjectBindings(
				helix.ProjectNamedBinding("hit", "$distance", "score"),
				helix.ProjectCurrentBinding(propID, "concept_id"),
				helix.ProjectCurrentBinding(propPath, propPath)))
	}
	return q, names
}

// nearCentroid is the mean of the vectors, made a unit vector: one search
// a concept asks by its middle instead of by each chunk.
func nearCentroid(vecs [][]float32) []float32 {
	mean := make([]float64, VectorDim)
	for _, v := range vecs {
		for i, x := range v {
			mean[i] += float64(x)
		}
	}
	var n float64
	for i := range mean {
		n += mean[i] * mean[i]
	}
	n = math.Sqrt(n)
	out := make([]float32, VectorDim)
	for i := range out {
		out[i] = float32(mean[i] / n)
	}
	return out
}

// nearPercentiles answers p50 and p95 of the durations, in milliseconds.
func nearPercentiles(ds []time.Duration) (p50, p95 float64) {
	slices.Sort(ds)
	at := func(p float64) float64 { return float64(ds[int(p*float64(len(ds)-1))].Microseconds()) / 1000 }
	return at(0.50), at(0.95)
}

// nearTime goes once through every concept: the vectors read, then what ask
// makes of them; it logs the time a concept, the time 1,000 concepts and the
// bytes of the answers.
func nearTime(b *testing.B, r *Repo, bundle *Bundle, ids []int64, arm string, ask func(bundleID string, vecs [][]float32) (*helix.ReadQueryBuilder, []string)) {
	b.Helper()
	ctx := context.Background()
	per := make([]time.Duration, 0, len(ids))
	var vectorBytes, answerBytes int
	for _, id := range ids {
		start := time.Now()
		vecs, size, err := nearVectorsOf(ctx, r, id)
		if err != nil {
			b.Fatal(err)
		}
		vectorBytes += size
		q, names := ask(bundle.ID, vecs)
		var out map[string]json.RawMessage
		if err := r.read(ctx, q.Returning(names...), &out); err != nil {
			b.Fatal(err)
		}
		for _, n := range names {
			answerBytes += len(out[n])
		}
		per = append(per, time.Since(start))
	}
	var total time.Duration
	for _, d := range per {
		total += d
	}
	p50, p95 := nearPercentiles(per)
	b.Logf("%s: a concept p50 %.1f ms, p95 %.1f ms; %.1f s per 1,000 concepts; the vectors' answer %.0f bytes, the search's %.0f bytes a concept",
		arm, p50, p95, total.Seconds()*1000/float64(len(ids)), float64(vectorBytes)/float64(len(ids)), float64(answerBytes)/float64(len(ids)))
}

// nearEdges writes three NEAR edges a concept, a page of concepts' in a
// request, every page unawaited but the last; it answers the pages' time
// and the last write's.
func nearEdges(b *testing.B, r *Repo, ids []int64) (pages, last time.Duration) {
	b.Helper()
	ctx := context.Background()
	start := time.Now()
	for lo := 0; lo < nearConcepts; lo += nearEdgePage {
		hi := min(lo+nearEdgePage, nearConcepts)
		w := newWrite("near_edges")
		for i := lo; i < hi; i++ {
			source := fmt.Sprintf("f%d", i)
			w.Bind(source, ByID(w.I64s("_"+source, []int64{ids[i]})))
			for j := range nearKeep {
				name := fmt.Sprintf("t%d_%d", i, j)
				w.Bind(name, ByID(w.I64s("_"+name, []int64{ids[(i*7+j+1)%nearConcepts]})))
				w.Edge("e"+name, source, source, nearEdge, name, helix.Props{
					helix.Prop("score", w.F64("_s"+name, 0.5+float64((i+j)%7)/10)),
					helix.Prop("embedding_model", w.Str("_m"+name, nearModel)),
				})
			}
		}
		var err error
		if hi == nearConcepts {
			written := time.Now()
			_, err = r.Send(ctx, w)
			last = time.Since(written)
		} else {
			_, err = r.Send(ctx, w, Unawaited())
		}
		if err != nil {
			b.Fatal(err)
		}
	}
	return time.Since(start) - last, last
}

// nearGraph is the bundle graph's request with, or without, the near edges
// as a fifth answer: its time, the bytes of its answers and how many edges
// it answered.
func nearGraph(ctx context.Context, r *Repo, bundleID string, withNear bool) (took time.Duration, size, edges int, err error) {
	q := helix.ReadQuery("bundle_graph")
	ofBundle := helix.SourceEq("bundle_id", q.ParamString("_bundle", bundleID))
	under := func() *helix.Traversal {
		return helix.G().NWithLabelWhere(helixdb.LabelConcept, ofBundle)
	}
	q.VarAs("concepts", under().ValueMap(graphProps...))
	q.VarAs("edges", under().OutE(helixdb.EdgeLinks).ValueMap("$from", "$to", propKind))
	q.VarAs("chunks", under().Out(helixdb.EdgeHasChunk).In(helixdb.EdgeHasChunk).GroupCount(propPath))
	q.VarAs("waiting", helix.G().NWithLabelWhere(helixdb.LabelEpisode,
		helix.SourceAnd(ofBundle, helix.SourceEq("pending", true))).Out(helixdb.EdgeCites).GroupCount(propPath))
	names := []string{"concepts", "edges", "chunks", "waiting"}
	if withNear {
		q.VarAs("near", under().OutE(nearEdge).ValueMap("$from", "$to", "score"))
		names = append(names, "near")
	}
	start := time.Now()
	var out map[string]json.RawMessage
	if err = r.read(ctx, q.Returning(names...), &out); err != nil {
		return 0, 0, 0, err
	}
	took = time.Since(start)
	for _, n := range names {
		size += len(out[n])
	}
	if withNear {
		rows, err := Rows(out["near"])
		if err != nil {
			return 0, 0, 0, err
		}
		edges = len(rows)
	}
	return took, size, edges, nil
}

// BenchmarkNearEdges is the cost of the near edges on a bundle of 1,500
// concepts and 6,000 chunks, every chunk with a vector of 1024 dimensions:
// a concept's neighbours by each of its chunks in one request, by a request
// a chunk, and by its middle; 4,500 edges written in unawaited pages under
// one awaited write; the bundle graph with them beside without. Run by
// `-bench` alone: nothing here asserts a time.
//
//	go test ./internal/store/ -run '^$' -bench NearEdges -benchtime 1x -v
func BenchmarkNearEdges(b *testing.B) {
	ctx := context.Background()
	r := NewDim(testdb.NewDim(b, VectorDim), VectorDim)
	bundle := nearBundle(b, r, "near")
	ids, seeded := nearSeed(b, r, bundle)
	b.Logf("written: %d concepts, %d chunks, in %s", nearConcepts, nearConcepts*nearChunks, seeded.Round(time.Millisecond))

	// The engine's index takes the pages in the background: wait until a
	// search answers every hit it is asked for.
	indexed := false
	for poll := range 60 {
		q, names := nearSearch(bundle.ID, [][]float32{nearVector(0)})
		whole := q.ParamArray("any", nearVector(0), helix.ParamTypeF32())
		anyK := q.ParamI64("any_k", int64(nearK))
		q.VarAs("whole", helix.G().NWithLabel(helixdb.LabelChunk).
			VectorSearchNodesWithin(helixdb.LabelChunk, "embedding", whole, anyK).ValueMap(propID))
		var out map[string]json.RawMessage
		if err := r.read(ctx, q.Returning(append(names, "whole")...), &out); err != nil {
			b.Fatal(err)
		}
		rows, err := Rows(out[names[0]])
		all, allErr := Rows(out["whole"])
		if poll%15 == 0 {
			b.Logf("poll %d: the bundle's search %d bytes, %d rows, %v; the whole index %d rows, %v", poll, len(out[names[0]]), len(rows), err, len(all), allErr)
		}
		if err == nil && len(rows) == nearK {
			indexed = true
			break
		}
		time.Sleep(time.Second)
	}
	if !indexed {
		b.Fatal("the index did not take the pages in a minute")
	}

	each := func(bundleID string, vecs [][]float32) (*helix.ReadQueryBuilder, []string) {
		return nearSearch(bundleID, vecs)
	}
	nearTime(b, r, bundle, ids, "each chunk's search in one request", each)
	one := func(bundleID string, vecs [][]float32) (*helix.ReadQueryBuilder, []string) {
		return nearSearch(bundleID, vecs[:1])
	}
	nearTime(b, r, bundle, ids, "the first chunk's search alone", one)
	middle := func(bundleID string, vecs [][]float32) (*helix.ReadQueryBuilder, []string) {
		return nearSearch(bundleID, [][]float32{nearCentroid(vecs)})
	}
	nearTime(b, r, bundle, ids, "one search by the mean of the chunks", middle)

	pages, last := nearEdges(b, r, ids)
	b.Logf("4,500 NEAR edges, %d concepts' a request: the unawaited pages %s, the awaited write %s",
		nearEdgePage, pages.Round(time.Millisecond), last.Round(time.Millisecond))

	for _, arm := range []struct {
		name     string
		withNear bool
	}{{"the four answers", false}, {"with the near edges, five", true}} {
		var took time.Duration
		var size, edges int
		for range 11 {
			t, s, e, err := nearGraph(ctx, r, bundle.ID, arm.withNear)
			if err != nil {
				b.Fatal(err)
			}
			took, size, edges = t, s, e
		}
		b.Logf("the bundle graph, %s: %s, %d bytes, %d near edges answered", arm.name, took.Round(time.Millisecond), size, edges)
	}
}

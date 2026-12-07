package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The indexer's walks at depth (queue step H1e; the depth table is the
// queue's report H1e.md). A benchmark is not a test: nothing here asserts a
// time, and the suite runs none of it — only `-bench` does.
//
//	go test ./internal/store/ -run '^$' -bench H1PendingPage -benchtime 1x -v
//	go test ./internal/store/ -run '^$' -bench H1EmbedLanes -benchtime 1x -v
const (
	// h1Page is the indexer's page: what a pass lists at a time.
	h1Page = 64
	// h1Concept is how many chunks one seeded concept has.
	h1Concept = 6
	// h1Samples is how many times a call is made for its p50 — five when
	// one call is long.
	h1Samples = 21
	// h1Long is a call long enough that fewer samples are taken of it.
	h1Long = 500 * time.Millisecond
	// h1Passes is how many walks of the whole listing are timed.
	h1Passes = 3
)

// h1WriteChunks is the store's own write of a concept of n chunks, at take:
// a write gives every chunk pending.
func h1WriteChunks(ctx context.Context, r *Repo, bundleID, path string, n, take int) (UpsertConceptResult, error) {
	in := make([]ChunkInput, n)
	for i := range in {
		in[i] = ChunkInput{Ord: i, Heading: path, Text: fmt.Sprintf("the text of chunk %d in %s, take %d", i, path, take)}
	}
	return r.UpsertConceptIf(ctx, concept(bundleID, path, fmt.Sprintf("the body of %s, take %d", path, take)), "bench", WriteOptions{Chunks: in})
}

// h1Time makes call until enough samples of it are taken — prepare (nil:
// none) runs before every sample, outside the time — and answers the call's
// p50 and p95 in milliseconds, and prepare's p50 (zero without one).
func h1Time(b *testing.B, prepare, call func() error) (p50, p95, prepared float64) {
	b.Helper()
	took := make([]time.Duration, 0, h1Samples)
	before := make([]time.Duration, 0, h1Samples)
	for len(took) < h1Samples {
		t0 := time.Now()
		var err error
		if prepare != nil {
			err = prepare()
		}
		before = append(before, time.Since(t0))
		t0 = time.Now()
		err = errors.Join(err, call())
		took = append(took, time.Since(t0))
		if err != nil {
			b.Fatal(err)
		}
		if took[len(took)-1] > h1Long && len(took) >= 5 {
			// A long call: five samples say what twenty-one would.
			break
		}
	}
	slices.Sort(took)
	slices.Sort(before)
	at := func(all []time.Duration, p float64) float64 {
		return float64(all[int(math.Round(p*float64(len(all)-1)))].Microseconds()) / 1000
	}
	return at(took, 0.50), at(took, 0.95), at(before, 0.50)
}

// h1Walk lists the pending chunks page by page from after, as a pass does,
// and gives each page to visit (nil: nothing is done with them). It answers
// how many pages and chunks were listed and how long the walk took.
func h1Walk(ctx context.Context, r *Repo, after ChunkKey, visit func([]PendingChunk) error) (pages, listed int, took time.Duration, err error) {
	t0 := time.Now()
	for {
		page, err := r.ListPendingChunksAfter(ctx, h1Page, "m", after)
		if err != nil {
			return pages, listed, time.Since(t0), err
		}
		pages++
		listed += len(page)
		for i := range page {
			after = ChunkKey{page[i].ConceptID, page[i].Ord}
		}
		if visit != nil {
			if err := visit(page); err != nil {
				return pages, listed, time.Since(t0), err
			}
		}
		if len(page) < h1Page {
			return pages, listed, time.Since(t0), nil
		}
	}
}

// h1Store is what the service does with a page it embedded: the vectors of
// its chunks, per concept, under the concept's version.
func h1Store(ctx context.Context, r *Repo, page []PendingChunk) error {
	by := map[int64][]int{}
	version := map[int64]int{}
	for i := range page {
		by[page[i].ConceptID] = append(by[page[i].ConceptID], page[i].Ord)
		version[page[i].ConceptID] = page[i].Version
	}
	for id, ords := range by {
		n, err := r.SetChunkEmbeddings(ctx, id, version[id], "m", ords, unitsOf(len(ords)))
		if err != nil {
			return err
		}
		if n != len(ords) {
			return fmt.Errorf("stored %d vectors for %d chunks", n, len(ords))
		}
	}
	return nil
}

// h1Unadopt puts the marker of the adoption to another model, as a switch
// of the configured model leaves it: the next listing adopts its model
// again, walking every concept.
func h1Unadopt(ctx context.Context, r *Repo) error {
	w := newWrite("adopt_embedding_model")
	name := w.Str("name", embeddingModelMarker)
	m := w.Str("model", "none")
	w.Lookup("mk", helixdb.LabelMeta, "name", embeddingModelMarker)
	w.Unless("new_marker", "mk", helix.G().AddN(helixdb.LabelMeta, helix.Props{helix.Prop("name", name), helix.Prop("model", m)}))
	w.Set("set_marker", "mk", "mk", helix.Props{helix.Prop("model", m)})
	_, err := r.Send(ctx, w)
	return err
}

// h1Seed writes p pending chunks — concepts of h1Concept chunks, by the
// store's own write — into a bundle of its own, and gives the bundle's id.
func h1Seed(b *testing.B, r *Repo, p int) string {
	b.Helper()
	ctx := context.Background()
	bun, err := r.UpsertBundle(ctx, "h1-bench", "h1-bench", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	t0 := time.Now()
	for i := range (p + h1Concept - 1) / h1Concept {
		if _, err := h1WriteChunks(ctx, r, bun.ID, fmt.Sprintf("notes/%05d", i), min(h1Concept, p-i*h1Concept), 0); err != nil {
			b.Fatal(err)
		}
	}
	b.Logf("P=%d: %d concepts written in %s", p, (p+h1Concept-1)/h1Concept, time.Since(t0).Round(time.Millisecond))
	// The first listing adopts the model: its marker is written before
	// anything is timed.
	if _, err := r.ListPendingChunks(ctx, 1, "m"); err != nil {
		b.Fatal(err)
	}
	return bun.ID
}

// BenchmarkH1EmbedLanes is SetChunkEmbeddings on a concept of 3 and of 300
// chunks: one lane an ord, each lane walking the concept's HAS_CHUNK edges.
// A concept is written again before every call, so its chunks are pending —
// the concept's write is in every sample. It runs before H1PendingPage: a
// server whose graph holds 20,000 chunks cannot be emptied by one statement
// (`query live buffers exceed the memory budget`), and the page benchmark
// is the last to use its server.
func BenchmarkH1EmbedLanes(b *testing.B) {
	ctx := context.Background()
	r := New(testdb.New(b))
	bun, err := r.UpsertBundle(ctx, "h1-bench", "h1-bench", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct{ chunks, ords int }{{3, 3}, {300, 6}, {300, 64}, {300, 200}, {300, 300}} {
		path := fmt.Sprintf("notes/c%d", tc.chunks)
		take := 0
		var res UpsertConceptResult
		p50, p95, written := h1Time(b, func() error {
			take++
			var err error
			res, err = h1WriteChunks(ctx, r, bun.ID, path, tc.chunks, take)
			return err
		}, func() error {
			n, err := r.SetChunkEmbeddings(ctx, res.ID, res.Version, "m", ordsOf(tc.ords), unitsOf(tc.ords))
			if err != nil {
				return err
			}
			if n != tc.ords {
				return fmt.Errorf("stored %d vectors for %d ords", n, tc.ords)
			}
			return nil
		})
		b.Logf("a concept of %d chunks, %d ords: p50 %.1f ms, p95 %.1f ms (the concept's own write before each sample: p50 %.1f ms)", tc.chunks, tc.ords, p50, p95, written)
	}
}

// BenchmarkH1PendingPage is the indexer's page — ListPendingChunksAfter, in
// pages of 64 — at depth over P pending chunks: its p50 at depth 0, P/2, the
// last full page and past the end; the whole listing walked read-only, page
// by page; one pass as the service runs it, the vectors of each page stored
// before the next is listed; the steady state, a few chunks pending among
// them all; the model-adopt pass over the concepts; and the server's
// diagnostics for its queries.
func BenchmarkH1PendingPage(b *testing.B) {
	for _, p := range []int{2000, 20000} {
		b.Run("P="+strconv.Itoa(p), func(b *testing.B) {
			ctx := context.Background()
			c := testdb.New(b)
			r := New(c)
			bundleID := h1Seed(b, r, p)

			// The cursors, from a first walk: after d chunks the cursor is
			// the d-th one's.
			want := map[int]bool{0: true, p / 2: true, p - h1Page: true, p: true}
			keys := map[int]ChunkKey{0: {}}
			seen := 0
			pages, listed, first, err := h1Walk(ctx, r, ChunkKey{}, func(page []PendingChunk) error {
				for i := range page {
					seen++
					if want[seen] {
						keys[seen] = ChunkKey{page[i].ConceptID, page[i].Ord}
					}
				}
				return nil
			})
			if err != nil {
				b.Fatal(err)
			}
			if listed != p || len(keys) != len(want) {
				b.Fatalf("the walk listed %d chunks and found %d of %d cursors", listed, len(keys), len(want))
			}
			passes := make([]time.Duration, 1, h1Passes)
			passes[0] = first
			for range h1Passes - 1 {
				_, _, took, err := h1Walk(ctx, r, ChunkKey{}, nil)
				if err != nil {
					b.Fatal(err)
				}
				passes = append(passes, took)
			}
			slices.Sort(passes)
			b.Logf("P=%d: the listing walked read-only, %d pages in %d chunks: %s a walk (the median of %d)", p, pages, listed, passes[len(passes)/2].Round(time.Millisecond), len(passes))
			for _, depth := range []int{0, p / 2, p - h1Page, p} {
				p50, p95, _ := h1Time(b, nil, func() error {
					_, err := r.ListPendingChunksAfter(ctx, h1Page, "m", keys[depth])
					return err
				})
				b.Logf("P=%d: a page of %d at depth %d: p50 %.1f ms, p95 %.1f ms", p, h1Page, depth, p50, p95)
			}

			// One pass as the service runs it: each page's vectors are
			// stored before the next page is listed.
			t0 := time.Now()
			pages, listed, _, err = h1Walk(ctx, r, ChunkKey{}, func(page []PendingChunk) error { return h1Store(ctx, r, page) })
			if err != nil {
				b.Fatal(err)
			}
			b.Logf("P=%d: one pass as the service runs it, %d pages, %d chunks: %s", p, pages, listed, time.Since(t0).Round(time.Millisecond))

			// The steady state: the newest chunks pending among many that
			// are not — the page a pass starts with, between two imports.
			for i := range h1Page/h1Concept + 1 {
				if _, err := h1WriteChunks(ctx, r, bundleID, fmt.Sprintf("notes/new-%02d", i), h1Concept, 0); err != nil {
					b.Fatal(err)
				}
			}
			p50, p95, _ := h1Time(b, nil, func() error {
				_, err := r.ListPendingChunksAfter(ctx, h1Page, "m", ChunkKey{})
				return err
			})
			b.Logf("P=%d: the steady state, %d chunks pending among them all: the first page p50 %.1f ms, p95 %.1f ms", p, (h1Page/h1Concept+1)*h1Concept, p50, p95)

			// The model-adopt pass over the concepts: the marker names another
			// model, so every page of concepts is walked to the end of the
			// label on the `key` range, and no chunk is stale (every vector
			// names the model) — the walk alone, without a chunk to flag.
			var reset float64
			p50, p95, reset = h1Time(b, func() error { return h1Unadopt(ctx, r) }, func() error { return r.adoptModel(ctx, "m") })
			b.Logf("P=%d: the adopt pass over the concepts, nothing stale: p50 %.1f ms, p95 %.1f ms (the marker put to another model before each sample: p50 %.1f ms)", p, p50, p95, reset)
			checks, err := c.Diagnostics(ctx)
			if err != nil {
				b.Fatal(err)
			}
			for _, check := range checks {
				if check.Category == categoryQueries {
					b.Logf("diagnostics %s [%s]: %s", check.ID, check.Status, check.Detail)
				}
			}
		})
	}
}

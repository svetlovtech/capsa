package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// BenchmarkX1CallCost is the cost of one call to the store — a page read, a
// write awaited, a write unawaited, a vector search and a word search — each
// with its p50 and p95 in milliseconds beside the mean
// (docs/benchmark.md, "The cost of one call at the store").
//
// The graph is testdb's — empty, every index built — unless X1_HELIX_URL names
// a server: then the reads run over that server's graph as it is (X1_BUNDLE
// is the slug of the bundle the product imported, X1_EMBED_MODEL the model
// its chunks name), and the writes stay inside a bundle of the benchmark's
// own, x1-bench, which it leaves behind. The unawaited write is the query
// log's row — the one write the product sends without waiting for the log
// (internal/service/search.go) — and its awaited twin is the same request
// awaited. A benchmark is not a test: nothing here asserts a time.
//
//	go test ./internal/store/ -run '^$' -bench X1CallCost -benchtime 200x
func BenchmarkX1CallCost(b *testing.B) {
	ctx := context.Background()
	r := New(testdb.New(b))
	seed := os.Getenv("X1_BUNDLE")
	if raw := os.Getenv("X1_HELIX_URL"); raw != "" {
		c, err := helixdb.New(raw)
		if err != nil {
			b.Fatal(err)
		}
		r = New(c)
	} else {
		seed = "x1-seed"
	}
	if os.Getenv("X1_FTS_NORM") == "1" {
		// The word search's opt-in normalisation (CAPSA_FTS_NORM=1): the
		// `search-fts` row is then the normalised search over a server whose
		// graph carries `text_norm`.
		r.SetNormalisedWords(true)
	}
	bun, err := r.UpsertBundle(ctx, "x1-bench", "x1-bench", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	sown, err := r.UpsertBundle(ctx, seed, seed, "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	if os.Getenv("X1_HELIX_URL") == "" {
		for i := range 100 {
			path := fmt.Sprintf("notes/%04d", i)
			if _, err := r.UpsertConcept(ctx, concept(sown.ID, path, fmt.Sprintf("the body of note %d", i)), "bench"); err != nil {
				b.Fatal(err)
			}
		}
	}
	query := make([]float32, VectorDim)
	for i := range query {
		query[i] = float32(i%7)/10 + 0.01
	}
	vectors := &Filter{BundleID: sown.ID, EmbeddingModel: os.Getenv("X1_EMBED_MODEL")}
	words := &Filter{BundleID: sown.ID}
	if os.Getenv("X1_HELIX_URL") != "" {
		// What the named server holds, as counts: a search that returns
		// nothing measures an empty traversal, not the corpus.
		page, err := r.ListConceptsPage(ctx, seed, "", "", 20, false)
		if err != nil {
			b.Fatal(err)
		}
		hits, err := r.SearchVector(ctx, query, vectors, 50)
		if err != nil {
			b.Fatal(err)
		}
		matched, err := r.SearchFTS(ctx, "runbook retry timeout", words, 50)
		if err != nil {
			b.Fatal(err)
		}
		b.Logf("the named server: a page of %d rows; the vector search returns %d chunks, the word search %d", len(page), len(hits), len(matched))
	}
	logRow := func(opts ...SendOption) error {
		return r.QueryLog(ctx, "", "bench", "probe", bun.ID, modeVector, time.Millisecond, 0, nil, nil, opts...)
	}
	cost := func(name string, call func(i int) error) {
		b.Run(name, func(b *testing.B) {
			took := make([]time.Duration, 0, b.N)
			for i := range b.N {
				t0 := time.Now()
				err := call(i)
				took = append(took, time.Since(t0))
				if err != nil {
					b.Fatal(err)
				}
			}
			slices.Sort(took)
			at := func(p float64) float64 {
				return float64(took[int(math.Round(p*float64(len(took)-1)))].Microseconds()) / 1000
			}
			b.ReportMetric(at(0.50), "p50-ms")
			b.ReportMetric(at(0.95), "p95-ms")
		})
	}
	cost(shapePage, func(int) error {
		_, err := r.ListConceptsPage(ctx, seed, "", "", 20, false)
		return err
	})
	cost("write-awaited", func(i int) error {
		_, err := r.UpsertConcept(ctx, concept(bun.ID, fmt.Sprintf("probe/%05d", i), "the body of a probe"), "bench")
		return err
	})
	cost("querylog-awaited", func(int) error { return logRow() })
	cost("querylog-unawaited", func(int) error { return logRow(Unawaited()) })
	cost("search-vector", func(int) error {
		_, err := r.SearchVector(ctx, query, vectors, 50)
		return err
	})
	cost("search-fts", func(int) error {
		_, err := r.SearchFTS(ctx, "runbook retry timeout", words, 50)
		return err
	})
}

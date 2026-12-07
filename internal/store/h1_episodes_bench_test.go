package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The episodes' page after a model switch, at size (queue step H1k; the
// numbers are the queue's report H1k.md). A benchmark is not a test: nothing
// here asserts a time, and the suite runs none of it — only `-bench` does.
// It is run alone: a server whose graph holds 20,000 episodes cannot be
// emptied by one statement.
//
//	go test ./internal/store/ -run '^$' -bench H1EpisodePage -benchtime 1x -v
const (
	// h1MadeBy is the model that made the seeded vectors; h1SwitchedTo is
	// the model the configuration names after a switch.
	h1MadeBy     = "m"
	h1SwitchedTo = "m2"
)

// h1SeedEpisodes writes p embedded waiting episodes into a bundle of their
// own — the store's own InsertEpisode, their vectors by SetEpisodeEmbeddings
// a request of episodeVectorChunk — all made by model, and gives the
// bundle's id. No model is adopted there: the first listing after the
// switch finds no marker and walks, as every installation did while nothing
// wrote it.
func h1SeedEpisodes(b *testing.B, r *Repo, p int, model string) string {
	b.Helper()
	ctx := context.Background()
	bun, err := r.UpsertBundle(ctx, "h1-episodes", "h1-episodes", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	t0 := time.Now()
	ids := make([]int64, 0, episodeVectorChunk)
	store := func() {
		if len(ids) == 0 {
			return
		}
		if err := r.SetEpisodeEmbeddings(ctx, ids, model, unitsOf(len(ids))); err != nil {
			b.Fatal(err)
		}
		ids = ids[:0]
	}
	for i := range p {
		id, err := r.InsertEpisode(ctx, bun.ID, fmt.Sprintf("note %d of the bench", i), "bench", nil)
		if err != nil {
			b.Fatal(err)
		}
		ids = append(ids, id)
		if len(ids) == episodeVectorChunk {
			store()
		}
	}
	store()
	b.Logf("P=%d: %d episodes written and embedded in %s", p, p, time.Since(t0).Round(time.Millisecond))
	return bun.ID
}

// BenchmarkH1EpisodePage is the embedding pass's page — ListUnembeddedEpisodes
// in pages of 64 — over P embedded waiting episodes: with the model that
// made their vectors (nothing is stale: the steady state, one request), and
// after a switch (every vector is another model's) twice — with no marker,
// the walk every installation took while nothing wrote it; and once a chunk
// page adopted the model that made the vectors, which writes the marker
// naming the model it replaced: the page through the index — in the bundle's
// scope and in every bundle's; and the server's diagnostics.
func BenchmarkH1EpisodePage(b *testing.B) {
	for _, p := range []int{2000, 20000} {
		b.Run("P="+strconv.Itoa(p), func(b *testing.B) {
			ctx := context.Background()
			c := testdb.New(b)
			r := New(c)
			bundleID := h1SeedEpisodes(b, r, p, h1MadeBy)
			page := func(scope, model string) func() error {
				return func() error {
					got, err := r.ListUnembeddedEpisodes(ctx, scope, model, h1Page)
					if err != nil {
						return err
					}
					switch {
					case model == h1MadeBy && len(got) != 0:
						return fmt.Errorf("%d episodes wait for the model that made them", len(got))
					case model != h1MadeBy && len(got) != min(h1Page, p):
						return fmt.Errorf("%d stale episodes in a page of %d", len(got), h1Page)
					}
					return nil
				}
			}
			p50, p95, _ := h1Time(b, nil, page(bundleID, h1MadeBy))
			b.Logf("P=%d: before a switch, the page of %d in the bundle: p50 %.1f ms, p95 %.1f ms", p, h1Page, p50, p95)
			p50, p95, _ = h1Time(b, nil, page(bundleID, h1SwitchedTo))
			b.Logf("P=%d: after a switch with no marker (the walk), the page of %d in the bundle: p50 %.1f ms, p95 %.1f ms", p, h1Page, p50, p95)
			p50, p95, _ = h1Time(b, nil, page("", h1SwitchedTo))
			b.Logf("P=%d: after a switch with no marker (the walk), the page of %d in every bundle: p50 %.1f ms, p95 %.1f ms", p, h1Page, p50, p95)

			// The installation adopted the model that made the vectors: a
			// chunk page with it writes the marker of the adoption.
			if _, err := r.ListPendingChunksAfter(ctx, 1, h1MadeBy, ChunkKey{}); err != nil {
				b.Fatal(err)
			}
			p50, p95, _ = h1Time(b, nil, page(bundleID, h1SwitchedTo))
			b.Logf("P=%d: after a switch with the marker written (the index), the page of %d in the bundle: p50 %.1f ms, p95 %.1f ms", p, h1Page, p50, p95)
			p50, p95, _ = h1Time(b, nil, page("", h1SwitchedTo))
			b.Logf("P=%d: after a switch with the marker written (the index), the page of %d in every bundle: p50 %.1f ms, p95 %.1f ms", p, h1Page, p50, p95)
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

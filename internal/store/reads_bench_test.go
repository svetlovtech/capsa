package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/internal/usage"
)

// The listing by use, measured: one bundle of 1,000 and one of 5,000 concepts, every one with a
// read (a figure by its place among a hundred, so the order and the filters have work), in three
// asks — the most answered first, the never-returned, and the bundle's two counts. One read with one
// bound and no index: a page of the bundle's concepts with their properties at a time, ordered in
// the process.
// Every request is seen by a transport of the benchmark's own, so a count is a fact of the
// requests and not a time on a shared host. A benchmark is not a test: nothing here asserts, and
// the suite runs none of it — only `-bench` does.
//
//	go test ./internal/store/ -run '^$' -bench ListingByUse -benchtime 1x -v
//
// On a server of its own (a fresh test binary).
func BenchmarkListingByUse(b *testing.B) {
	for _, n := range []int{1000, 5000} {
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			ctx := context.Background()
			slug := fmt.Sprintf("use%d", n)
			r, wire := wiredRepo(b, testdb.New(b))
			bun, err := r.UpsertBundle(ctx, slug, slug, "", "0.3", json.RawMessage(`{}`))
			if err != nil {
				b.Fatal(err)
			}
			ids := make([]int64, n)
			t0 := time.Now()
			for i := range n {
				path := fmt.Sprintf("notes/%05d", i)
				res, err := r.UpsertConceptIf(ctx, concept(bun.ID, path, path), "bench", WriteOptions{Chunks: h1Chunks(path, 1)})
				if err != nil {
					b.Fatal(err)
				}
				ids[i] = res.ID
			}
			// A line after the seed: with -v it is written at once, and says the seed's time apart from the listing's.
			b.Logf("%d concepts written, one request each, in %.1f s", n, time.Since(t0).Seconds())
			t1 := time.Now()
			for len(ids) > 0 {
				part := ids
				if len(part) > readsChunk {
					part = ids[:readsChunk]
				}
				reads := make([]usage.Read, 0, len(part))
				for i, id := range part {
					reads = append(reads, usage.Read{ConceptID: id, Vector: int64(i % 7), Direct: int64(i % 3)})
				}
				if err := r.GrowReads(ctx, reads); err != nil {
					b.Fatal(err)
				}
				ids = ids[len(part):]
			}
			b.Logf("%d concepts given a read, in requests of %d, in %.1f s", n, readsChunk, time.Since(t1).Seconds())
			for _, ask := range []struct {
				name string
				call func() error
			}{
				{"the most answered first", func() error {
					rows, err := r.ListConceptsByUse(ctx, slug, UseQuery{Sort: UseByReads, Desc: true})
					if err == nil && len(rows) != n {
						return fmt.Errorf("%d concepts of %d", len(rows), n)
					}
					return err
				}},
				{"the never-returned", func() error {
					_, err := r.ListConceptsByUse(ctx, slug, UseQuery{Sort: UseByReads, Desc: true, Unread: true})
					return err
				}},
				{"the two counts", func() error {
					_, _, err := r.ReadCounts(ctx, slug)
					return err
				}},
			} {
				wire.take()
				calls := 0
				p50, p95, _ := h1Time(b, nil, func() error {
					calls++
					return ask.call()
				})
				nreq, sent, back, _ := wireLine(wire.take(), "")
				b.Logf("%d concepts, %s: %d requests a call, %d bytes sent and %d back a call; p50 %.1f ms, p95 %.1f ms — %d calls",
					n, ask.name, nreq/calls, sent/calls, back/calls, p50, p95, calls)
			}
		})
	}
}

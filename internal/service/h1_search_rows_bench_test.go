package service

import (
	"io"
	"log/slog"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// h1Searches is how many searches of the product the benchmark counts the
// rows of.
const h1Searches = 1000

// BenchmarkH1SearchRows is what a thousand searches of the product add to
// the query log (queue step H1h): the service's own writes — one call of
// Search each, in the three modes a search ends in without a reranker (the
// vector mode through the fake provider, the word search with no provider,
// the opt-in hybrid) — and the time a search takes. Run by `-bench` alone:
// nothing here asserts a time.
//
//	go test ./internal/service/ -run '^$' -bench H1SearchRows -benchtime 1x -v
func BenchmarkH1SearchRows(b *testing.B) {
	for _, m := range []struct {
		name   string
		hybrid bool
		fake   bool
	}{{"vector", false, true}, {"fts", false, false}, {"hybrid", true, true}} {
		b.Run(m.name, func(b *testing.B) {
			ctx := b.Context()
			repo := store.New(testdb.New(b))
			var provider embed.Provider
			if m.fake {
				provider = embed.NewFake(1024)
			}
			svc := New(repo, provider, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{SearchHybrid: m.hybrid})
			_, tok, err := svc.CreateToken(ctx, "agent", "agent-h1h", []string{store.ScopeRead, store.ScopeWrite}, nil)
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := svc.PutConcept(ctx, tok, "kb", "howto/cache-port", "---\ntype: Note\ntitle: cache-port\n---\n# cache-port\n\nThe cache container listens on port 8115 in production.\n"); err != nil {
				b.Fatal(err)
			}
			texts := []string{"which port does the cache container listen on", "cache container production", "port 8115"}
			took := make([]time.Duration, 0, h1Searches)
			for i := range h1Searches {
				t0 := time.Now()
				if _, err := svc.Search(ctx, tok, &Query{Text: texts[i%len(texts)], Bundle: "kb"}); err != nil {
					b.Fatal(err)
				}
				took = append(took, time.Since(t0))
			}
			rows, err := repo.RecentQueries(ctx, 2*h1Searches)
			if err != nil {
				b.Fatal(err)
			}
			byMode := make(map[string]int, 3)
			for _, row := range rows {
				byMode[row.Mode]++
			}
			slices.Sort(took)
			at := func(p float64) float64 {
				return float64(took[int(math.Round(p*float64(len(took)-1)))].Microseconds()) / 1000
			}
			b.Logf("%d searches add %d rows, by mode %v; a search: p50 / p95 %.2f / %.2f ms", h1Searches, len(rows), byMode, at(0.50), at(0.95))
		})
	}
}

package service

import (
	"context"
	"io"
	"log/slog"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// h1hSizes is what H1_LOG_ROWS names, comma-separated; without it: 1,000,
// 10,000 and 100,000.
func h1hSizes() []int {
	raw := os.Getenv("H1_LOG_ROWS")
	if raw == "" {
		return []int{1000, 10_000, 100_000}
	}
	var out []int
	for field := range strings.SplitSeq(raw, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || n <= 0 {
			continue
		}
		out = append(out, n)
	}
	return out
}

// h1hLanded waits until the log lists n rows: an unawaited row is read at
// once after its answer.
func h1hLanded(ctx context.Context, b *testing.B, repo *store.Repo, n int) {
	b.Helper()
	for range 300 {
		entries, err := repo.RecentQueries(ctx, n)
		if err != nil {
			b.Fatal(err)
		}
		if len(entries) == n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	b.Fatalf("the log lists fewer than %d rows", n)
}

// h1hTime times a call: 21 samples, five for one over 500 ms; prepare runs
// before each sample and is not timed. p50 and p95 in milliseconds.
func h1hTime(b *testing.B, prepare, call func() error) (p50, p95 float64) {
	b.Helper()
	took := make([]time.Duration, 0, 21)
	for len(took) < 21 {
		if prepare != nil {
			if err := prepare(); err != nil {
				b.Fatal(err)
			}
		}
		t0 := time.Now()
		err := call()
		took = append(took, time.Since(t0))
		if err != nil {
			b.Fatal(err)
		}
		if took[len(took)-1] > 500*time.Millisecond && len(took) >= 5 {
			break
		}
	}
	slices.Sort(took)
	at := func(p float64) float64 {
		return float64(took[int(math.Round(p*float64(len(took)-1)))].Microseconds()) / 1000
	}
	return at(0.50), at(0.95)
}

// BenchmarkH1StatsAfterFold is Stats against the query log's size once the fold exists («under 20 ms
// p95 at 100,000 rows» is the bound). The rows are the store's own request, unawaited, as a search
// writes them. At each size: Stats with nothing folded — a backlog — then the log folded to its end on
// a clock past the grace, Stats again and RecentQueries(100). Run by `-bench` alone: nothing asserts a time.
// clock past the grace, Stats again (the counters and a short tail) and
// RecentQueries(100). Run by `-bench` alone: nothing here asserts a time.
//
//	go test ./internal/service/ -run '^$' -bench H1StatsAfterFold -benchtime 1x -v
func BenchmarkH1StatsAfterFold(b *testing.B) {
	ctx := context.Background()
	repo := store.New(testdb.New(b))
	svc := New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	later := time.Now().Add(time.Hour)
	written := 0
	for _, n := range h1hSizes() {
		for ; written < n; written++ {
			tool, mode := "memory_search", ftsMode
			if written%10 == 0 {
				tool = toolAdminSearch
			}
			if written%3 == 0 {
				mode = ModeVector
			}
			if err := repo.QueryLog(ctx, "", tool, "probe", "", mode, time.Duration(written%7)*time.Millisecond, written%4, nil, nil, store.Unawaited()); err != nil {
				b.Fatal(err)
			}
		}
		h1hLanded(ctx, b, repo, n)
		stats := func() error {
			_, err := svc.Stats(ctx)
			return err
		}
		p50, p95 := h1hTime(b, nil, stats)
		b.Logf("at %d rows, nothing folded (a backlog): Stats — p50 / p95 %.2f / %.2f ms", n, p50, p95)

		// The fold to the end on a clock past the grace: pages of 1,000.
		t0 := time.Now()
		pages := 0
		for {
			k, err := repo.FoldQueryLog(ctx, store.QueryLogFoldPage, later)
			if err != nil {
				b.Fatal(err)
			}
			if k == 0 {
				break
			}
			pages++
		}
		b.Logf("at %d rows: the fold to its end — %d pages of 1,000 or less in %.1f s, %.1f ms a page", n, pages, time.Since(t0).Seconds(), float64(time.Since(t0).Microseconds())/1000/float64(max(pages, 1)))
		p50, p95 = h1hTime(b, nil, stats)
		b.Logf("at %d rows, folded: Stats — p50 / p95 %.2f / %.2f ms", n, p50, p95)
		p50, p95 = h1hTime(b, nil, func() error {
			_, err := repo.RecentQueries(ctx, 100)
			return err
		})
		b.Logf("at %d rows, folded: RecentQueries(100) — p50 / p95 %.2f / %.2f ms", n, p50, p95)
	}
}

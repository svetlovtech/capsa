package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// h1HitsRow writes row i as h1LogRow does — the same properties — and, with
// withHits, the keys of the eight concepts its search answered beside them.
func h1HitsRow(ctx context.Context, r *Repo, i int, withHits bool) error {
	if !withHits {
		return h1LogRow(ctx, r, i)
	}
	keys := make([]string, QueryLogHits)
	for k := range keys {
		keys[k] = fmt.Sprintf("notes-%d/deploy-%d", i%40, k)
	}
	return h1LogRowOf(ctx, r, i, keys)
}

// BenchmarkQueryLogHits is the cost of the keys a logged search keeps. Two
// graphs, each written behind 10,000 rows — one with eight keys on every
// row, one without — and on each the fold's small page by the method of
// BenchmarkH1FoldSmall: a page of 100 rows is written and seen landed, and
// the fold of a page is timed, on a clock past the grace. Beside the times,
// one row's bytes — every property of the newest row, as the engine answers
// it. Run by `-bench` alone: nothing here asserts a time.
//
//	go test ./internal/store/ -run '^$' -bench QueryLogHits -benchtime 1x -v
func BenchmarkQueryLogHits(b *testing.B) {
	for _, arm := range []struct {
		name string
		hits bool
	}{{"rows without the keys", false}, {"rows with eight keys", true}} {
		b.Run(arm.name, func(b *testing.B) {
			ctx := context.Background()
			r := New(testdb.New(b))
			const behind, page = 10_000, 100
			later := time.Now().Add(time.Hour)
			written := behind
			for i := range behind {
				if err := h1HitsRow(ctx, r, i, arm.hits); err != nil {
					b.Fatal(err)
				}
			}
			if err := h1LogLanded(ctx, r, written); err != nil {
				b.Fatal(err)
			}
			p50, p95, _ := h1Time(b, func() error {
				for i := range page {
					if err := h1HitsRow(ctx, r, written+i, arm.hits); err != nil {
						return err
					}
				}
				written += page
				return h1LogLanded(ctx, r, written)
			}, func() error {
				_, err := r.FoldQueryLog(ctx, page, later)
				return err
			})
			props := append(slices.Clone(queryLogProps), "$id")
			newest, found, err := r.One(ctx, helixdb.LabelQueryLog, "tool", h1LogTools[0].tool, props...)
			if err != nil || !found {
				b.Fatalf("a row of the search tool: found %v, err %v", found, err)
			}
			if _, has := newest.Raw("hits"); has != arm.hits {
				b.Fatalf("the row keeps hits: %v, the arm writes them: %v", has, arm.hits)
			}
			raw, err := json.Marshal(newest.props)
			if err != nil {
				b.Fatal(err)
			}
			b.Logf("behind 10,000 rows, on a clock past the grace: the fold of a page of 100 — p50 / p95 %.2f / %.2f ms; one row as the engine answers it: %d bytes, %d properties",
				p50, p95, len(raw), len(newest.props))
		})
	}
}

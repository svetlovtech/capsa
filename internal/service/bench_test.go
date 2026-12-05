package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// FixBundle on a bundle of a thousand concepts that all need a fix, each
// linking to the next. Every fixed concept is a PutConcept, and a PutConcept
// used to rebuild the edges of the whole bundle — a thousand reads, parses
// and a replace of the graph, per fixed concept. The edges are rebuilt once
// at the end now. Run with -benchtime=1x; the reset between the iterations
// (storing the bundle without its fixes again, straight through the
// repository) is not timed.
func BenchmarkFixBundle1000(b *testing.B) {
	client := testdb.New(b)
	svc := New(store.New(client), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := &store.Token{Name: "bench", Scopes: []string{store.ScopeWrite, store.ScopeSkills}}
	bundle, err := svc.CreateBundle(context.Background(), "bench", "bench", "", "")
	if err != nil {
		b.Fatal(err)
	}
	const n = 1000
	rows := make([]*store.Concept, n)
	for i := range n {
		path := fmt.Sprintf("notes/%04d", i)
		content := fmt.Sprintf("---\ntype: Note\ndescription: Note %d\n---\n# Note %d\n\nText of note %d.\n\n[next](/notes/%04d.md)\n", i, i, i, (i+1)%n)
		c, err := parse(path, content)
		if err != nil {
			b.Fatal(err)
		}
		rows[i] = svc.conceptRow(bundle.ID, c)
	}
	reset := func(ctx context.Context) {
		for _, row := range rows {
			if _, err := svc.repo.UpsertConcept(ctx, row, "bench"); err != nil {
				b.Fatal(err)
			}
		}
	}
	reset(context.Background())
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		reset(context.Background())
		b.StartTimer()
		_, fixed, err := svc.FixBundle(context.Background(), writer, "bench", true)
		if err != nil {
			b.Fatal(err)
		}
		if len(fixed) != n {
			b.Fatalf("fixed %d concepts, want %d", len(fixed), n)
		}
	}
	b.StopTimer()
	// The graph of the fixed bundle is whole: the first note links to the
	// second and is linked from the last.
	first, err := svc.repo.GetConcept(context.Background(), bundle.ID, "notes/0000")
	if err != nil {
		b.Fatal(err)
	}
	nb, err := svc.repo.ListNeighbors(context.Background(), first.ID)
	if err != nil || len(nb) != 2 {
		b.Fatalf("the graph of the fixed bundle is wrong: %d neighbors, %v", len(nb), err)
	}
}

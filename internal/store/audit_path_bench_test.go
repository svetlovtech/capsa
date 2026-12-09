package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The change feed narrowed to one concept — a path beside the bundle — at
// 5,000 audit rows of one bundle, twenty of them the one concept's: without
// the equality index `audit.path` (dropped here; the schema builds it at
// every start) and with it. Beside each, the page of the whole bundle, which
// asks for no path. A benchmark is not a test: nothing here asserts a time,
// and the suite runs none of it — only `-bench` does.
//
//	go test ./internal/store/ -run '^$' -bench AuditPath -benchtime 1x -v
const (
	// apRows is the bundle's audit rows.
	apRows = 5000
	// apMine is how many of them name one concept.
	apMine = 20
	// apPath is that concept's path.
	apPath = "concepts/one"
)

// BenchmarkAuditPath times the page of one concept and the page of the
// bundle without `audit.path` and with it built, and prints what the
// diagnostics name before and after.
func BenchmarkAuditPath(b *testing.B) {
	ctx := context.Background()
	c := testdb.New(b)
	r := New(c)
	if _, err := c.Ensure(ctx, testdb.DefaultDim); err != nil {
		b.Fatal(err)
	}
	bun, err := r.UpsertBundle(ctx, "audit-path", "audit-path", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	for i := range apRows {
		path := fmt.Sprintf("concepts/%04d", i%250)
		if i%(apRows/apMine) == 0 {
			path = apPath
		}
		w := newWrite("seed_audit")
		w.CounterIf("", helixdb.AuditCounter)
		w.AuditIf("", AuditRow{Actor: "cli:seed", Action: "concept.put"}, bun, path,
			map[string]any{"changed": true, propVersion: 1})
		if _, err := r.Send(ctx, w); err != nil {
			b.Fatal(err)
		}
	}
	reads := []struct {
		name string
		call func() (int, error)
	}{
		{"the page of the bundle (Changes)", func() (int, error) {
			page, _, err := r.Changes(ctx, 0, 100, []string{bun.ID})
			return len(page), err
		}},
		{"the page of one concept (ChangesOf)", func() (int, error) {
			page, _, err := r.ChangesOf(ctx, 0, 100, []string{bun.ID}, apPath)
			return len(page), err
		}},
	}
	each := func(at string) {
		for _, read := range reads {
			rows := 0
			p50, p95, _ := h1Time(b, nil, func() error {
				var err error
				if rows, err = read.call(); err != nil {
					return err
				}
				return nil
			})
			b.Logf("%s: %s: %d rows, p50 %.2f ms, p95 %.2f ms", at, read.name, rows, p50, p95)
		}
	}
	diag := func(at string) {
		checks, err := c.Diagnostics(ctx)
		if err != nil {
			b.Fatal(err)
		}
		for _, check := range checks {
			if check.Category == categoryQueries {
				b.Logf("%s: diagnostics %s [%s] %s", at, check.ID, check.Status, check.Detail)
			}
		}
	}
	path := helixdb.Index{Name: helixdb.IdxAuditPath, Spec: helix.NodeEqualityIndex(helixdb.LabelAudit, propPath)}
	if err := c.Drop(ctx, path); err != nil {
		b.Fatal(err)
	}
	each("without audit.path")
	diag("without")
	if _, err := c.EnsureWith(ctx, testdb.DefaultDim, path); err != nil {
		b.Fatal(err)
	}
	each("with audit.path")
	diag("with")
}

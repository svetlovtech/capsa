package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The three lease reads at a thousand tasks (queue step H1g; the table is
// the queue's report H1g.md): the leases of a bundle (ListTaskLeases), the
// held tasks (ListHeldTasks) and the janitor's read (staleTasks) — without
// an index on a lease property, as the schema has none, and with the two the
// engine's diagnostics would recommend built by hand on the same server:
// `lease_token` equality, `lease_until` range. A benchmark is not a test:
// nothing here asserts a time, and the suite runs none of it — only `-bench`
// does.
//
//	go test ./internal/store/ -run '^$' -bench H1LeaseReads -benchtime 1x -v
const (
	// h1gTasks is the board: tasks of one bundle.
	h1gTasks = 1000
	// h1gLeased: half hold a lease and are in progress, as a claim leaves them.
	h1gLeased = h1gTasks / 2
	// h1gRanOut: a third of them all is a lease that ran out; the other
	// leased ones are live.
	h1gRanOut = h1gTasks / 3
	// h1gZombie: in progress with no lease at all — a holder that died
	// between the claim and its status write leaves none.
	h1gZombie = 100
	// h1gBatch is the janitor's: the service's taskJanitorBatch.
	h1gBatch = 1000
)

// h1gSeed stores the board, a task a request, as the service leaves them.
func h1gSeed(b *testing.B, r *Repo) *Bundle {
	b.Helper()
	ctx := context.Background()
	bun, err := r.UpsertBundle(ctx, "h1-lease", "h1-lease", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	for i := range h1gTasks {
		path := fmt.Sprintf("tasks/%04d", i)
		status, leaseState := okf.TaskOpen, ""
		switch {
		case i < h1gRanOut:
			status, leaseState = okf.TaskInProgress, "ran-out"
		case i < h1gLeased:
			status, leaseState = okf.TaskInProgress, leaseStateLive
		case i < h1gLeased+h1gZombie:
			status = okf.TaskInProgress
		}
		w := newWrite("seed_task")
		w.Bind("c", helix.G().AddN(helixdb.LabelConcept, helix.Props{
			helix.Prop(conceptKeyProp, w.Str("_key", bun.Slug+"/"+path)), helix.Prop("bundle", w.Str("_bundle", bun.Slug)),
			helix.Prop("bundle_id", w.Str("_bundle_id", bun.ID)), helix.Prop("path", w.Str("_path", path)),
			helix.Prop("type", helix.ExprVal(okf.TaskType)), helix.Prop("status", w.Str("_status", status)),
			helix.Prop(extraVersion, helix.ExprVal(int64(1))), helix.Prop("content", helix.ExprVal("---\ntype: Task\n---\n")),
		}))
		if leaseState != "" {
			ms := int64(3_600_000)
			if leaseState == "ran-out" {
				ms = -ms
			}
			w.Set("s", "c", "c", helix.Props{
				helix.Prop(leaseToken, w.Str("_token", tokenID(i))), helix.Prop(leaseHolder, helix.ExprVal(claimantHolder)),
				helix.Prop(leaseClaimedAt, helix.ExprTimestamp()),
				helix.Prop(leaseUntil, helix.ExprTimestamp().Add(helix.ExprVal(ms))),
			})
		}
		if _, err := r.Send(ctx, w); err != nil {
			b.Fatal(err)
		}
	}
	return bun
}

// BenchmarkH1LeaseReads times the three lease reads on the board, then the
// same three with the two candidate indexes built on the server, and prints
// what the diagnostics name before and after.
func BenchmarkH1LeaseReads(b *testing.B) {
	ctx := context.Background()
	c := testdb.New(b)
	r := New(c)
	bun := h1gSeed(b, r)
	reads := []struct {
		name string
		call func() (int, error)
	}{
		{"the leases of a bundle (ListTaskLeases)", func() (int, error) {
			all, err := r.ListTaskLeases(ctx, bun.ID)
			return len(all), err
		}},
		{"the held tasks (ListHeldTasks)", func() (int, error) {
			held, err := r.ListHeldTasks(ctx, bun.ID)
			return len(held), err
		}},
		{"the janitor's read (staleTasks)", func() (int, error) {
			stale, err := r.staleTasks(ctx, h1gBatch)
			return len(stale.ran) + len(stale.none) + len(stale.hygiene), err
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
	each("before, no lease index")
	diag("before")
	_, err := c.EnsureWith(ctx, testdb.DefaultDim,
		helixdb.Index{Name: "probe.lease_token", Spec: helix.NodeEqualityIndex(helixdb.LabelConcept, leaseToken)},
		helixdb.Index{Name: "probe.lease_until", Spec: helix.NodeRangeIndex(helixdb.LabelConcept, leaseUntil)})
	if err != nil {
		b.Fatal(err)
	}
	each("after, lease_token eq + lease_until range")
	diag("after")
}

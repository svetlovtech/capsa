package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// leaseRead is what one request read of leases answers: the rows that carry
// one, and the rows of those live — both on the server's clock, in one
// snapshot, so a lease is never "all" in one read and gone in the other.
type leaseRead struct {
	all  []Row
	live []Row
}

// readLeases sends a read of two entries: `all` is the nodes of the
// traversal that hold a lease, `live` those whose lease has not run out —
// the same properties asked of each. nodes is given the predicate.
func (r *Repo) readLeases(ctx context.Context, nodes func(pred helix.Predicate) *helix.Traversal, op string) (leaseRead, error) {
	q := helix.ReadQuery("task_leases")
	q.VarAs("all", nodes(hasLease()).ValueMap(leaseProps...))
	q.VarAs("live", nodes(leaseLive()).ValueMap(leaseProps...))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("all", "live"), &out); err != nil {
		return leaseRead{}, opErr(op, err)
	}
	all, err := Rows(out["all"])
	if err != nil {
		return leaseRead{}, fmt.Errorf("%s: %w", op, err)
	}
	live, err := Rows(out["live"])
	if err != nil {
		return leaseRead{}, fmt.Errorf("%s: the live leases: %w", op, err)
	}
	return leaseRead{all: all, live: live}, nil
}

// leases assembles the leases of a read: each row of all, with Live from the
// live rows — in the order of all.
func (l leaseRead) leases() ([]TaskLease, error) {
	isLive := map[int64]bool{}
	for i := range l.live {
		if err := l.live[i].Err(); err != nil {
			return nil, err
		}
		isLive[l.live[i].ID()] = true
	}
	out := make([]TaskLease, len(l.all))
	for i := range l.all {
		got, err := leaseOf(&l.all[i], isLive[l.all[i].ID()])
		if err != nil {
			return nil, err
		}
		out[i] = got.TaskLease
	}
	return out, nil
}

// GetTaskLease returns the lease of the task, false when it has none. A
// lease that ran out is returned too, with Live false: it names its holder
// until a takeover or the janitor clears it. Live is the server's judgement,
// read in the same request as the lease.
func (r *Repo) GetTaskLease(ctx context.Context, conceptID int64) (TaskLease, bool, error) {
	read, err := r.readLeases(ctx, func(pred helix.Predicate) *helix.Traversal {
		return taskNode(conceptID).Where(pred)
	}, "get task lease")
	if err != nil || len(read.all) == 0 {
		return TaskLease{}, false, err
	}
	leases, err := read.leases()
	if err != nil || len(leases) == 0 {
		return TaskLease{}, false, fmt.Errorf("get task lease: %w", err)
	}
	return leases[0], true, nil
}

// ListTaskLeases returns every lease of a bundle's tasks, live or not, in
// the order of the tasks' ids — with Live on the server's clock.
func (r *Repo) ListTaskLeases(ctx context.Context, bundleID string) ([]TaskLease, error) {
	read, err := r.readLeases(ctx, func(pred helix.Predicate) *helix.Traversal {
		return All(helixdb.LabelConcept, helix.SourceAnd(
			helix.SourceEq("bundle_id", bundleID), helix.SourceEq(propType, okf.TaskType), pred,
		)).OrderBy(propID, helix.OrderAsc)
	}, "list task leases")
	if err != nil {
		return nil, err
	}
	leases, err := read.leases()
	if err != nil {
		return nil, fmt.Errorf("list task leases: %w", err)
	}
	return leases, nil
}

// heldPage is how many held tasks one page of the listing reads.
const heldPage = 100

// ListHeldTasks returns the tasks of the bundle a live lease sits on, in
// path order, with their stored file: what an import reads to leave the
// task alone — its graph is rebuilt from the stored file, not from the
// directory's. A lease that ran out is not listed: the task is free. This
// is a read for the caller's next steps; whether a write lands is decided
// in the write's own request. An unknown bundle is an empty list.
func (r *Repo) ListHeldTasks(ctx context.Context, bundleID string) ([]HeldTask, error) {
	const op = "list held tasks"
	slug, err := r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	// The listing of a bundle is a keyset on its prefixed key: one bound, the
	// page cut where the bundle's keys end (doc.go).
	prefix := slug + "/"
	after := prefix
	var out []HeldTask
	for {
		// The equalities are literals here: Page.Eq names every parameter the
		// same, and two of them in one page are refused (page.go, to fix).
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).After(propKey, after).
			Where(helix.SourceAnd(helix.SourceEq("bundle_id", bundleID), helix.SourceEq(propType, okf.TaskType), leaseLive())).
			Asc(propKey).Limit(heldPage).Props(propID, propKey, propPath, propContent))
		if err != nil {
			return nil, opErr(op, err)
		}
		for i := range rows {
			if !strings.HasPrefix(rows[i].Str(propKey), prefix) {
				return out, rows[i].Err()
			}
			out = append(out, HeldTask{ID: rows[i].ID(), Path: rows[i].Str(propPath), Content: rows[i].Str(propContent)})
			if err := rows[i].Err(); err != nil {
				return nil, fmt.Errorf("%s: %w", op, err)
			}
			after = rows[i].Str(propKey)
		}
		if len(rows) < heldPage {
			return out, nil
		}
	}
}

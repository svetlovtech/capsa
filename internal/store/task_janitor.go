package store

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// staleCandidate is one task the janitor read: in_progress with a lease that
// ran out (token named — the one to clear) or with none at all; and, for
// the hygiene, a task of another status with a lease that ran out.
type staleCandidate struct {
	id       int64
	path     string
	bundleID string
	slug     string
	holder   string
	token    string // the lease that is on it, "" for a task without one
}

// staleRead is the janitor's read, one snapshot: ran and none are the
// in_progress tasks — with a lease that ran out, and with none — up to
// limit each, lowest id first; hygiene the ran-out leases on tasks of
// another status.
type staleRead struct {
	ran, none, hygiene []staleCandidate
}

// staleTasks reads the janitor's candidates: through the equality indexes
// of `type` and `status`, the lease rule as a filter after them.
func (r *Repo) staleTasks(ctx context.Context, limit int) (staleRead, error) {
	const op = "expire task leases"
	q := helix.ReadQuery("stale_tasks")
	lim := q.ParamI64("limit", int64(max(limit, 0)))
	task := helix.SourceEq(propType, okf.TaskType)
	live := helix.SourceEq(propStatus, okf.TaskInProgress)
	q.VarAs("ran", All(helixdb.LabelConcept, helix.SourceAnd(task, live, leaseRanOut())).
		OrderBy(propID, helix.OrderAsc).Limit(lim).
		ValueMap(propID, propPath, "bundle_id", "bundle", leaseHolder, leaseToken))
	q.VarAs("none", All(helixdb.LabelConcept, helix.SourceAnd(task, live, helix.SourceNot(helix.PredHasKey(leaseToken)))).
		OrderBy(propID, helix.OrderAsc).Limit(lim).
		ValueMap(propID, propPath, "bundle_id", "bundle"))
	q.VarAs("hygiene", All(helixdb.LabelConcept, helix.SourceAnd(task,
		helix.SourceNeq(propStatus, okf.TaskInProgress), leaseRanOut())).
		OrderBy(propID, helix.OrderAsc).Limit(lim).
		ValueMap(propID, leaseToken))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("ran", "none", "hygiene"), &out); err != nil {
		return staleRead{}, opErr(op, err)
	}
	var read staleRead
	var err error
	if read.ran, err = candidatesOf(out["ran"], true); err != nil {
		return staleRead{}, fmt.Errorf("%s: the ran-out leases: %w", op, err)
	}
	if read.none, err = candidatesOf(out["none"], false); err != nil {
		return staleRead{}, fmt.Errorf("%s: the tasks without a lease: %w", op, err)
	}
	if read.hygiene, err = candidatesOf(out["hygiene"], true); err != nil {
		return staleRead{}, fmt.Errorf("%s: the hygiene: %w", op, err)
	}
	return read, nil
}

// candidatesOf is one entry's rows as candidates; withLease says whether the
// row names a lease (holder and token).
func candidatesOf(raw json.RawMessage, withLease bool) ([]staleCandidate, error) {
	rows, err := Rows(raw)
	if err != nil {
		return nil, err
	}
	out := make([]staleCandidate, len(rows))
	for i := range rows {
		out[i] = staleCandidate{id: rows[i].ID(), path: rows[i].Str(propPath),
			bundleID: rows[i].Str("bundle_id"), slug: rows[i].Str("bundle")}
		if withLease {
			out[i].holder, out[i].token = rows[i].Str(leaseHolder), rows[i].Str(leaseToken)
		}
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ExpireTaskLeases is the janitor's step: up to limit in_progress tasks of
// the installation whose lease ran out — their worker died — or that have no
// lease at all lose the lease and are returned for the status write, lowest
// id first. A lease that became live again between the read and the clear
// (another token claimed the task) is neither cleared nor returned: the
// clear is its own guarded request, and a task with a lease is returned only
// when that request wrote. A task without a lease has nothing to clear and
// is returned by every replica that reads it — the service's expected-version
// write lets one of them land. Ran-out leases on tasks that are not
// in_progress are cleared without being returned (up to limit a call).
func (r *Repo) ExpireTaskLeases(ctx context.Context, limit int) ([]StaleTask, error) {
	read, err := r.staleTasks(ctx, limit)
	if err != nil {
		return nil, err
	}
	// The lowest ids of the union: each list is cut to limit already.
	stale := append(slices.Clone(read.ran), read.none...)
	slices.SortFunc(stale, func(a, b staleCandidate) int { return cmp.Compare(a.id, b.id) })
	stale = stale[:min(len(stale), max(limit, 0))]
	out := make([]StaleTask, 0, len(stale))
	for _, c := range stale {
		if c.token != "" {
			cleared, err := r.clearLease(ctx, &c, okf.TaskInProgress)
			if err != nil {
				return nil, err
			}
			if !cleared {
				continue // claimed again, or written back, since the read
			}
		}
		out = append(out, StaleTask{ConceptID: c.id, BundleID: c.bundleID, Slug: c.slug, Path: c.path, Holder: c.holder})
	}
	for _, c := range read.hygiene {
		if _, err := r.clearLease(ctx, &c, ""); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// clearLease is the janitor's guarded write for one candidate: the task
// still holds the lease that was read, it has run out, and its status is
// the one named — in_progress for a stale task, any other for the hygiene
// (status "" says: not in_progress). The lease goes on the lane whole — the
// four properties and the holder's three; cleared says the lane wrote.
func (r *Repo) clearLease(ctx context.Context, c *staleCandidate, status string) (cleared bool, err error) {
	w := newWrite("clear_task_lease")
	w.Bind("t", taskNode(c.id))
	preds := []helix.Predicate{leaseRanOut(), helix.PredEq(leaseToken, w.Str("token", c.token))}
	if status == okf.TaskInProgress {
		preds = append(preds, helix.PredEq(propStatus, status))
	} else {
		preds = append(preds, helix.PredNeq(propStatus, okf.TaskInProgress))
	}
	w.When("stale", "t", Of("t", preds...))
	w.Set("s", "stale", "stale", nil, append([]string{leaseToken, leaseHolder, leaseClaimedAt, leaseUntil}, leaseIdentity...)...)
	ans, err := r.Send(ctx, w)
	if err != nil {
		return false, fmt.Errorf("expire task leases: %w", err)
	}
	return ans.Has("stale"), nil
}

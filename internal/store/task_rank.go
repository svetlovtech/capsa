package store

import (
	"context"
	"fmt"
	"maps"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// taskRank is the property of a Task's place in the board's order — an i64
// under a range index — and the queue's sort key (P3g; journal 027).
const taskRank = "rank"

// taskRankProps is what a concept write sets as a Task's rank (P3g): the
// file's x-capsa-rank when it names an integer, and — at the creation of a
// task whose file names none — the request's clock, the instant of
// `created_at`: where nobody ordered anything, the board is in creation
// order, the oldest ready first. An update whose file names no rank keeps
// the stored one: the order of the board is not a content write's to drop.
// A concept of another type gets nothing.
func taskRankProps(c *Concept, w *writeBatch, creating bool) helix.Props {
	switch {
	case c.Type != okf.TaskType:
		return nil
	case creating && c.Rank != nil:
		// A name a lane: both lanes are built in one request when no
		// expected version is given, and a parameter declared twice is
		// refused whole ("rank: helix: duplicate parameter").
		return helix.Props{helix.Prop(taskRank, w.I64("rank", *c.Rank))}
	case c.Rank != nil:
		return helix.Props{helix.Prop(taskRank, w.I64("rank_u", *c.Rank))}
	case creating:
		return helix.Props{helix.Prop(taskRank, now())}
	}
	return nil
}

// rankFillPage is how many tasks without a rank one page of the fill reads.
const rankFillPage = 100

// FillTaskRanks gives every task of the installation that has no rank its
// `created_at`, in milliseconds (P3g) — the tasks written before the rank
// existed, for the concept write gives a new task its own — so the board is
// in creation order where nobody arranged it. By pages, in key order, as
// the relink pass goes; each write is guarded by "no rank yet", so a rank
// set meanwhile — a file's, a reorder's — is never overwritten, and a
// second pass finds nothing. A sequence of requests (doc.go): all but the
// last unawaited. A task without `created_at` is left as it is. No audit
// row: as the relink pass, this writes no content and no transition — it
// gives the board the order it already had. Returns how many were written.
func (r *Repo) FillTaskRanks(ctx context.Context) (filled int, err error) {
	const op = "fill task ranks"
	after := ""
	for {
		todos, last, next, err := r.ranklessAfter(ctx, op, after)
		if err != nil {
			return filled, err
		}
		for i, td := range todos {
			var opts []SendOption
			if !last || i < len(todos)-1 {
				opts = append(opts, Unawaited())
			}
			w := newWrite("fill_task_rank")
			w.Bind("t", taskNode(td.id))
			w.When("s", "t", Of("t", helix.PredNot(helix.PredHasKey(taskRank))))
			w.Set("r", "s", "s", helix.Props{helix.Prop(taskRank, w.I64("rank", Millis(td.at)))})
			ans, err := r.Send(ctx, w, opts...)
			if err != nil {
				return filled, fmt.Errorf("%s: %w", op, err)
			}
			if ans.Has("s") {
				filled++
			}
		}
		if last {
			return filled, nil
		}
		after = next
	}
}

// rankTodo is a task without a rank whose `created_at` will be its rank.
type rankTodo struct {
	id int64
	at time.Time
}

// ranklessAfter reads one page of the tasks without a rank, in key order,
// past a key: those of the page that carry a `created_at`, as the writes
// take them; whether the page is the last one; and the key the next page
// starts past (nothing, on the last one).
func (r *Repo) ranklessAfter(ctx context.Context, op, after string) (todos []rankTodo, last bool, next string, err error) {
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq(propType, okf.TaskType).
		After(propKey, after).Asc(propKey).Limit(rankFillPage).
		Where(helix.SourceNot(helix.PredHasKey(taskRank))).
		Props(propID, propKey, propCreatedAt))
	if err != nil {
		return nil, false, "", opErr(op, err)
	}
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, false, "", fmt.Errorf("%s: %w", op, err)
		}
		if rows[i].Has(propCreatedAt) {
			todos = append(todos, rankTodo{id: rows[i].ID(), at: rows[i].Time(propCreatedAt)})
		}
	}
	if len(rows) < rankFillPage {
		return todos, true, "", nil
	}
	return todos, false, rows[len(rows)-1].Str(propKey), nil
}

// ActionTaskReorder is the audit action of a reorder: the board's order
// moved a task — identifiers and numbers only.
const ActionTaskReorder = "task.reorder"

// SetTaskRank is the reorder: a Task's place in the board's order is one
// guarded set of the property — no version, no content, no transition
// (P3g; journal 027). One request: the set, then its audit row — last,
// under the same lane, so a refused reorder writes no row. The lane is the
// task at that bundle and path, under journal 021's rule of a put
// (lease.go, exceptLeaseOf): the holder reorders freely, a lease of
// ANOTHER token — ran out or not — refuses the reorder with an error that
// is ErrLeaseHeld and names the holder and the end (LeaseHeldError).
// Anything else — an unknown id, a concept that is not a task, another
// bundle's or path's — is ErrNotFound. The row's detail carries the task's
// id and the rank, and what audit.Extra adds — a count, a path.
func (r *Repo) SetTaskRank(ctx context.Context, conceptID, rank int64, tokenID string, audit AuditRow, b *Bundle, path string) error {
	const op = "set task rank"
	if b == nil || path == "" {
		return fmt.Errorf("%w: the audit row names the bundle and the task's path", ErrInvalidTaskNote)
	}
	w := newWrite("set_task_rank")
	token := w.Str("token", tokenID)
	w.Bind("t", taskNode(conceptID))
	w.When("ok", "t", Of("t",
		helix.PredEq(propType, okf.TaskType),
		helix.PredEq("bundle", w.Str("bundle", b.Slug)),
		helix.PredEq(propPath, w.Str(propPath, path)),
		exceptLeaseOf(token),
	))
	w.Set("s", "ok", "ok", helix.Props{helix.Prop(taskRank, w.I64("rank", rank))})
	// The lease that refused the lane, read in the same request, so the
	// refusal names the holder and the end.
	w.Bind("held", taskNode(conceptID).
		Where(helix.PredAnd(helix.PredEq(propType, okf.TaskType), leaseOfAnother(token))).
		ValueMap(leaseHolder, leaseUntil))
	audit.Action = ActionTaskReorder
	detail := map[string]any{"task": conceptID, "rank": rank, propChanged: true}
	maps.Copy(detail, audit.Extra)
	w.CounterIf("s", helixdb.AuditCounter)
	w.AuditIf("s", audit, b, path, detail)
	ans, err := r.Send(ctx, w)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if ans.Has("ok") {
		return nil
	}
	if held, ok, err := ans.Row("held"); err != nil {
		return fmt.Errorf("%s: the lease that refused it: %w", op, err)
	} else if ok {
		if err := held.Err(); err != nil {
			return fmt.Errorf("%s: the lease that refused it: %w", op, err)
		}
		return &LeaseHeldError{Holder: held.Str(leaseHolder), Until: held.Time(leaseUntil)}
	}
	return fmt.Errorf("%s: no task %d at that bundle and path, or it is the holder's: %w", op, conceptID, ErrNotFound)
}

// TaskRank is one task of a column with the rank it moves to: the id, the
// rank that was read and the one it takes.
type TaskRank struct {
	ID      int64
	Path    string
	Was     *int64 // the rank read; nil when the task had none
	Becomes int64
}

// RenumberTaskRanks gives each task of a column the rank it takes — the
// board's order kept, its numbers spread by 10 000 (P3g): bookkeeping, as
// the fill at the start is, and no audit row: no content, no transition. A
// sequence of requests (doc.go), all but the last unawaited, each guarded
// by the rank that was read — a reorder that landed meanwhile on a task is
// never overwritten, and a task that has no rank yet is written only while
// it has none. Returns how many were written.
func (r *Repo) RenumberTaskRanks(ctx context.Context, ranks []TaskRank) (written int, err error) {
	const op = "renumber task ranks"
	for i, tr := range ranks {
		var opts []SendOption
		if i < len(ranks)-1 {
			opts = append(opts, Unawaited())
		}
		w := newWrite("renumber_task_rank")
		w.Bind("t", taskNode(tr.ID))
		guard := helix.PredNot(helix.PredHasKey(taskRank))
		if tr.Was != nil {
			guard = helix.PredEq(taskRank, w.I64("was", *tr.Was))
		}
		w.When("s", "t", Of("t", helix.PredEq(propType, okf.TaskType), guard))
		w.Set("r", "s", "s", helix.Props{helix.Prop(taskRank, w.I64("rank", tr.Becomes))})
		ans, err := r.Send(ctx, w, opts...)
		if err != nil {
			return written, fmt.Errorf("%s: %w", op, err)
		}
		if ans.Has("s") {
			written++
		}
	}
	return written, nil
}

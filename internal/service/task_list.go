package service

// The listing of tasks: its views, and what a filter may ask

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ListTasks lists the tasks of a bundle, in path order, a page at a time:
// the open work by default, another status or all of them when asked, each
// with its dependencies, the ones not done yet, whether it is ready, and the
// lease when one is live. A task is not current knowledge (its status is
// neither draft nor stable), so memory_list never shows it; this is its
// listing.
func (s *Service) ListTasks(ctx context.Context, tok *store.Token, slug string, in TaskFilter) ([]TaskView, string, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, "", err
	}
	if err := visible(tok, b); err != nil {
		return nil, "", err
	}
	if err := validateTaskFilter(in); err != nil {
		return nil, "", err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultTaskPage
	}
	limit = min(limit, maxTaskPage)
	rows, err := s.repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{
		Prefix: NormalizePath(in.Prefix), Statuses: taskStatuses(in.Status), After: in.Cursor, Limit: limit + 1,
	})
	if err != nil {
		return nil, "", wrap("list tasks", err)
	}
	next := ""
	if len(rows) > limit {
		next = rows[limit-1].Path
		rows = rows[:limit]
	}
	views, err := s.taskViews(ctx, b, rows)
	return views, next, err
}

// taskViews is the second half of a task listing and of the board: the
// dependencies of the rows (the ones not done yet), whether each is ready,
// the lease when one is live — the holder and the three identifiers a
// source named (P3c) — and how many notes the journal carries (P3b). Three
// reads, whatever the rows: the rows' ids in one bound each.
func (s *Service) taskViews(ctx context.Context, b *store.Bundle, rows []store.TypedConcept) ([]TaskView, error) {
	views, _, err := s.taskViewsWith(ctx, b, rows, false)
	return views, err
}

// taskViewsWith is taskViews carrying the newest note of each row's journal
// when heads is set: the board's cards show it beside the count
// (service.TaskBoard), a listing shows the count alone. The notes come back
// by the row's id; nil when heads is not set.
func (s *Service) taskViewsWith(ctx context.Context, b *store.Bundle, rows []store.TypedConcept, heads bool) ([]TaskView, map[int64]store.TaskNote, error) {
	ids := conceptIDs(rows)
	deps, err := s.repo.ListDependsOn(ctx, ids)
	if err != nil {
		return nil, nil, wrap("list dependencies", err)
	}
	leases, err := s.repo.ListTaskLeases(ctx, b.ID)
	if err != nil {
		return nil, nil, wrap("list task leases", err)
	}
	counts, last, err := s.taskNotes(ctx, ids, heads)
	if err != nil {
		return nil, nil, err
	}
	live := liveLeases(leases)
	views := make([]TaskView, 0, len(rows))
	for i := range rows {
		views = append(views, taskView(&rows[i], counts[rows[i].ID], deps, live))
	}
	return views, last, nil
}

// conceptIDs is the rows' ids, for the reads that take them in one bound.
func conceptIDs(rows []store.TypedConcept) []int64 {
	ids := make([]int64, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
	}
	return ids
}

// taskNotes is the journals of the rows: how many notes each carries, and
// when heads is set the newest note of each — the board's cards show it
// beside the count; nil otherwise.
func (s *Service) taskNotes(ctx context.Context, ids []int64, heads bool) (counts map[int64]int, last map[int64]store.TaskNote, err error) {
	if heads {
		if counts, last, err = s.repo.TaskNoteHeads(ctx, ids); err != nil {
			return nil, nil, wrap("task note heads", err)
		}
		return counts, last, nil
	}
	if counts, err = s.repo.CountTaskNotes(ctx, ids); err != nil {
		return nil, nil, wrap("count task notes", err)
	}
	return counts, nil, nil
}

// liveLeases is the bundle's live leases by the concept each sits on.
func liveLeases(leases []store.TaskLease) map[int64]store.TaskLease {
	live := map[int64]store.TaskLease{}
	for i := range leases {
		l := &leases[i]
		if l.Live {
			live[l.ConceptID] = *l
		}
	}
	return live
}

// taskView is one row as the listing shows it: its fields, its dependencies
// with the ones not done yet, whether it is ready — open, nothing waited for
// and no live lease — and the lease when one is live.
func taskView(r *store.TypedConcept, notes int, deps []store.DependencyEdge, live map[int64]store.TaskLease) TaskView {
	v := TaskView{Path: r.Path, Title: r.Title, Status: okf.TaskStatusOf(r.Status), Version: r.Version, DependsOn: []string{}, Notes: notes}
	if r.Rank != nil {
		v.Rank = *r.Rank
	}
	for _, d := range deps {
		if d.SrcPath != r.Path {
			continue
		}
		v.DependsOn = append(v.DependsOn, d.DstPath)
		if d.DstStatus != okf.TaskDone {
			v.BlockedBy = append(v.BlockedBy, d.DstPath)
		}
	}
	_, held := live[r.ID]
	v.Ready = v.Status == okf.TaskOpen && len(v.BlockedBy) == 0 && !held
	if l, ok := live[r.ID]; ok {
		lv := leaseView(&l)
		v.Lease = &lv
	}
	return v
}

// validateTaskFilter refuses a status outside the vocabulary and a prefix or
// cursor that cannot be a path.
func validateTaskFilter(in TaskFilter) error {
	if in.Status != "" && in.Status != taskFilterAll && !okf.IsTaskStatus(in.Status) {
		return fmt.Errorf("%w: unknown status %q", ErrInvalidTask, in.Status)
	}
	for _, p := range []string{in.Prefix, in.Cursor} {
		if p == "" {
			continue
		}
		if err := ValidatePath(p); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidTask, err)
		}
	}
	return nil
}

// taskFilterAll is the TaskFilter.Status that asks for every status.
const taskFilterAll = "all"

// taskStatuses is the status filter as the store compares it: the open work
// by default ("open" is also what a task without a status reads as), every
// status for "all".
func taskStatuses(status string) []string {
	switch status {
	case "", okf.TaskOpen:
		return []string{okf.TaskOpen, okf.StatusStable}
	case taskFilterAll:
		return nil
	default:
		return []string{status}
	}
}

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
	ids := make([]int64, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
	}
	deps, err := s.repo.ListDependsOn(ctx, ids)
	if err != nil {
		return nil, nil, wrap("list dependencies", err)
	}
	leases, err := s.repo.ListTaskLeases(ctx, b.ID)
	if err != nil {
		return nil, nil, wrap("list task leases", err)
	}
	live := map[int64]store.TaskLease{}
	for i := range leases {
		l := &leases[i]
		if l.Live {
			live[l.ConceptID] = *l
		}
	}
	var counts map[int64]int
	var last map[int64]store.TaskNote
	if heads {
		counts, last, err = s.repo.TaskNoteHeads(ctx, ids)
		if err != nil {
			return nil, nil, wrap("task note heads", err)
		}
	} else if counts, err = s.repo.CountTaskNotes(ctx, ids); err != nil {
		return nil, nil, wrap("count task notes", err)
	}
	views := make([]TaskView, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		v := TaskView{Path: r.Path, Title: r.Title, Status: okf.TaskStatusOf(r.Status), Version: r.Version, DependsOn: []string{}, Notes: counts[r.ID]}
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
		views = append(views, v)
	}
	return views, last, nil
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

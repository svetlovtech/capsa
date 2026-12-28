package service

// The listing of tasks: its views, and what a filter may ask

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ListTasks lists the tasks of a bundle, in path order, a page at a time:
// the open work by default, another status or all of them when asked, each
// with its dependencies, the ones not done yet, whether it is ready, and the
// lease when one is live. A task is not current knowledge, so memory_list
// never shows it; this is its listing.
func (s *Service) ListTasks(ctx context.Context, tok *store.Token, slug string, in TaskFilter) ([]TaskView, string, error) { //nolint:gocritic // hugeParam: a TaskFilter by value: the question asked, never a state to change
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
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, "", err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultTaskPage
	}
	limit = min(limit, maxTaskPage)
	rows, err := repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{
		Prefix: NormalizePath(in.Prefix), Statuses: taskStatuses(in.Status), After: in.Cursor, Limit: limit + 1,
		Assignee: normalizeLogin(in.Assignee), Unassigned: in.Unassigned,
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

// ListTasksAddressed lists the tasks addressed to one account over EVERY bundle the token reads: the bundles in
// the order of their slugs, each in path order, one page at a time. The page may stop inside a bundle: its
// cursor is that bundle and the path it stopped after (CursorBundle, Cursor), and the next page goes on from
// there — the rest of that bundle, then the bundles after it. Each row names its bundle. A page no row was cut
// from is ended by a cursor all the same when it is full: the bundles after the last row's may hold more. The
// token's restriction by base holds as on every read: a bundle outside it is not among them. Unassigned takes
// the tasks addressed to nobody the same way, asked alone — never beside an addressee.
func (s *Service) ListTasksAddressed(ctx context.Context, tok *store.Token, in *TaskFilter) (views []TaskView, nextBundle, next string, err error) {
	if err := validateTaskFilter(*in); err != nil {
		return nil, "", "", err
	}
	if in.Assignee == "" && !in.Unassigned {
		return nil, "", "", fmt.Errorf("%w: a listing over every bundle is asked by the addressee", ErrInvalidTask)
	}
	bundles, err := s.repo.ListBundles(ctx, s.chunkIdentity())
	if err != nil {
		return nil, "", "", fmt.Errorf("list bundles: %w", err)
	}
	kept := []*store.Bundle{}
	for i := range bundles {
		if visible(tok, &bundles[i].Bundle) == nil {
			kept = append(kept, &bundles[i].Bundle)
		}
	}
	slices.SortFunc(kept, func(a, b *store.Bundle) int { return strings.Compare(a.Slug, b.Slug) })
	limit := in.Limit
	if limit <= 0 {
		limit = defaultTaskPage
	}
	limit = min(limit, maxTaskPage)
	from := 0
	if in.Cursor != "" {
		from = sort.Search(len(kept), func(i int) bool { return kept[i].Slug >= in.CursorBundle })
	}
	views = []TaskView{}
	for i := from; i < len(kept) && next == "" && len(views) < limit; i++ {
		b := kept[i]
		repo, err := s.storeOf(ctx, b)
		if err != nil {
			return nil, "", "", err
		}
		room := limit - len(views)
		q := store.TypedQuery{Prefix: NormalizePath(in.Prefix), Statuses: taskStatuses(in.Status), Assignee: normalizeLogin(in.Assignee), Unassigned: in.Unassigned, Limit: room + 1}
		// The path the cursor names is a place in the cursor's own bundle alone: a bundle that is gone, or a bundle the
		// listing reaches after it, starts from its first row — the cursor's path would cut its tasks away.
		if i == from && in.Cursor != "" && b.Slug == in.CursorBundle {
			q.After = in.Cursor
		}
		rows, err := repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, q)
		if err != nil {
			return nil, "", "", wrap("list tasks", err)
		}
		if len(rows) > room {
			rows, nextBundle, next = rows[:room], b.Slug, rows[room-1].Path
		}
		got, err := s.taskViews(ctx, b, rows)
		if err != nil {
			return nil, "", "", err
		}
		for j := range got {
			got[j].Bundle = b.Slug
		}
		views = append(views, got...)
	}
	if next == "" && len(views) == limit {
		nextBundle, next = views[len(views)-1].Bundle, views[len(views)-1].Path
	}
	return views, nextBundle, next, nil
}

// taskViews is the second half of a task listing and of the board: the
// dependencies of the rows (the ones not done yet), whether each is ready,
// the lease when one is live, and how many notes the journal carries. Three
// reads, whatever the rows.
func (s *Service) taskViews(ctx context.Context, b *store.Bundle, rows []store.TypedConcept) ([]TaskView, error) {
	views, _, err := s.taskViewsWith(ctx, b, rows, false)
	return views, err
}

// taskViewsWith is taskViews carrying the newest note of each row's journal
// when heads is set: the board's cards show it beside the count, a listing
// shows the count alone.
func (s *Service) taskViewsWith(ctx context.Context, b *store.Bundle, rows []store.TypedConcept, heads bool) ([]TaskView, map[int64]store.TaskNote, error) {
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, err
	}
	ids := conceptIDs(rows)
	deps, err := repo.ListDependsOn(ctx, ids)
	if err != nil {
		return nil, nil, wrap("list dependencies", err)
	}
	leases, err := repo.ListTaskLeases(ctx, b.ID)
	if err != nil {
		return nil, nil, wrap("list task leases", err)
	}
	counts, last, err := s.taskNotes(ctx, repo, ids, heads)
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
// when heads is set the newest note of each; nil otherwise.
func (s *Service) taskNotes(ctx context.Context, repo store.Tasks, ids []int64, heads bool) (counts map[int64]int, last map[int64]store.TaskNote, err error) {
	if heads {
		if counts, last, err = repo.TaskNoteHeads(ctx, ids); err != nil {
			return nil, nil, wrap("task note heads", err)
		}
		return counts, last, nil
	}
	if counts, err = repo.CountTaskNotes(ctx, ids); err != nil {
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
// with the ones not done yet, whether it is ready, and the lease when one is live.
func taskView(r *store.TypedConcept, notes int, deps []store.DependencyEdge, live map[int64]store.TaskLease) TaskView {
	v := TaskView{Path: r.Path, Title: r.Title, Status: okf.TaskStatusOf(r.Status), Version: r.Version, DependsOn: []string{}, Notes: notes}
	if r.Rank != nil {
		v.Rank = *r.Rank
	}
	v.Assign = r.Assignee
	v.Receipt, v.ReceiptReason = receiptOf(r.Frontmatter)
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

// validateTaskFilter refuses a status outside the vocabulary and a prefix or cursor that cannot be a path.
func validateTaskFilter(in TaskFilter) error { //nolint:gocritic // hugeParam: a TaskFilter by value: the question asked, never a state to change
	if in.Status != "" && in.Status != taskFilterAll && !okf.IsTaskStatus(in.Status) {
		return fmt.Errorf("%w: unknown status %q", ErrInvalidTask, in.Status)
	}
	for _, p := range []string{in.Prefix, in.Cursor} {
		if p == "" {
			continue
		}
		if err := validatePath(p); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidTask, err)
		}
	}
	if in.Assignee != "" && !ValidLogin(in.Assignee) {
		return fmt.Errorf("%w: the addressee is not a login: %q", ErrInvalidTask, in.Assignee)
	}
	if in.Unassigned && in.Assignee != "" {
		return fmt.Errorf("%w: the tasks addressed to nobody are asked by unassigned alone, never beside an addressee", ErrInvalidTask)
	}
	return nil
}

// taskFilterAll is the TaskFilter.Status that asks for every status.
const taskFilterAll = "all"

// taskStatuses is the status filter as the store compares it: the open work
// by default, every status for "all".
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

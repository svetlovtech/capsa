package service

// The order of the board: a rank a move writes, the column a task is read in, and the ranks of a board that has none

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ReorderInput is a reorder of one task: the rank it takes, or the task of its column it goes before — exactly one of the two.
type ReorderInput struct {
	Rank   *int64
	Before *string
}

// ReorderResult is a reorder's answer: the rank the task has now, and how many tasks of its column were renumbered to
// make room — one already at the rank the spread gives it is not written, and is not one.
type ReorderResult struct {
	Rank       int64 `json:"rank"`
	Renumbered int   `json:"renumbered"`
}

// rankStep is the step of a renumbered column: 10 000 between neighbours.
const rankStep = 10_000

// ReorderTask moves a task in the board's order: the board is the only hand
// that arranges the queue — agents honour it. A rank given is taken as it
// is. A task named in Before stands for a place: the moved task takes a
// rank between it and the task before it in the column. When no integer is
// between the neighbours, or a task of the column has no rank, the column
// is renumbered by rankStep in its own order first, in the same call: no
// row of the feed for a renumbered task, and the reorder's own row carries
// the count. The renumber is under the lease rule as the rank's own write
// is: a task of the column that another token's lease holds and whose rank
// would change refuses the reorder — and the renumber — with ErrLeaseHeld,
// naming the task and the holder, and nothing is written. The reorder
// itself is one guarded set of the property under the lease rule: another
// token's lease refuses it with ErrLeaseHeld. No version, no content.
func (s *Service) ReorderTask(ctx context.Context, tok *store.Token, slug, conceptPath string, in ReorderInput) (*ReorderResult, error) {
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	run := func(ctx context.Context, b *store.Bundle, repo store.Store) (*ReorderResult, error) {
		c, err := s.task(ctx, repo, b, conceptPath)
		if err != nil {
			return nil, err
		}
		if (in.Rank == nil) == (in.Before == nil) {
			return nil, fmt.Errorf("%w: a reorder names a rank or a task to go before, exactly one of the two", ErrInvalidTask)
		}
		var (
			target     int64
			renumbered int
		)
		extra := map[string]any{}
		if in.Rank == nil {
			before := NormalizePath(*in.Before)
			target, renumbered, extra, err = s.rankBefore(ctx, repo, tok, b, c.Status, before, c.Path)
			if err != nil {
				return nil, err
			}
		} else {
			target = *in.Rank
		}
		if err := s.setTaskRank(ctx, repo, tok, b, c, target, extra); err != nil {
			return nil, err
		}
		return &ReorderResult{Rank: target, Renumbered: renumbered}, nil
	}
	// A reorder that waited for a move of the base is made again in the base's database.
	out, err := run(ctx, b, repo)
	if errors.Is(err, store.ErrMoved) {
		return onMoved(ctx, s, b, run)
	}
	return out, err
}

// rankBefore is the rank a task takes to stand before `before` in the column
// of its status, with how many tasks that renumbered and what the reorder's
// audit row says of it: the task it goes before always, the count only when
// the column was renumbered. The renumber is the token's.
func (s *Service) rankBefore(ctx context.Context, repo store.Store, tok *store.Token, b *store.Bundle, status, before, path string) (target int64, renumbered int, extra map[string]any, err error) {
	extra = map[string]any{"before": before}
	rows, err := repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Statuses: []string{status}})
	if err != nil {
		return 0, 0, nil, wrap("list the column", err)
	}
	col := taskColumn(rows)
	i := slices.IndexFunc(col, func(t store.TypedConcept) bool { return t.Path == before })
	if i < 0 {
		return 0, 0, nil, fmt.Errorf("%w: %s is not a task of the column %s belongs to", ErrInvalidTask, before, path)
	}
	var prev *int64
	if i > 0 {
		prev = col[i-1].Rank
	}
	target, ok := rankBetween(prev, col[i].Rank)
	if !ok {
		// The column is spread by rankStep in the order it has.
		renumbered, err = s.renumberColumn(ctx, repo, tok, col)
		if err != nil {
			return 0, 0, nil, err
		}
		extra["renumbered"] = renumbered
		target = int64(i)*rankStep + rankStep/2
	}
	return target, renumbered, extra, nil
}

// rankBetween is the rank between a task of a column and the one ahead of
// it. ok is false when there is none to take — the column is renumbered then.
func rankBetween(prev, next *int64) (target int64, ok bool) {
	switch {
	case prev == nil && next != nil:
		return *next - rankStep, true
	case prev != nil && next != nil && *next-*prev > 1:
		return *prev + (*next-*prev)/2, true
	}
	return 0, false
}

// renumberColumn spreads a column by rankStep in its own order, as the token
// and under the lease rule of a put: a task another token's lease holds
// refuses the renumber whole — nothing is written — and the refusal is the
// one the rank's own write answers, naming the task and the holder. A task
// already at the rank the spread gives it is not written, so it refuses
// nothing. It returns how many ranks it changed.
func (s *Service) renumberColumn(ctx context.Context, repo store.Tasks, tok *store.Token, col []store.TypedConcept) (int, error) {
	moves := make([]store.TaskRank, 0, len(col))
	for j := range col {
		becomes := int64(j+1) * rankStep
		if col[j].Rank != nil && *col[j].Rank == becomes {
			continue
		}
		moves = append(moves, store.TaskRank{ID: col[j].ID, Path: col[j].Path, Was: col[j].Rank, Becomes: becomes})
	}
	n, err := repo.RenumberTaskRanks(ctx, tok.ID, moves)
	if held, ok := errors.AsType[*store.LeaseHeldError](err); ok {
		return 0, fmt.Errorf("%w: %s is held by %s until %s; the column is not renumbered while the lease stands, and the reorder is asked again once it is gone",
			store.ErrLeaseHeld, held.Path, held.Holder, held.Until.UTC().Format(time.RFC3339))
	}
	return n, wrap("renumber the column", err)
}

// setTaskRank writes a task's rank with the reorder's audit row: another
// token's lease refuses the write and the refusal names the holder.
func (s *Service) setTaskRank(ctx context.Context, repo store.Tasks, tok *store.Token, b *store.Bundle, c *store.Concept, target int64, extra map[string]any) error {
	err := repo.SetTaskRank(ctx, c.ID, target, tok.ID, store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Extra: extra}, b, c.Path)
	if held, ok := errors.AsType[*store.LeaseHeldError](err); ok {
		return fmt.Errorf("%w: %s is held by %s until %s; the holder reorders freely, and the task is free once the lease runs out",
			store.ErrLeaseHeld, c.Path, held.Holder, held.Until.UTC().Format(time.RFC3339))
	}
	return wrap("set task rank", err)
}

// taskColumn is a column of the board in its order: the tasks by rank, a
// tie in path order, and a task without a rank last.
func taskColumn(rows []store.TypedConcept) []store.TypedConcept {
	col := slices.Clone(rows)
	slices.SortFunc(col, func(a, b store.TypedConcept) int {
		switch {
		case a.Rank == nil && b.Rank != nil:
			return 1
		case a.Rank != nil && b.Rank == nil:
			return -1
		case a.Rank != nil && b.Rank != nil && *a.Rank != *b.Rank:
			if *a.Rank < *b.Rank {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return col
}

// FillTaskRanks is the pass at the server's start that gives every task
// written before the rank existed its rank: `created_at`, so the board is
// in creation order where nobody arranged it. It writes no content and no
// transition, so no row.
func (s *Service) FillTaskRanks(ctx context.Context) (int, error) {
	n, err := sum(ctx, s, "task_ranks", func(ctx context.Context, repo store.Store) (int, error) {
		return repo.FillTaskRanks(ctx)
	})
	return n, wrap("fill task ranks", err)
}

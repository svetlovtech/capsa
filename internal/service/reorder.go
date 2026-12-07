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

// ReorderInput is a reorder of one task (P3g): the rank it takes, or the
// task of its column it goes before — exactly one of the two.
type ReorderInput struct {
	Rank   *int64
	Before *string
}

// ReorderResult is a reorder's answer: the rank the task has now, and how
// many tasks of its column were renumbered to make room — bookkeeping.
type ReorderResult struct {
	Rank       int64 `json:"rank"`
	Renumbered int   `json:"renumbered"`
}

// rankStep is the step of a renumbered column: 10 000 between neighbours.
const rankStep = 10_000

// ReorderTask moves a task in the board's order (P3g; journal 027): the
// board is the only hand that arranges the queue — agents honour it. A rank
// given is taken as it is. A task named in Before stands for a place: the
// moved task takes a rank between it and the task before it in the column —
// the tasks of the moved task's status in its bundle, in the board's order,
// ties in path order. When no integer is between the neighbours, or a task
// of the column has no rank, the column is renumbered by rankStep in its
// own order first, in the same call: bookkeeping — no row of the feed for a
// renumbered task, and the reorder's own row carries the count (ruling of
// 2026-12-05). The reorder is one guarded set of the property under journal
// 021's rule: the holder's token passes, another token's lease refuses it
// with ErrLeaseHeld. No version, no content.
func (s *Service) ReorderTask(ctx context.Context, tok *store.Token, slug, conceptPath string, in ReorderInput) (*ReorderResult, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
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
		target, renumbered, extra, err = s.rankBefore(ctx, b, c.Status, before, c.Path)
		if err != nil {
			return nil, err
		}
	} else {
		target = *in.Rank
	}
	if err := s.setTaskRank(ctx, tok, b, c, target, extra); err != nil {
		return nil, err
	}
	return &ReorderResult{Rank: target, Renumbered: renumbered}, nil
}

// rankBefore is the rank a task takes to stand before `before` in the column
// of its status, with how many tasks that renumbered and what the reorder's
// audit row says of it: the task it goes before always, the count only when
// the column was renumbered — no integer between the neighbours, or a task
// without a rank.
func (s *Service) rankBefore(ctx context.Context, b *store.Bundle, status, before, path string) (target int64, renumbered int, extra map[string]any, err error) {
	extra = map[string]any{"before": before}
	rows, err := s.repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Statuses: []string{status}})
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
		renumbered, err = s.renumberColumn(ctx, col)
		if err != nil {
			return 0, 0, nil, err
		}
		extra["renumbered"] = renumbered
		target = int64(i)*rankStep + rankStep/2
	}
	return target, renumbered, extra, nil
}

// rankBetween is the rank between a task of a column and the one ahead of
// it. ok is false when there is none to take: no integer between the two, or
// a task of the column without a rank — the column is renumbered then.
func rankBetween(prev, next *int64) (target int64, ok bool) {
	switch {
	case prev == nil && next != nil:
		return *next - rankStep, true
	case prev != nil && next != nil && *next-*prev > 1:
		return *prev + (*next-*prev)/2, true
	}
	return 0, false
}

// renumberColumn spreads a column by rankStep in its own order and returns
// how many ranks it changed.
func (s *Service) renumberColumn(ctx context.Context, col []store.TypedConcept) (int, error) {
	moves := make([]store.TaskRank, len(col))
	for j := range col {
		moves[j] = store.TaskRank{ID: col[j].ID, Path: col[j].Path, Was: col[j].Rank, Becomes: int64(j+1) * rankStep}
	}
	n, err := s.repo.RenumberTaskRanks(ctx, moves)
	return n, wrap("renumber the column", err)
}

// setTaskRank writes a task's rank with the reorder's audit row: the
// holder's token passes, another token's lease refuses the write and the
// refusal names the holder and when its lease runs out.
func (s *Service) setTaskRank(ctx context.Context, tok *store.Token, b *store.Bundle, c *store.Concept, target int64, extra map[string]any) error {
	err := s.repo.SetTaskRank(ctx, c.ID, target, tok.ID, store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Extra: extra}, b, c.Path)
	if held, ok := errors.AsType[*store.LeaseHeldError](err); ok {
		return fmt.Errorf("%w: %s is held by %s until %s; the holder reorders freely, and the task is free once the lease runs out",
			store.ErrLeaseHeld, c.Path, held.Holder, held.Until.UTC().Format(time.RFC3339))
	}
	return wrap("set task rank", err)
}

// taskColumn is a column of the board in its order: the tasks by rank, a
// tie in path order, and a task without a rank — a defect the next reorder
// or the fill at the start mends — last, in path order.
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
// written before the rank existed its rank (P3g): `created_at`, so the
// board is in creation order where nobody arranged it — the queue hands out
// the lowest rank first. Idempotent: a second start finds nothing. It
// writes no content and no transition, so — as the relink pass — no row.
func (s *Service) FillTaskRanks(ctx context.Context) (int, error) {
	n, err := s.repo.FillTaskRanks(ctx)
	return n, wrap("fill task ranks", err)
}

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
	if in.Rank != nil {
		target = *in.Rank
	} else {
		before := NormalizePath(*in.Before)
		rows, err := s.repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Statuses: []string{c.Status}})
		if err != nil {
			return nil, wrap("list the column", err)
		}
		col := taskColumn(rows)
		i := slices.IndexFunc(col, func(t store.TypedConcept) bool { return t.Path == before })
		if i < 0 {
			return nil, fmt.Errorf("%w: %s is not a task of the column %s belongs to", ErrInvalidTask, before, c.Path)
		}
		var prev *int64
		if i > 0 {
			prev = col[i-1].Rank
		}
		next := col[i].Rank
		extra["before"] = before
		switch {
		case prev == nil && next != nil:
			target = *next - rankStep
		case prev != nil && next != nil && *next-*prev > 1:
			target = *prev + (*next-*prev)/2
		default:
			// Neighbours with no integer between them, or a task without a
			// rank: the column is spread by rankStep in the order it has.
			moves := make([]store.TaskRank, len(col))
			for j := range col {
				moves[j] = store.TaskRank{ID: col[j].ID, Path: col[j].Path, Was: col[j].Rank, Becomes: int64(j+1) * rankStep}
			}
			if renumbered, err = s.repo.RenumberTaskRanks(ctx, moves); err != nil {
				return nil, wrap("renumber the column", err)
			}
			extra["renumbered"] = renumbered
			target = int64(i)*rankStep + rankStep/2
		}
	}
	err = s.repo.SetTaskRank(ctx, c.ID, target, tok.ID, store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Extra: extra}, b, c.Path)
	if err != nil {
		if held, ok := errors.AsType[*store.LeaseHeldError](err); ok {
			return nil, fmt.Errorf("%w: %s is held by %s until %s; the holder reorders freely, and the task is free once the lease runs out",
				store.ErrLeaseHeld, c.Path, held.Holder, held.Until.UTC().Format(time.RFC3339))
		}
		return nil, wrap("set task rank", err)
	}
	return &ReorderResult{Rank: target, Renumbered: renumbered}, nil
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

package service

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The board of a bundle's tasks (journal 027, 4): one read, every column.
// A card is a task of the listing in the board's order (P3g: by rank, a tie
// in path order); no move is made here — a move is the transition an agent
// would make, through the service's own methods, under the same lease,
// version and audit row. The task journal is a default taken, not a
// decision: a note is a separate node behind the task (P3b).

// boardStatuses are the columns, in the order the board shows them.
var boardStatuses = []string{okf.TaskOpen, okf.TaskInProgress, okf.TaskDone, okf.TaskFailed, okf.TaskCancelled}

// TaskBoard is every column of a bundle's board in one answer.
type TaskBoard struct {
	Bundle  string        `json:"bundle"`
	Columns []BoardColumn `json:"columns"`
	// Total is every task of the bundle.
	Total int `json:"total"`
	// Next is the first ready card of the open column in its order: what
	// task_claim next takes. Empty when nothing is ready.
	Next string `json:"next"`
}

// BoardColumn is one status column: its count and its first cards.
type BoardColumn struct {
	Status string `json:"status"`
	// Count is every task in the column.
	Count int `json:"count"`
	// Cards are the first tasks in the column's order, at most the limit.
	Cards []BoardCard `json:"cards"`
	// More says the column has cards past its page: the rest is the
	// listing's, asked for by that status and its cursor.
	More bool `json:"more"`
}

// BoardCard is a task on the board: the listing's view, and beside it what
// the card shows of its dependencies — their titles.
type BoardCard struct {
	TaskView
	// WaitsFor are the dependencies not done yet: what the card says it
	// waits for, by the tasks' names.
	WaitsFor []BoardDep `json:"waits_for"`
}

// BoardDep is a dependency as the board names it.
type BoardDep struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// TaskBoard answers the board of a bundle's tasks: every column with its
// count and its first limit cards (0: the default page, at most the
// largest) in the board's order. One listing of the tasks, then the reads
// the listing makes for its rows — once, for the cards shown. A column's
// count is had by counting its tasks: no counter exists, and none is added
// (a counter is a conflict under parallel writers). A bundle the token may
// not read answers ErrNoBundle, like an unknown one.
func (s *Service) TaskBoard(ctx context.Context, tok *store.Token, slug string, limit int) (*TaskBoard, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultTaskPage
	}
	limit = min(limit, maxTaskPage)
	rows, err := s.repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{})
	if err != nil {
		return nil, wrap("board tasks", err)
	}
	cols := make([][]store.TypedConcept, len(boardStatuses))
	at := make(map[string]int, len(boardStatuses))
	titles := make(map[string]string, len(rows))
	for i, st := range boardStatuses {
		at[st] = i
	}
	for i := range rows {
		r := &rows[i]
		titles[r.Path] = r.Title
		if ci, ok := at[okf.TaskStatusOf(r.Status)]; ok {
			cols[ci] = append(cols[ci], *r) // a status outside the vocabulary is no column
		}
	}
	board := &TaskBoard{Bundle: b.Slug, Total: len(rows), Columns: make([]BoardColumn, len(boardStatuses))}
	var shown []store.TypedConcept
	for i := range cols {
		col := taskColumn(cols[i])
		board.Columns[i] = BoardColumn{Status: boardStatuses[i], Count: len(col), Cards: []BoardCard{}, More: len(col) > limit}
		shown = append(shown, col[:min(len(col), limit)]...)
	}
	views, err := s.taskViews(ctx, b, shown)
	if err != nil {
		return nil, err
	}
	for i := range views {
		ci := at[views[i].Status]
		card := BoardCard{TaskView: views[i], WaitsFor: []BoardDep{}}
		for _, p := range views[i].BlockedBy {
			card.WaitsFor = append(card.WaitsFor, BoardDep{Path: p, Title: titles[p]})
		}
		board.Columns[ci].Cards = append(board.Columns[ci].Cards, card)
	}
	first := board.Columns[0].Cards
	for i := range first {
		if first[i].Ready {
			board.Next = first[i].Path
			break
		}
	}
	return board, nil
}

// MoveInput is one move on the board: the task and the column it goes to.
type MoveInput struct {
	Path string `json:"path"`
	// To is the column the card goes to: a task status.
	To string `json:"to"`
	// Reason is the outcome written by a move to failed.
	Reason string `json:"reason"`
}

// MoveTask is a drag: the transition its arrow means, and no other write.
// Open → in progress is a claim by the caller's token; in progress → done is
// complete, → failed is fail, → open is release; a closed task (done,
// failed, cancelled) → open is reopen, → in progress is a reopen and then a
// claim — two transitions, each its own version and audit row, so a claim
// refused after the reopen leaves the task open, and the answer says why;
// any open or in-progress task → cancelled is cancel. Every rule of the
// transition holds: only the holder completes, fails or releases, and a
// write under another token's lease is refused. The caller reads the card
// again on a refusal: a drag is a wish until the answer comes.
func (s *Service) MoveTask(ctx context.Context, tok *store.Token, slug string, in MoveInput) (*ConceptView, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, in.Path)
	if err != nil {
		return nil, err
	}
	if in.To == "" || !okf.IsTaskStatus(in.To) {
		return nil, fmt.Errorf("%w: unknown column %q", ErrInvalidTask, in.To)
	}
	from, to := okf.TaskStatusOf(c.Status), okf.TaskStatusOf(in.To)
	if from == to {
		return nil, fmt.Errorf("%w: %s is already %s", ErrInvalidTask, c.Path, to)
	}
	switch to {
	case okf.TaskCancelled:
		return s.CancelTask(ctx, tok, b.Slug, c.Path, "")
	case okf.TaskOpen:
		if from == okf.TaskInProgress {
			return s.ReleaseTask(ctx, tok, b.Slug, c.Path, "")
		}
		return s.ReopenTask(ctx, tok, b.Slug, c.Path, "")
	case okf.TaskInProgress:
		if from == okf.TaskOpen {
			return s.claimFor(ctx, tok, b.Slug, c.Path)
		}
		if _, err := s.ReopenTask(ctx, tok, b.Slug, c.Path, ""); err != nil {
			return nil, err
		}
		return s.claimFor(ctx, tok, b.Slug, c.Path)
	case okf.TaskDone:
		return s.CompleteTask(ctx, tok, b.Slug, c.Path, "")
	default: // failed
		return s.FailTask(ctx, tok, b.Slug, c.Path, "", in.Reason)
	}
}

// claimFor is the claim of a move to in progress: the view of the claimed
// task.
func (s *Service) claimFor(ctx context.Context, tok *store.Token, slug, path string) (*ConceptView, error) {
	got, err := s.ClaimTask(ctx, tok, slug, path, "")
	if err != nil {
		return nil, err
	}
	return got.ConceptView, nil
}

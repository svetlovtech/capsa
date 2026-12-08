package service

// Consolidation: the agent decides, capsa proposes, and capsa calls no model
// memory_remember appends an episode, and until now nothing
// read the log back. From here the queue lists what waits — grouped by the
// likeness of their backlog vectors, each group with the concepts it is
// nearest to as candidates, which are suggestions and not decisions. An
// agent reads a page, writes what it decides (memory_put or memory_edit
// with DerivedFrom: a draft, an edit, a review task — never a deprecation),
// and marks the page handled: applied, noop or review. Nothing here edits
// a concept, retires one, or calls a model; a write that comes out of a page
// goes through the write paths and their rules, like any other.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The outcomes of a mark.
const (
	OutcomeApplied = "applied"
	OutcomeNoop    = "noop"
	OutcomeReview  = "review"
)

// Consolidation errors. The transports map the invalid ones to 400,
// ErrHumanReviewed to 409; a foreign episode is store.ErrNotFound.
var (
	// ErrInvalidInbox marks an inbox read that cannot be answered: a cursor
	// or an offset that makes no sense.
	ErrInvalidInbox = errors.New("capsa: invalid inbox request")
	// ErrInvalidConsolidation marks a mark that cannot be made: an outcome
	// that is not one of the three, no episodes or too many, `applied`
	// without paths, `review` without a task.
	ErrInvalidConsolidation = errors.New("capsa: invalid consolidation request")
)

// ConsolidateResult is what a mark did.
type ConsolidateResult struct {
	Bundle string `json:"bundle"`
	// Marked is the episodes that waited and are consolidated now; Already
	// those that were consolidated before — the call is idempotent, so a
	// retried mark is safe.
	Marked    []int64    `json:"marked"`
	Already   []int64    `json:"already"`
	Remaining int        `json:"remaining"`
	OldestAt  *time.Time `json:"oldest_at,omitempty"`
	// Filed is what became of each episode of a file (outcome file):
	// appended, created or left. Absent on any other mark.
	Filed []FiledEpisode `json:"filed,omitempty"`
}

// Consolidate marks episodes consolidated, so the inbox stops listing them.
// The outcome says what became of them: applied (concepts were written for
// them, and every path is a concept of the bundle), noop (nothing to add),
// review (a task of the bundle holds them). It changes no concept and
// deletes nothing; the episode's text stays. All-or-nothing: an id that is
// not an episode of the bundle refuses the call with nothing marked, and an
// id consolidated already is reported under Already, so a retried mark is
// safe. The mark and its audit row (`episode.consolidate`, identifiers
// only) are one transaction.
func (s *Service) Consolidate(ctx context.Context, tok *store.Token, slug string, ids []int64, outcome string, paths []string, task string) (*ConsolidateResult, error) {
	if err := checkMark(ids, outcome); err != nil {
		return nil, err
	}
	paths = slices.Compact(slices.Sorted(slices.Values(paths)))
	b, err := s.bundleToMark(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	if err := s.checkMarkNames(ctx, b, outcome, paths, task); err != nil {
		return nil, err
	}
	audit := &store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: "episode.consolidate", Extra: markExtra(paths, task)}
	marked, already, err := s.repo.MarkEpisodesConsolidated(ctx, b.ID, ids, outcome, paths, task, audit)
	if err != nil {
		return nil, wrap("consolidate", err)
	}
	return s.markResult(ctx, b, slug, outcome, marked, already)
}

// checkMark is what a mark must hold before anything is read: its episodes —
// one to MaxConsolidate ids, each 1 or more — and its outcome, one of the
// three.
func checkMark(ids []int64, outcome string) error {
	if len(ids) == 0 || len(ids) > MaxConsolidate {
		return fmt.Errorf("%w: 1..%d episodes, got %d", ErrInvalidConsolidation, MaxConsolidate, len(ids))
	}
	for _, id := range ids {
		if id <= 0 {
			return fmt.Errorf("%w: an episode id is 1 or more, got %d", ErrInvalidConsolidation, id)
		}
	}
	switch outcome {
	case OutcomeApplied, OutcomeNoop, OutcomeReview:
	default:
		return fmt.Errorf("%w: an outcome is %q, %q or %q; got %q", ErrInvalidConsolidation, OutcomeApplied, OutcomeNoop, OutcomeReview, outcome)
	}
	return nil
}

// bundleToMark is the bundle a mark is of, for a token that may write and
// may write in it: the scope first, then the bundle — an unknown one answers
// not found — then the restriction, which refuses.
func (s *Service) bundleToMark(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := allowed(tok, b); err != nil {
		return nil, err
	}
	return b, nil
}

// checkMarkNames is what an outcome names, once the bundle is known:
// `applied` the concepts written for the episodes, `review` the task that
// holds them; `noop` names nothing.
func (s *Service) checkMarkNames(ctx context.Context, b *store.Bundle, outcome string, paths []string, task string) error {
	switch outcome {
	case OutcomeApplied:
		return s.checkMarkPaths(ctx, b, paths)
	case OutcomeReview:
		return s.checkMarkTask(ctx, b, task)
	}
	return nil
}

// checkMarkPaths is what `applied` names: at least one path, each a valid
// path and a concept of the bundle.
func (s *Service) checkMarkPaths(ctx context.Context, b *store.Bundle, paths []string) error {
	if len(paths) == 0 {
		return fmt.Errorf("%w: %s names the concepts written for the episodes, and none was given", ErrInvalidConsolidation, OutcomeApplied)
	}
	for _, p := range paths {
		if err := ValidatePath(p); err != nil {
			return fmt.Errorf("%w: %q", ErrInvalidConsolidation, p)
		}
		if _, err := s.repo.GetConcept(ctx, b.ID, NormalizePath(p)); err != nil {
			return fmt.Errorf("%w: %s is not a concept of bundle %s", store.ErrNotFound, p, b.Slug)
		}
	}
	return nil
}

// checkMarkTask is what `review` names: the task that holds the episodes —
// a valid path, a concept of the bundle, and a Task.
func (s *Service) checkMarkTask(ctx context.Context, b *store.Bundle, task string) error {
	if task == "" {
		return fmt.Errorf("%w: %s names the review task that holds the episodes, and none was given", ErrInvalidConsolidation, OutcomeReview)
	}
	if err := ValidatePath(task); err != nil {
		return fmt.Errorf("%w: %q", ErrInvalidConsolidation, task)
	}
	t, err := s.repo.GetConcept(ctx, b.ID, NormalizePath(task))
	if err != nil {
		return fmt.Errorf("%w: the review task %s is not a concept of bundle %s", store.ErrNotFound, task, b.Slug)
	}
	if t.Type != okf.TaskType {
		return fmt.Errorf("%w: the review task %s is a %s, not a Task", ErrNotATask, t.Path, t.Type)
	}
	return nil
}

// markExtra is what the mark's audit row says beside the outcome: the paths,
// and the task when one is named — identifiers only.
func markExtra(paths []string, task string) map[string]any {
	extra := map[string]any{"paths": paths}
	if task != "" {
		extra["task"] = NormalizePath(task)
	}
	return extra
}

// markResult is the answer of a mark made: what it marked and what was
// marked before, with the queue it leaves, and the log line.
func (s *Service) markResult(ctx context.Context, b *store.Bundle, slug, outcome string, marked, already []int64) (*ConsolidateResult, error) {
	remaining, oldest, err := s.repo.CountEpisodeQueue(ctx, b.ID)
	if err != nil {
		return nil, wrap("count episode queue", err)
	}
	out := &ConsolidateResult{Bundle: b.Slug, Marked: marked, Already: already, Remaining: remaining}
	if !oldest.IsZero() {
		at := oldest.UTC()
		out.OldestAt = &at
	}
	s.logger.Info("capsa: episodes consolidated", "bundle", slug, "outcome", outcome, "marked", len(marked), "already", len(already), "remaining", remaining)
	return out, nil
}

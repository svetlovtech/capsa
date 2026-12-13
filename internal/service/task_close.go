package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// CompleteTask writes status done as a new version and releases the lease.
// Only the holder may; the holder argument is ignored, as in RenewTask.
func (s *Service) CompleteTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ConceptView, error) {
	return s.closeTask(ctx, tok, slug, conceptPath, okf.TaskDone, "", store.ActionTaskComplete)
}

// FailTask writes status failed as a new version and releases the lease. The reason goes into
// the body under `## Outcome` — content like the rest of the concept. Only the holder may; the
// holder argument is ignored.
func (s *Service) FailTask(ctx context.Context, tok *store.Token, slug, conceptPath, _, reason string) (*ConceptView, error) {
	return s.closeTask(ctx, tok, slug, conceptPath, okf.TaskFailed, reason, store.ActionTaskFail)
}

// closeTask is CompleteTask and FailTask: the status and the outcome are one
// version, and the lease goes after it. A crash in between leaves a closed
// task with a lease the janitor sweeps — never an open task nobody holds.
// The write is conditional on the lease being this token's when it lands.
func (s *Service) closeTask(ctx context.Context, tok *store.Token, slug, conceptPath, status, outcome, action string) (*ConceptView, error) {
	b, _, c, lease, err := s.held(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	return s.closeHeld(ctx, tok, b, c, &lease, status, outcome, action)
}

// closeHeld is the write of complete or fail once held() has said the lease is the token's. It
// is a step of its own so that the guard can be tested against a claim that lands between the check
// and the write.
func (s *Service) closeHeld(ctx context.Context, tok *store.Token, b *store.Bundle, c *store.Concept, lease *store.TaskLease, status, outcome, action string) (*ConceptView, error) {
	v, _, err := s.writeTask(ctx, tok, b.Slug, c, status, &outcome, holdingLease(tok.ID),
		auditAs(action, leaseDetail(lease)))
	if err != nil {
		return nil, err
	}
	repo, rerr := s.storeOf(ctx, b)
	if rerr != nil {
		return nil, rerr
	}
	reason := releaseFailed
	if status == okf.TaskDone {
		reason = releaseCompleted
	}
	s.releaseQuietly(ctx, repo, b, c, tok, reason)
	return v, nil
}

// CancelTask writes status cancelled as a new version. An open task is cancelled by any token
// with the write scope — no lease is involved, and a lease another token left on it refuses the write
// as every put's does. A claimed one (in_progress) is the holder's alone: cancelled without an
// outcome, the lease released after the write. A task in progress with no lease — its holder is gone
// — is free, as it is to a claim.
func (s *Service) CancelTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ConceptView, error) {
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, repo, b, conceptPath)
	if err != nil {
		return nil, err
	}
	st := okf.TaskStatusOf(c.Status)
	if st != okf.TaskOpen && st != okf.TaskInProgress {
		return nil, fmt.Errorf("%w: %s is %s, not open or in progress", ErrInvalidTask, c.Path, st)
	}
	detail, mine, err := s.cancelLease(ctx, repo, tok, c, st == okf.TaskInProgress)
	if err != nil {
		return nil, err
	}
	v, _, err := s.writeTask(ctx, tok, b.Slug, c, okf.TaskCancelled, nil, holdingLease(tok.ID), auditAs(store.ActionTaskCancel, detail))
	if err != nil {
		return nil, err
	}
	if mine {
		s.releaseQuietly(ctx, repo, b, c, tok, releaseReleased)
	}
	return v, nil
}

// cancelLease is the lease's word on a cancel: what the audit row says of it,
// whether it is the caller's own (released after the write), and the
// refusal. A task in progress held by another token is refused with who holds it.
func (s *Service) cancelLease(ctx context.Context, repo store.Store, tok *store.Token, c *store.Concept, inProgress bool) (detail map[string]any, mine bool, err error) {
	lease, has, err := repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return nil, false, wrap("get task lease", err)
	}
	switch {
	case !has:
	case lease.TokenID != tok.ID && inProgress:
		return nil, false, fmt.Errorf("%w: %s is held by another token (%s)", ErrForbidden, c.Path, lease.Holder)
	case lease.TokenID == tok.ID:
		detail = leaseDetail(&lease)
	}
	return detail, has && lease.TokenID == tok.ID, nil
}

// ReopenTask writes status open as a new version: a done, failed or cancelled task is work
// again, by any token with the write scope. A lease left on a closed task is not touched: until the
// janitor clears it, another token's write is refused as every put's is.
func (s *Service) ReopenTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ConceptView, error) {
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, repo, b, conceptPath)
	if err != nil {
		return nil, err
	}
	st := okf.TaskStatusOf(c.Status)
	if st != okf.TaskDone && st != okf.TaskFailed && st != okf.TaskCancelled {
		return nil, fmt.Errorf("%w: %s is %s, not a closed task", ErrInvalidTask, c.Path, st)
	}
	v, _, err := s.writeTask(ctx, tok, b.Slug, c, okf.TaskOpen, nil, auditAs(store.ActionTaskReopen, map[string]any{"from": st}))
	return v, err
}

// writeTask stores the task with the status — and, when outcome is not nil, the `## Outcome`
// section of its body — as a new version, through the path every concept write takes. The write is
// conditional on the version this function read unless the caller named one, so two transitions of one
// task cannot both land.
func (s *Service) writeTask(ctx context.Context, tok *store.Token, slug string, c *store.Concept, status string, outcome *string, opts ...WriteOption) (*ConceptView, store.UpsertConceptResult, error) {
	content, err := setFrontmatterKeys(c.Content, map[string]string{"status": status})
	if err == nil && outcome != nil && strings.TrimSpace(*outcome) != "" {
		if content, err = setOutcome(content, *outcome); err == nil && content != c.Content {
			// The reason is capsa's own change to the body: a new generation.
			content, err = renewGenerated(content, "capsa/"+tok.Name)
		}
	}
	if err != nil {
		return nil, store.UpsertConceptResult{}, fmt.Errorf("rewrite %s: %w", c.Path, err)
	}
	v, _, res, err := s.putConceptResult(ctx, tok, slug, c.Path, content, orExpected(opts, c.Version)...)
	if errors.Is(err, store.ErrLeaseHeld) {
		repo, rerr := s.storeOfSlug(ctx, slug)
		if rerr != nil {
			return nil, res, rerr
		}
		return nil, res, s.leaseTaken(ctx, repo, c, tok)
	}
	return v, res, err
}

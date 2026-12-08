package service

// The lease: a claim, the next ready task, a renewal, a release, and the checks a write under a lease makes

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

func (s *Service) lease() time.Duration {
	if s.cfg.TaskLease > 0 {
		return s.cfg.TaskLease
	}
	return DefaultTaskLease
}

// bundleForTaskWrite resolves the bundle of a task write without creating
// it, and checks the token against it: a token without the write scope is
// refused before anything is read (mayWrite), a foreign bundle is
// ErrForbidden.
func (s *Service) bundleForTaskWrite(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	return b, allowed(tok, b)
}

// task returns the concept at path, which must be a Task. The bundle is the
// caller's: the concept is read by its key, alone.
func (s *Service) task(ctx context.Context, b *store.Bundle, conceptPath string) (*store.Concept, error) {
	c, err := s.repo.GetConceptOf(ctx, b, NormalizePath(conceptPath))
	if err != nil {
		return nil, wrap("get task", err)
	}
	if c.Type != okf.TaskType {
		return nil, fmt.Errorf("%w: %s", ErrNotATask, c.Path)
	}
	return c, nil
}

// ClaimTask takes the lease of a task for the token: the task must be open
// (or in_progress with a lease that ran out: its holder is gone) and every
// dependency done. The lease is taken atomically, then the status in_progress
// is written as a new version. The holder is the token's name unless given.
func (s *Service) ClaimTask(ctx context.Context, tok *store.Token, slug, conceptPath, holder string) (*ClaimedTask, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return nil, wrap("claim task", err)
	}
	var held *store.TaskLease
	if has {
		held = &lease
	}
	if err := claimable(c, held); err != nil {
		return nil, err
	}
	if err := s.checkReady(ctx, c); err != nil {
		return nil, err
	}
	holder, err = taskHolder(holder, tok.Name)
	if err != nil {
		return nil, err
	}
	// The lease is the first request of a sequence whose awaited write is the
	// status in_progress (claimed), or the release of a claim undone: sent
	// Unawaited, the lease is durable with that write, and the claim waits
	// one flush of the write-ahead log where it waited two. The row — the
	// journal's head — rides the claim's own request, as the claimant's
	// three do.
	got, ok, err := s.repo.ClaimTaskRowBy(ctx, c.ID, tok.ID, claimant(ctx, holder), s.lease(), store.Unawaited())
	if err != nil {
		return nil, wrap("claim task", err)
	}
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrTaskClaimed, c.Path)
	}
	return s.claimed(ctx, tok, b, &got, c.Version)
}

// ClaimNextTask is the work queue: it claims one ready task of the bundle,
// the first in path order under the prefix ("" is the whole bundle), where
// ready is open with every dependency done and no live lease. Two workers
// calling it at once get two different tasks. nil (and no error) when
// nothing is ready.
func (s *Service) ClaimNextTask(ctx context.Context, tok *store.Token, slug, prefix, holder string) (*ClaimedTask, error) {
	if prefix = strings.TrimSpace(prefix); prefix != "" {
		if err := ValidatePath(prefix); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidTask, err)
		}
		prefix = NormalizePath(prefix)
	}
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	holder, err = taskHolder(holder, tok.Name)
	if err != nil {
		return nil, err
	}
	got, ok, err := s.repo.ClaimNextReadyTaskIn(ctx, b, prefix, tok.ID, claimant(ctx, holder), s.lease(), store.Unawaited())
	if err != nil {
		return nil, wrap("claim next task", err)
	}
	if !ok {
		return nil, nil
	}
	return s.claimed(ctx, tok, b, &got, got.Version)
}

// claimable reports whether the task can be claimed: open, or in_progress
// with no live lease (its holder died or ran out of time; lease nil is no
// lease row at all). A closed task cannot be, and a live lease belongs to
// someone.
func claimable(c *store.Concept, lease *store.TaskLease) error {
	switch st := okf.TaskStatusOf(c.Status); {
	case st == okf.TaskOpen:
		return nil
	case st == okf.TaskInProgress && (lease == nil || !lease.Live):
		return nil
	case st == okf.TaskInProgress:
		return fmt.Errorf("%w: %s is in progress, held by %s until %s",
			ErrTaskClaimed, c.Path, lease.Holder, lease.LeaseUntil.UTC().Format(time.RFC3339))
	default:
		return fmt.Errorf("%w: %s is %s, not open", ErrTaskNotReady, c.Path, st)
	}
}

// checkReady refuses a task whose dependencies are not all done.
func (s *Service) checkReady(ctx context.Context, c *store.Concept) error {
	deps, err := s.repo.ListDependsOn(ctx, []int64{c.ID})
	if err != nil {
		return wrap("check dependencies", err)
	}
	if blocked := blockedBy(deps); len(blocked) > 0 {
		return fmt.Errorf("%w: %s waits for %s", ErrTaskNotReady, c.Path, strings.Join(blocked, ", "))
	}
	return nil
}

// blockedBy lists, in order, the dependencies of the edges that are not done.
func blockedBy(deps []store.DependencyEdge) []string {
	var out []string
	for _, d := range deps {
		if d.DstStatus != okf.TaskDone {
			out = append(out, d.DstPath)
		}
	}
	return out
}

// claimed finishes a claim whose lease is taken: the status in_progress is
// written as a new version through the ordinary write path. The concept is
// read again first: a task that was closed while the lease was being taken
// — by the holder whose lease ran out, writing its result late — is not
// claimable any more, and the claim is undone. The write is conditional on
// the version the claim read (expected) and on this token holding the
// lease: a change that landed in between refuses it, and the claim is undone
// too. When the read or the write fails the lease is given back, so a claim
// that did not complete leaves nothing behind.
func (s *Service) claimed(ctx context.Context, tok *store.Token, b *store.Bundle, got *store.ClaimedTaskRow, expected int) (*ClaimedTask, error) {
	lease := &got.TaskLease
	c, err := s.task(ctx, b, got.Path)
	if err != nil {
		s.undoClaim(ctx, lease.ConceptID, got.Path, tok)
		return nil, err
	}
	if st := okf.TaskStatusOf(c.Status); st != okf.TaskOpen && st != okf.TaskInProgress {
		s.undoClaim(ctx, c.ID, c.Path, tok)
		return nil, fmt.Errorf("%w: %s is %s, not claimable any more", ErrTaskNotReady, c.Path, st)
	}
	v, _, err := s.writeTask(ctx, tok, b.Slug, c, okf.TaskInProgress, nil, holdingLease(tok.ID), ExpectVersion(expected),
		inBundle(b), justRead(c), auditAs("task.claim", withLease(leaseDetail(lease), "lease_until", lease.LeaseUntil)))
	if err != nil {
		s.undoClaim(ctx, c.ID, c.Path, tok)
		return nil, err
	}
	// The journal's head came back in the claim's own request: the view
	// carries it and no request more is sent for it.
	return &ClaimedTask{ConceptView: v, Holder: lease.Holder, Session: known(lease.Session), Harness: known(lease.Harness),
		Machine: known(lease.Machine), ClaimedAt: lease.ClaimedAt, LeaseExpiresAt: lease.LeaseUntil, Notes: got.Notes}, nil
}

// undoClaim gives a lease back when its claim could not be written, and
// says so when even that failed: the janitor sweeps the lease once it
// expires. The caller's context may be the reason the write failed, so the
// release runs without its cancellation.
func (s *Service) undoClaim(ctx context.Context, conceptID int64, conceptPath string, tok *store.Token) {
	ctx = context.WithoutCancel(ctx)
	if _, err := s.repo.ReleaseTaskLease(ctx, conceptID, tok.ID); err != nil {
		s.logger.Warn("capsa: task claim not written, its lease stays until it expires", "path", conceptPath, "error", err)
	}
}

// RenewTask extends the lease of a task the token holds to now + the lease
// length. No version is written. Only the token that claimed may: another
// token gets ErrForbidden, and a lease that ran out is not extended — claim
// again. The holder argument is accepted for symmetry with the claim and
// ignored: a lease keeps the holder it was taken with.
func (s *Service) RenewTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ClaimedTask, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	lease, ok, err := s.repo.RenewTaskLease(ctx, c.ID, tok.ID, s.lease())
	if err != nil {
		return nil, wrap("renew task", err)
	}
	if !ok {
		return nil, s.leaseLost(ctx, c, tok)
	}
	v, err := s.view(ctx, b, c)
	if err != nil {
		return nil, err
	}
	return &ClaimedTask{ConceptView: v, Holder: lease.Holder, Session: known(lease.Session), Harness: known(lease.Harness),
		Machine: known(lease.Machine), ClaimedAt: lease.ClaimedAt, LeaseExpiresAt: lease.LeaseUntil}, nil
}

// ReleasedTask is a task given back: the task as it stands, and the note
// when the release carried a handoff.
type ReleasedTask struct {
	*ConceptView
	// Note is the handoff, written with the release's version in one
	// request. Absent when the release carried none — and when it wrote no
	// version (the task was open already: nothing changed, no note).
	Note *store.TaskNote `json:"note,omitempty"`
}

// ReleaseTask gives an in_progress task back: status open as a new version,
// the lease released. A worker that gives up calls it; the janitor does the
// same, without a holder, for a worker that died. Only the holder may. A
// release with no handoff is this one.
func (s *Service) ReleaseTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ConceptView, error) {
	out, err := s.releaseTaskWith(ctx, tok, slug, conceptPath, "")
	if err != nil {
		return nil, err
	}
	return out.ConceptView, nil
}

// ReleaseTaskWithHandoff is ReleaseTask carrying a handoff: where the holder
// stopped and what is next, for the holder that claims the task after. The
// text is a note of the task's journal (as NoteTask writes one), 1 to
// store.MaxTaskNoteText characters after trimming — outside that it is
// ErrInvalidTask, before anything is read or written — and it is written in
// the SAME request as the release's version, after it and before the audit
// row: the write's guards, the version read and the lease being this
// token's when it lands, are the note's. So a refused release — not the
// holder, a lease another token took over, a stale version — leaves no
// version, no note and no row, and a retry after another token claimed the
// task cannot write over that claim. The next claim reads the note with the
// journal's head. The row is the release's own (task.release), identifiers
// only — never the text.
func (s *Service) ReleaseTaskWithHandoff(ctx context.Context, tok *store.Token, slug, conceptPath, handoff string) (*ReleasedTask, error) {
	text, err := handoffText(handoff)
	if err != nil {
		return nil, err
	}
	return s.releaseTaskWith(ctx, tok, slug, conceptPath, text)
}

// handoffText is a release's handoff as it is stored: trimmed, "" when the
// caller gave none. A text that is blank, or longer than a note's bound —
// task_note's — is ErrInvalidTask.
func handoffText(handoff string) (string, error) {
	if handoff == "" {
		return "", nil
	}
	text := strings.TrimSpace(handoff)
	if text == "" || utf8.RuneCountInString(text) > store.MaxTaskNoteText {
		return "", fmt.Errorf("%w: a handoff is 1 to %d characters, after trimming", ErrInvalidTask, store.MaxTaskNoteText)
	}
	return text, nil
}

// releaseTaskWith is the release with or without a handoff: held (the
// holder alone), the write, the lease released after — as it always was.
func (s *Service) releaseTaskWith(ctx context.Context, tok *store.Token, slug, conceptPath, handoff string) (*ReleasedTask, error) {
	b, c, lease, err := s.held(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	out, err := s.releaseHeld(ctx, tok, b, c, &lease, handoff)
	if err != nil {
		return nil, err
	}
	s.releaseQuietly(ctx, c, tok)
	return out, nil
}

// releaseHeld is the write of a release once held() has said the lease is
// the token's — a step of its own, as closeHeld is, so that the guard can
// be tested against a claim that lands between the check and the write. The
// handoff, when there is one, rides the write's own request.
func (s *Service) releaseHeld(ctx context.Context, tok *store.Token, b *store.Bundle, c *store.Concept, lease *store.TaskLease, handoff string) (*ReleasedTask, error) {
	v, res, err := s.writeTask(ctx, tok, b.Slug, c, okf.TaskOpen, nil, holdingLease(tok.ID),
		auditAs("task.release", leaseDetail(lease)), WithHandoff(handoff))
	if err != nil {
		return nil, err
	}
	return &ReleasedTask{ConceptView: v, Note: res.Note}, nil
}

// held resolves the bundle, the task and the lease the token holds on it:
// complete, fail and release are the holder's alone. A lease that ran out
// still names its holder until another token takes the task or the janitor
// releases it — work that is done can still be recorded.
func (s *Service) held(ctx context.Context, tok *store.Token, slug, conceptPath string) (*store.Bundle, *store.Concept, store.TaskLease, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, nil, store.TaskLease{}, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, nil, store.TaskLease{}, err
	}
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return nil, nil, store.TaskLease{}, wrap("get task lease", err)
	}
	switch {
	case !has:
		return nil, nil, lease, fmt.Errorf("%w: %s", ErrTaskNotClaimed, c.Path)
	case lease.TokenID != tok.ID:
		return nil, nil, lease, fmt.Errorf("%w: %s is held by another token (%s)", ErrForbidden, c.Path, lease.Holder)
	}
	return b, c, lease, nil
}

// leaseLost explains why a renewal found no live lease of this token.
func (s *Service) leaseLost(ctx context.Context, c *store.Concept, tok *store.Token) error {
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return wrap("get task lease", err)
	}
	switch {
	case !has:
		return fmt.Errorf("%w: %s", ErrTaskNotClaimed, c.Path)
	case lease.TokenID != tok.ID:
		return fmt.Errorf("%w: %s is held by another token (%s)", ErrForbidden, c.Path, lease.Holder)
	default:
		return fmt.Errorf("%w: %s ran out at %s; claim it again", ErrLeaseExpired, c.Path, lease.LeaseUntil.UTC().Format(time.RFC3339))
	}
}

// releaseQuietly deletes the lease once a status write landed, and only says
// so when that failed: the janitor sweeps an expired lease whatever the
// status of its task. The caller's context may be cancelled after the write;
// the release must not depend on it.
func (s *Service) releaseQuietly(ctx context.Context, c *store.Concept, tok *store.Token) {
	if _, err := s.repo.ReleaseTaskLease(context.WithoutCancel(ctx), c.ID, tok.ID); err != nil {
		s.logger.Warn("capsa: task written, its lease stays until it expires", "path", c.Path, "error", err)
	}
}

// leaseTaken explains a task write refused because another token held the
// lease when it ran: the row names the holder — or is gone, and the task is
// free again. Never a success over somebody else's claim.
func (s *Service) leaseTaken(ctx context.Context, c *store.Concept, tok *store.Token) error {
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return fmt.Errorf("%w: %s; the lease could not be read: %w", ErrLeaseExpired, c.Path, err)
	}
	if has && lease.TokenID != tok.ID {
		return fmt.Errorf("%w: %s is held by another token (%s)", ErrForbidden, c.Path, lease.Holder)
	}
	return fmt.Errorf("%w: %s ran out; claim it again", ErrLeaseExpired, c.Path)
}

// taskHolder is the holder of a lease: the caller's, else the token's name.
// It is an identifier, shown in listings and the audit log, never sealed —
// so it is bounded.
func taskHolder(holder, tokenName string) (string, error) {
	holder = strings.TrimSpace(holder)
	if holder == "" {
		return tokenName, nil
	}
	if len(holder) > maxHolder {
		return "", fmt.Errorf("%w: holder is at most %d characters", ErrInvalidTask, maxHolder)
	}
	return holder, nil
}

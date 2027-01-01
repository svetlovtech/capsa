package service

import (
	"context"
	"errors"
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

// bundleForTaskWrite resolves the bundle of a task write without creating it, and checks the token
// against it: a token without the write scope is refused before anything is read (mayWrite); a foreign
// bundle answers as an unknown one.
func (s *Service) bundleForTaskWrite(ctx context.Context, tok *store.Token, slug string) (b *store.Bundle, repo store.Store, err error) {
	if err := mayWrite(tok); err != nil {
		return nil, nil, err
	}
	b, err = s.bundle(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	if err := bundlePolicy(tok, b); err != nil {
		return nil, nil, err
	}
	repo, err = s.storeOf(ctx, b)
	return b, repo, err
}

// task returns the concept at path, which must be a Task; the concept is read by its key, alone.
func (s *Service) task(ctx context.Context, repo store.Concepts, b *store.Bundle, conceptPath string) (*store.Concept, error) {
	c, err := repo.GetConceptOf(ctx, b, NormalizePath(conceptPath))
	if err != nil {
		return nil, wrap("get task", err)
	}
	if c.Type != okf.TaskType {
		return nil, fmt.Errorf("%w: %s", ErrNotATask, c.Path)
	}
	return c, nil
}

// ClaimTask takes the lease of a task for the token: the task must be open
// (or in_progress with a lease that ran out) and every dependency done. The
// lease is taken atomically, then the status in_progress is written as a new version. A claim that waited for a
// move of the base is made again in the base's database (onMoved).
func (s *Service) ClaimTask(ctx context.Context, tok *store.Token, slug, conceptPath, holder string) (*ClaimedTask, error) {
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	run := func(ctx context.Context, b *store.Bundle, repo store.Store) (*ClaimedTask, error) {
		c, err := s.task(ctx, repo, b, conceptPath)
		if err != nil {
			return nil, err
		}
		// A task addressed to an account is its addressee's and nobody's else: the caller's account is the one
		// the token was made for, and a token of the installation has none.
		if c.Assignee != "" && c.Assignee != tok.UserLogin {
			return nil, fmt.Errorf("%w: %s is addressed to %s", ErrForbidden, c.Path, c.Assignee)
		}
		lease, has, err := repo.GetTaskLease(ctx, c.ID)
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
		if err := s.checkReady(ctx, repo, c); err != nil {
			return nil, err
		}
		holder, err := taskHolder(holder, tok.Name)
		if err != nil {
			return nil, err
		}
		// The lease is the first request of a sequence whose next write is the status in_progress, every
		// request committed as it answers.
		got, ok, err := repo.ClaimTaskRowBy(ctx, c.ID, tok.ID, claimant(ctx, holder), s.lease(), store.Unawaited())
		if err != nil {
			return nil, wrap("claim task", err)
		}
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrTaskClaimed, c.Path)
		}
		return s.claimed(ctx, tok, repo, b, &got, c.Version)
	}
	out, err := run(ctx, b, repo)
	if errors.Is(err, store.ErrMoved) {
		return onMoved(ctx, s, b, run)
	}
	return out, err
}

// ClaimNextTask is the work queue: it claims one ready task of the bundle, the first in the board's order
// under the prefix ("" is the whole bundle), and says how many were ready after it (QueueLeft). Two
// workers calling it at once get two different tasks; nil when nothing is ready. A claim that waited for a
// move of the base is made again in the base's database (onMoved).
func (s *Service) ClaimNextTask(ctx context.Context, tok *store.Token, slug, prefix, holder string) (*ClaimedTask, error) {
	if prefix = strings.TrimSpace(prefix); prefix != "" {
		if err := validatePath(prefix); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidTask, err)
		}
		prefix = NormalizePath(prefix)
	}
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	run := func(ctx context.Context, b *store.Bundle, repo store.Store) (*ClaimedTask, error) {
		holder, err := taskHolder(holder, tok.Name)
		if err != nil {
			return nil, err
		}
		got, ok, err := repo.ClaimNextReadyTaskIn(ctx, b, prefix, tok.UserLogin, tok.ID, claimant(ctx, holder), s.lease(), store.Unawaited())
		if err != nil {
			return nil, wrap("claim next task", err)
		}
		if !ok {
			return nil, nil
		}
		claimed, err := s.claimed(ctx, tok, repo, b, &got, got.Version)
		if err != nil {
			return nil, err
		}
		// How many are ready after the one taken, under the same prefix and the same rule: the number an
		// agent asked a listing for before the next claim. A read of its own, after the claim stands: the
		// lease taken is live, so the task is not counted. A count that fails takes nothing from the claim —
		// the answer goes without it — and says so.
		left, err := repo.CountReadyTasksIn(ctx, b, prefix, tok.UserLogin)
		if err != nil {
			s.logger.Warn("capsa: task claimed, the queue under the prefix was not counted", "path", got.Path, "error", err)
		} else {
			claimed.QueueLeft = &left
		}
		return claimed, nil
	}
	out, err := run(ctx, b, repo)
	if errors.Is(err, store.ErrMoved) {
		return onMoved(ctx, s, b, run)
	}
	return out, err
}

// claimable reports whether the task can be claimed: open, or in_progress
// with no live lease. A closed task cannot be, and a live lease belongs to someone.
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
func (s *Service) checkReady(ctx context.Context, repo store.Links, c *store.Concept) error {
	deps, err := repo.ListDependsOn(ctx, []int64{c.ID})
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

// claimed finishes a claim whose lease is taken: the status in_progress is written as a new version
// through the ordinary write path. The concept is read again first: a task closed while the lease was
// being taken is not claimable any more, and the claim is undone. When the read or the write fails, the
// lease is given back.
func (s *Service) claimed(ctx context.Context, tok *store.Token, repo store.Store, b *store.Bundle, got *store.ClaimedTaskRow, expected int) (*ClaimedTask, error) {
	lease := &got.TaskLease
	c, err := s.task(ctx, repo, b, got.Path)
	if err != nil {
		s.undoClaim(ctx, repo, b, lease.ConceptID, got.Path, tok)
		return nil, err
	}
	if st := okf.TaskStatusOf(c.Status); st != okf.TaskOpen && st != okf.TaskInProgress {
		s.undoClaim(ctx, repo, b, c.ID, c.Path, tok)
		return nil, fmt.Errorf("%w: %s is %s, not claimable any more", ErrTaskNotReady, c.Path, st)
	}
	// The addressee is judged again on this read, made under the lease: a task assigned to another account between
	// the caller's read and the lease is not the caller's, and the claim is undone as a task no longer claimable is.
	if c.Assignee != "" && c.Assignee != tok.UserLogin {
		s.undoClaim(ctx, repo, b, c.ID, c.Path, tok)
		return nil, fmt.Errorf("%w: %s is addressed to %s", ErrForbidden, c.Path, c.Assignee)
	}
	v, _, err := s.writeTask(ctx, tok, b.Slug, c, okf.TaskInProgress, nil, holdingLease(tok.ID), ExpectVersion(expected),
		inBundle(b), justRead(c), auditAs(store.ActionTaskClaim, withLease(leaseDetail(lease), "lease_until", lease.LeaseUntil)))
	if err != nil {
		s.undoClaim(ctx, repo, b, c.ID, c.Path, tok)
		return nil, err
	}
	// The journal's head came back in the claim's own request: no request more is sent for it.
	return &ClaimedTask{ConceptView: v, Holder: lease.Holder, Session: known(lease.Session), Harness: known(lease.Harness),
		Machine: known(lease.Machine), ClaimedAt: lease.ClaimedAt, LeaseExpiresAt: lease.LeaseUntil, Notes: got.Notes}, nil
}

// leaseReleaseTimeout bounds the release of a lease made without the caller's cancellation — the home's
// (undoClaim, releaseQuietly) and, when the base moved, the lookup and the release in the base's database
// (releaseMoved) —: a statement that waits holds a fourth of a database's pool, so a release waits this long
// at most, and a lease that stays is the janitor's. The house's five seconds, as the gauge's and the hook's.
// A variable, because the tests shorten it.
var leaseReleaseTimeout = 5 * time.Second

// undoClaim gives a lease back when its claim could not be written, and says so when even that
// failed: the janitor sweeps the lease once it expires. The release runs without the caller's cancellation
// and is bounded (leaseReleaseTimeout): a context that runs out is the error the line says. The base may have
// moved between the lease's taking and the status write — the task is gone from the home's rows then —: the
// home's store answers ErrMoved and the lease is released in the base's database.
func (s *Service) undoClaim(ctx context.Context, repo store.Tasks, b *store.Bundle, conceptID int64, conceptPath string, tok *store.Token) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), leaseReleaseTimeout)
	defer cancel()
	_, err := repo.ReleaseTaskLease(ctx, b.ID, conceptID, tok.ID)
	if errors.Is(err, store.ErrMoved) {
		_, err = s.releaseMoved(ctx, b, conceptID, tok)
	}
	if err != nil {
		s.logger.Warn("capsa: task claim not written, its lease stays until it expires", "path", conceptPath, "error", err)
	}
}

// RenewTask extends the lease of a task the token holds to now + the lease length; no version is
// written. Only the token that claimed may: another token gets ErrForbidden, and a lease that ran out
// is not extended — claim again. A task that is not in progress is not renewed (ErrInvalidTask): the
// refusal comes before the renewal lands and extends nothing. The lease keeps its holder. A renewal that
// waited for a move of the base is made again in the base's database (onMoved).
func (s *Service) RenewTask(ctx context.Context, tok *store.Token, slug, conceptPath string) (*ClaimedTask, error) {
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	run := func(ctx context.Context, b *store.Bundle, repo store.Store) (*ClaimedTask, error) {
		c, err := s.task(ctx, repo, b, conceptPath)
		if err != nil {
			return nil, err
		}
		// The lease first, then the status (inProgress): asked of a lease the read names as the token's own,
		// and before the renewal lands — a refusal extends nothing. The read refuses nothing by itself: a lease
		// the renewal does not find is explained where it stands (leaseLost), in the database the base is in.
		held, has, err := repo.GetTaskLease(ctx, c.ID)
		if err != nil {
			return nil, wrap("get task lease", err)
		}
		if has && held.TokenID == tok.ID {
			if err := inProgress(c, "renew"); err != nil {
				return nil, err
			}
		}
		lease, ok, err := repo.RenewTaskLease(ctx, b.ID, c.ID, tok.ID, s.lease())
		if err != nil {
			return nil, wrap("renew task", err)
		}
		if !ok {
			return nil, s.leaseLost(ctx, repo, c, tok)
		}
		v, err := s.view(ctx, b, c)
		if err != nil {
			return nil, err
		}
		return &ClaimedTask{ConceptView: v, Holder: lease.Holder, Session: known(lease.Session), Harness: known(lease.Harness),
			Machine: known(lease.Machine), ClaimedAt: lease.ClaimedAt, LeaseExpiresAt: lease.LeaseUntil}, nil
	}
	out, err := run(ctx, b, repo)
	if errors.Is(err, store.ErrMoved) {
		return onMoved(ctx, s, b, run)
	}
	return out, err
}

// ReleasedTask is a task given back: the task as it stands, and the note when the release carried
// a handoff.
type releasedTask struct {
	*ConceptView
	// Note is the handoff, written with the release's version in one request.
	// Absent when the release carried none or wrote no version.
	Note *store.TaskNote `json:"note,omitempty"`
}

// ReleaseTask gives an in_progress task back: status open as a new version, the lease released.
// Only the holder may; the janitor does the same, without a holder, for a worker that died.
func (s *Service) ReleaseTask(ctx context.Context, tok *store.Token, slug, conceptPath string) (*ConceptView, error) {
	out, err := s.releaseTaskWith(ctx, tok, slug, conceptPath, "")
	if err != nil {
		return nil, err
	}
	return out.ConceptView, nil
}

// ReleaseTaskWithHandoff is ReleaseTask carrying a handoff: where the holder stopped and what is
// next, for the holder that claims the task after. The text is a note of the task's journal, 1 to
// store.MaxTaskNoteText characters after trimming, written in the SAME request as the release's version:
// a refused release leaves no version, no note and no row, and a retry after another token claimed the
// task cannot write over that claim.
func (s *Service) ReleaseTaskWithHandoff(ctx context.Context, tok *store.Token, slug, conceptPath, handoff string) (*releasedTask, error) {
	text, err := handoffText(handoff)
	if err != nil {
		return nil, err
	}
	return s.releaseTaskWith(ctx, tok, slug, conceptPath, text)
}

// handoffText is a release's handoff as it is stored: trimmed, "" when the
// caller gave none. A blank text or one longer than a note's bound is ErrInvalidTask.
func handoffText(handoff string) (string, error) {
	return noteTextOf(handoff, "a handoff")
}

// noteTextOf is a note a transition carries as it is stored: trimmed, "" when the caller gave none. A blank text or
// one longer than a note's bound is ErrInvalidTask, naming what the caller called it.
func noteTextOf(given, what string) (string, error) {
	if given == "" {
		return "", nil
	}
	text := strings.TrimSpace(given)
	if text == "" || utf8.RuneCountInString(text) > store.MaxTaskNoteText {
		return "", fmt.Errorf("%w: %s is 1 to %d characters, after trimming", ErrInvalidTask, what, store.MaxTaskNoteText)
	}
	return text, nil
}

// releaseTaskWith is the release with or without a handoff: held, the status, the write, the lease
// released after.
func (s *Service) releaseTaskWith(ctx context.Context, tok *store.Token, slug, conceptPath, handoff string) (*releasedTask, error) {
	b, repo, c, lease, err := s.held(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	if err := inProgress(c, "release"); err != nil {
		return nil, err
	}
	out, err := s.releaseHeld(ctx, tok, b, c, &lease, handoff)
	if err != nil {
		return nil, err
	}
	s.releaseQuietly(ctx, repo, b, c, tok, releaseReleased)
	return out, nil
}

// releaseHeld is the write of a release once held() has said the lease is the token's — a step of
// its own, as closeHeld is, so that the guard can be tested against a claim that lands between the check
// and the write.
func (s *Service) releaseHeld(ctx context.Context, tok *store.Token, b *store.Bundle, c *store.Concept, lease *store.TaskLease, handoff string) (*releasedTask, error) {
	v, res, err := s.writeTask(ctx, tok, b.Slug, c, okf.TaskOpen, nil, holdingLease(tok.ID),
		auditAs(store.ActionTaskRelease, leaseDetail(lease)), withHandoff(handoff))
	if err != nil {
		return nil, err
	}
	return &releasedTask{ConceptView: v, Note: res.Note}, nil
}

// held resolves the bundle, the task and the lease the token holds on it: complete, fail and release
// are the holder's alone. A lease that ran out still names its holder until another token takes the
// task — work that is done can still be recorded. The status is asked after the lease and never before
// it (inProgress).
func (s *Service) held(ctx context.Context, tok *store.Token, slug, conceptPath string) (*store.Bundle, store.Store, *store.Concept, store.TaskLease, error) {
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, nil, nil, store.TaskLease{}, err
	}
	c, err := s.task(ctx, repo, b, conceptPath)
	if err != nil {
		return nil, nil, nil, store.TaskLease{}, err
	}
	lease, has, err := repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return nil, nil, nil, store.TaskLease{}, wrap("get task lease", err)
	}
	switch {
	case !has:
		return nil, nil, nil, lease, fmt.Errorf("%w: %s", ErrTaskNotClaimed, c.Path)
	case lease.TokenID != tok.ID:
		return nil, nil, nil, lease, heldByAnother(c.Path, lease.Holder)
	}
	return b, repo, c, lease, nil
}

// inProgress is the status's word on complete, fail, release and a renewal: each is a transition of a
// claimed task and starts from in_progress alone — a closed task stays closed until it is reopened, and
// an open task is not closed or given back under a lease a claim left on it. Asked once the lease is
// the token's (held), never before it: a task nobody holds is not claimed, whatever its status. The
// refusal names the status and the transition; identifiers only.
func inProgress(c *store.Concept, transition string) error {
	if st := okf.TaskStatusOf(c.Status); st != okf.TaskInProgress {
		return fmt.Errorf("%w: %s is %s, not in progress — %s refused", ErrInvalidTask, c.Path, st, transition)
	}
	return nil
}

// heldByAnother answers a task write refused because another token holds the lease: the task and
// the holder alone. It is ErrForbidden to a transport — a refusal, with a refusal's status — while
// its sentence is not the scope's: a person is not told their token may not read a bundle they
// are looking at.
func heldByAnother(path, holder string) error {
	return taskHeldError{path: path, holder: holder}
}

// taskHeldError is ErrForbidden and nothing else: its text is the lease's own.
type taskHeldError struct{ path, holder string }

func (e taskHeldError) Error() string {
	return e.path + " is held by another token (" + e.holder + ")"
}

// Is answers ErrForbidden alone.
func (e taskHeldError) Is(target error) bool { return target == ErrForbidden }

// TaskHeldByAnother says a task write was refused because another token's lease held the task:
// the sentence names the holder, and the task answers a claim once the lease ends.
func TaskHeldByAnother(err error) bool {
	var held taskHeldError
	return errors.As(err, &held)
}

// leaseLost explains why a renewal found no live lease of this token.
func (s *Service) leaseLost(ctx context.Context, repo store.Tasks, c *store.Concept, tok *store.Token) error {
	lease, has, err := repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return wrap("get task lease", err)
	}
	switch {
	case !has:
		return fmt.Errorf("%w: %s; claim it again", ErrTaskNotClaimed, c.Path)
	case lease.TokenID != tok.ID:
		return heldByAnother(c.Path, lease.Holder)
	default:
		return fmt.Errorf("%w: %s ran out at %s; claim it again", ErrLeaseExpired, c.Path, lease.LeaseUntil.UTC().Format(time.RFC3339))
	}
}

// releaseQuietly deletes the lease once a status write landed, and only says so when that failed:
// the janitor sweeps an expired lease whatever the status of its task. A lease it took is counted by
// the reason that released it. The status may have been written in the base's database — the base was
// moved after the task was read, or while the write waited — while repo is the home's: the home answers ErrMoved
// at the registry's row, found by the base's id, and the lease is released there (releaseMoved). The release
// runs without the caller's cancellation and is bounded (leaseReleaseTimeout): a context that runs out is the
// error the line says.
func (s *Service) releaseQuietly(ctx context.Context, repo store.Tasks, b *store.Bundle, c *store.Concept, tok *store.Token, reason string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), leaseReleaseTimeout)
	defer cancel()
	gone, err := repo.ReleaseTaskLease(ctx, b.ID, c.ID, tok.ID)
	if errors.Is(err, store.ErrMoved) {
		gone, err = s.releaseMoved(ctx, b, c.ID, tok)
	}
	switch {
	case err != nil:
		s.logger.Warn("capsa: task written, its lease stays until it expires", "path", c.Path, "error", err)
	case gone:
		countsOf().releases.With(reason).Inc()
	}
}

// leaseTaken explains a task write refused because another token held the lease when it ran: the
// row names the holder — or is gone, and the task is free again.
func (s *Service) leaseTaken(ctx context.Context, repo store.Tasks, c *store.Concept, tok *store.Token) error {
	lease, has, err := repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return fmt.Errorf("%w: %s; the lease could not be read: %w", ErrLeaseExpired, c.Path, err)
	}
	if has && lease.TokenID != tok.ID {
		return heldByAnother(c.Path, lease.Holder)
	}
	return fmt.Errorf("%w: %s ran out; claim it again", ErrLeaseExpired, c.Path)
}

// taskHolder is the holder of a lease: the caller's, else the token's name.
// It is an identifier, shown in listings and the audit log, so it is bounded.
func taskHolder(holder, tokenName string) (string, error) {
	holder = strings.TrimSpace(holder)
	if holder == "" {
		return tokenName, nil
	}
	if utf8.RuneCountInString(holder) > maxHolder {
		return "", fmt.Errorf("%w: holder is at most %d characters", ErrInvalidTask, maxHolder)
	}
	return holder, nil
}

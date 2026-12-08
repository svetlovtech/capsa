package service

// The janitor of leases: the ones that ran out are released, behind a token of its own

import (
	"context"
	"errors"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// janitorToken is what the janitor writes through: a token of the whole
// installation, named for the audit log and the version rows.
var janitorToken = &store.Token{Name: JanitorActor, Scopes: []string{store.ScopeWrite}}

// ReleaseExpiredTasks is the janitor: every in_progress task whose lease ran
// out — or that has no lease at all — goes back to open, as a new version
// written by JanitorActor, and its lease row is gone. A task never stays
// in_progress because a worker died. Returns how many tasks went back.
func (s *Service) ReleaseExpiredTasks(ctx context.Context) (int, error) {
	stale, err := s.repo.ExpireTaskLeases(ctx, taskJanitorBatch)
	if err != nil {
		return 0, wrap("expire task leases", err)
	}
	released := 0
	for _, st := range stale {
		ok, err := s.releaseStale(ctx, st)
		if err != nil {
			return released, err
		}
		if ok {
			released++
		}
	}
	return released, nil
}

// releaseStale is the janitor's write for one task whose lease it released:
// `open`, as a new version of JanitorActor. It is a step of its own so that
// a claim landing between the release and the write can be tested. The
// write is conditional on no lease at all and on the version just read: a
// token that claimed the task after the janitor released it keeps its
// claim, and the janitor does not write `open` over it.
func (s *Service) releaseStale(ctx context.Context, st store.StaleTask) (bool, error) {
	c, err := s.repo.GetConcept(ctx, st.BundleID, st.Path)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil // deleted meanwhile
	}
	if err != nil {
		return false, wrap("get stale task", err)
	}
	if okf.TaskStatusOf(c.Status) != okf.TaskInProgress {
		return false, nil // written back, or closed, by someone else since
	}
	_, _, err = s.writeTask(ctx, janitorToken, st.Slug, c, okf.TaskOpen, nil, asJanitor(),
		auditAs("task.release", map[string]any{"reason": "lease_expired", "holder": st.Holder}))
	if err != nil {
		if !errors.Is(err, store.ErrLeaseHeld) && !errors.Is(err, ErrVersionConflict) {
			s.logger.Warn("capsa: stale task not written back to open; the next pass tries again", "path", c.Path, "error", err)
		}
		return false, nil // claimed again, or changed, since the lease was released: not the janitor's any more
	}
	return true, nil
}

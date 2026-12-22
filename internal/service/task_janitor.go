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
// written by JanitorActor. The same pass announces the live leases inside
// their last third — a row task.lease_soon each, once (AnnounceTaskLeases).
// The leases are read in every database — the home's first, then every base
// that has a database, one after another (walkDatabases) — and a task is read
// and written through the store of its base. Returns how many tasks went back,
// over every database.
func (s *Service) ReleaseExpiredTasks(ctx context.Context) (int, error) {
	released := 0
	err := s.walkDatabases(ctx, "task_leases", func(ctx context.Context, repo store.Store, _ string) error {
		stale, err := repo.ExpireTaskLeases(ctx, taskJanitorBatch)
		if err != nil {
			return wrap("expire task leases", err)
		}
		for _, st := range stale {
			ok, err := s.releaseStale(ctx, repo, st)
			if err != nil {
				return err
			}
			if ok {
				released++
				countsOf().releases.With(releaseExpired).Inc()
			}
		}
		// The announcement beside the release, on the same ticker: a live lease inside its last third is told of
		// once, by a row of the feed. It writes no Task and holds no lease up. The third is of the lease's length —
		// the setting a claim and a renewal are made under, the service's to pass — never of the time since the
		// claim, which a renewal leaves behind.
		if _, err := repo.AnnounceTaskLeases(ctx, taskJanitorBatch, s.lease()/3, store.AuditRow{Actor: JanitorActor}); err != nil {
			return wrap("announce task leases", err)
		}
		return nil
	})
	return released, err
}

// releaseStale is the janitor's write for one task whose lease it released:
// `open`, as a new version of JanitorActor. It is a step of its own so that
// a claim landing between the release and the write can be tested. The
// write is conditional on no lease at all and on the version just read. The
// task is read through repo — the store of the base its lease was released
// on, never the home's for a base in a database of its own.
func (s *Service) releaseStale(ctx context.Context, repo store.Concepts, st store.StaleTask) (bool, error) {
	c, err := repo.GetConcept(ctx, st.BundleID, st.Path)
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
		auditAs(store.ActionTaskRelease, map[string]any{auditKeyReason: "lease_expired", "holder": st.Holder}))
	if err != nil {
		if !errors.Is(err, store.ErrLeaseHeld) && !errors.Is(err, ErrVersionConflict) {
			// The path is an identifier and stays; both values go through oneLine, so neither
			// forges a line of the log. An error's text is not always the server's own: it can
			// carry a name a request gave.
			s.logger.Warn("capsa: stale task not written back to open; the next pass tries again", "path", oneLine(c.Path), "error", oneLine(err.Error()))
		}
		return false, nil // claimed again, or changed, since the lease was released: not the janitor's any more
	}
	return true, nil
}

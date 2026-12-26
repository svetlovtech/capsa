package tasks

import (
	"context"
	"time"

	"github.com/svetlovtech/capsa/internal/worker"
)

// Passes answers the plugin's two rows of the worker's list, built for the door that joins them: the lease
// janitor — in the janitors' block, before every core row — and the ranks' fill at the start, between the
// relink and the notice. The domain stands in the service (docs/plugins-contract.md §5): a row calls it
// through the door, and the root sets the row's plugin from the registry's entry — a plugin's package does
// not spell its own id. A nil door builds the rows and is touched by the run alone.
func (*Plugin) Passes(door worker.Door) []worker.Pass {
	return []worker.Pass{
		worker.NewJanitor("release-expired-tasks", time.Minute, releaseExpiredLeases(door)),
		worker.NewStartPass("fill-task-ranks", time.Minute, fillRanksAtStart(door)),
	}
}

// releaseExpiredLeases is one pass of the lease janitor; it needs no provider. It stands in the list only
// while the tasks plugin is on: a lease that ran out is kept until the plugin is on again, and the next pass
// takes it.
func releaseExpiredLeases(door worker.Door) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		n, err := door.Service().ReleaseExpiredTasks(ctx)
		if err != nil {
			door.Failed(ctx, "capsa: releasing expired task leases", err)
			return door.Stopped(ctx)
		}
		if n > 0 {
			door.Log().Info("capsa: tasks released whose lease ran out", "count", n)
		}
		return nil
	}
}

// fillRanksAtStart gives every task written before the rank existed `created_at` as its rank, so the queue
// sees it. Once a run, at the first tick alone, and in the list only while the tasks plugin is on; a failure
// waits for the next start.
func fillRanksAtStart(door worker.Door) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		filled, err := door.Service().FillTaskRanks(ctx)
		switch {
		case door.Silenced(ctx, err):
		case err != nil:
			door.Log().Warn("capsa: giving tasks their rank at start; the next start tries again", "error", err, "tasks", filled)
		case filled > 0:
			door.Log().Info("capsa: tasks ranked at start", "tasks", filled)
		}
		return door.Stopped(ctx)
	}
}

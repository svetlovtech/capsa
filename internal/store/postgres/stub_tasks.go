package postgres

import (
	"context"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the tasks and their leases.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) AddTaskNote(_ context.Context, _ int64, _, _ string, _ store.AuditRow, _ *store.Bundle, _ string) (store.TaskNote, error) {
	return store.TaskNote{}, notBuilt("AddTaskNote")
}

func (s *Store) ClaimNextReadyTaskIn(_ context.Context, _ *store.Bundle, _, _ string, _ store.Claimant, _ time.Duration, _ ...store.SendOption) (store.ClaimedTaskRow, bool, error) {
	return store.ClaimedTaskRow{}, false, notBuilt("ClaimNextReadyTaskIn")
}

func (s *Store) ClaimTask(_ context.Context, _ int64, _, _ string, _ time.Duration, _ ...store.SendOption) (store.TaskLease, bool, error) {
	return store.TaskLease{}, false, notBuilt("ClaimTask")
}

func (s *Store) ClaimTaskRowBy(_ context.Context, _ int64, _ string, _ store.Claimant, _ time.Duration, _ ...store.SendOption) (store.ClaimedTaskRow, bool, error) {
	return store.ClaimedTaskRow{}, false, notBuilt("ClaimTaskRowBy")
}

func (s *Store) CountTaskNotes(_ context.Context, _ []int64) (map[int64]int, error) {
	return nil, notBuilt("CountTaskNotes")
}

func (s *Store) ExpireTaskLeases(_ context.Context, _ int) ([]store.StaleTask, error) {
	return nil, notBuilt("ExpireTaskLeases")
}

func (s *Store) FillTaskRanks(_ context.Context) (int, error) {
	return 0, notBuilt("FillTaskRanks")
}

func (s *Store) GetTaskLease(_ context.Context, _ int64) (store.TaskLease, bool, error) {
	return store.TaskLease{}, false, notBuilt("GetTaskLease")
}

func (s *Store) ListTaskLeases(_ context.Context, _ string) ([]store.TaskLease, error) {
	return nil, notBuilt("ListTaskLeases")
}

func (s *Store) ListTaskNotes(_ context.Context, _, _ int64, _ int) ([]store.TaskNote, error) {
	return nil, notBuilt("ListTaskNotes")
}

func (s *Store) ReleaseTaskLease(_ context.Context, _ int64, _ string) (bool, error) {
	return false, notBuilt("ReleaseTaskLease")
}

func (s *Store) RenewTaskLease(_ context.Context, _ int64, _ string, _ time.Duration) (store.TaskLease, bool, error) {
	return store.TaskLease{}, false, notBuilt("RenewTaskLease")
}

func (s *Store) RenumberTaskRanks(_ context.Context, _ []store.TaskRank) (int, error) {
	return 0, notBuilt("RenumberTaskRanks")
}

func (s *Store) SetTaskRank(_ context.Context, _, _ int64, _ string, _ store.AuditRow, _ *store.Bundle, _ string) error {
	return notBuilt("SetTaskRank")
}

func (s *Store) TaskNoteHeads(_ context.Context, _ []int64) (counts map[int64]int, heads map[int64]store.TaskNote, err error) {
	return nil, nil, notBuilt("TaskNoteHeads")
}

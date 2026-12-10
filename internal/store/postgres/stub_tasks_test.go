package postgres

import "testing"

// The methods of this family that are not built on PostgreSQL: the tasks and their leases.
// Each answers ErrNotBuilt; the few that answer nothing are here for their file to be whole.
// The list only shrinks: a port takes names off it.
func TestTasksStubs(t *testing.T) {
	familyStubs(t, "tasks", []string{
		"AddTaskNote",
		"ClaimNextReadyTaskIn",
		"ClaimTask",
		"ClaimTaskRowBy",
		"CountTaskNotes",
		"ExpireTaskLeases",
		"FillTaskRanks",
		"GetTaskLease",
		"ListTaskLeases",
		"ListTaskNotes",
		"ReleaseTaskLease",
		"RenewTaskLease",
		"RenumberTaskRanks",
		"SetTaskRank",
		"TaskNoteHeads",
	})
}

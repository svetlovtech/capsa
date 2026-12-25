package store

import "errors"

// ActionTaskReorder is the audit action of a reorder: the board's order
// moved a task — identifiers and numbers only.
const ActionTaskReorder = "task.reorder"

// ErrBadTaskAssign marks a Task whose file carries its addressee in another form than one login as the accounts are
// named. The one write refuses it before anything is written, as the linter warns (okf.TaskAssignMalformed).
var ErrBadTaskAssign = errors.New("capsa: a task's addressee is not one login as the accounts are named")

// TaskRank is one task of a column with the rank it moves to: the id, the
// rank that was read and the one it takes.
type TaskRank struct {
	ID      int64
	Path    string
	Was     *int64 // the rank read; nil when the task had none
	Becomes int64
}

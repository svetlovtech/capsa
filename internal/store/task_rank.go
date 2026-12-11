package store

// ActionTaskReorder is the audit action of a reorder: the board's order
// moved a task — identifiers and numbers only.
const ActionTaskReorder = "task.reorder"

// TaskRank is one task of a column with the rank it moves to: the id, the
// rank that was read and the one it takes.
type TaskRank struct {
	ID      int64
	Path    string
	Was     *int64 // the rank read; nil when the task had none
	Becomes int64
}

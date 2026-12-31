package store

import (
	"errors"
	"fmt"
	"time"
)

// MaxTaskNoteText is the most characters a note's text carries, after
// trimming. The least is one.
const MaxTaskNoteText = 2000

// TaskNotePage is how many notes one page of the journal reads when the
// caller names no limit.
const TaskNotePage = 50

// ActionTaskNote is the audit action of a note: identifiers only — the
// bundle, the task's path and its id. It is how the change feed shows it.
const ActionTaskNote = "task.note"

// TaskNote is one note of a task's journal.
type TaskNote struct {
	// ID is the node's own id: the journal's order, newest last.
	ID int64 `json:"id"`
	// At is when the server wrote it.
	At time.Time `json:"at"`
	// Actor is the id of the token that noted.
	Actor string `json:"actor"`
	Text  string `json:"text"`
}

// ErrInvalidTaskNote marks a note the store refuses before anything is
// sent: empty after trimming, or longer than MaxTaskNoteText.
var ErrInvalidTaskNote = errors.New("capsa: invalid task note")

// LeaseHeldError is ErrLeaseHeld with the things the next holder needs to
// know: who holds the task and until when (the server's clock, as the
// lease names it), and the task's path where the store knows it — a
// renumber's refusal names one task of the column it was given. The holder
// is an identifier — never content.
type LeaseHeldError struct {
	Holder string
	Until  time.Time
	Path   string
}

func (e *LeaseHeldError) Error() string {
	return fmt.Sprintf("%v: %s until %s", ErrLeaseHeld, e.Holder, e.Until.UTC().Format(time.RFC3339))
}

func (e *LeaseHeldError) Unwrap() error { return ErrLeaseHeld }

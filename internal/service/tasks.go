package service

import (
	"errors"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Tasks are concepts of type Task: a lifecycle in the OKF status field, dependencies in
// x-capsa-depends-on, and a lease that makes a claim atomic. Every write goes through PutConcept: one
// version a transition.

// Task errors. The transports map them: ErrNoBundle and store.ErrNotFound to 404, ErrForbidden to
// 403, the invalid ones and ErrNotATask, ErrTaskNotReady to 400, and the conflicts (claimed, not
// claimed, expired) to 409.
var (
	ErrNotATask       = errors.New("capsa: not a task")
	ErrTaskNotReady   = errors.New("capsa: task is not ready")
	ErrTaskClaimed    = errors.New("capsa: task is claimed by another holder")
	ErrTaskNotClaimed = errors.New("capsa: task is not claimed by this token")
	ErrLeaseExpired   = errors.New("capsa: task lease expired")
	ErrInvalidTask    = errors.New("capsa: invalid task request")
)

const (
	// DefaultTaskLease holds a task for this long when none is configured.
	DefaultTaskLease = 15 * time.Minute
	// JanitorActor is the audit actor of the lease janitor: a process.
	janitorActor = "process:lease-janitor"
	// taskJanitorBatch is how many stale tasks one janitor pass handles.
	taskJanitorBatch = 1000
	// maxHolder bounds the holder name: an identifier.
	maxHolder = 100

	defaultTaskPage = 50
	maxTaskPage     = 200

	tasksDir = "tasks"
)

// TaskInput is a new task.
type TaskInput struct {
	// Path is the concept id; empty means tasks/<slug of the title>.
	Path string `json:"path"`
	// Title is required.
	Title string `json:"title"`
	// Description is the one-sentence summary.
	Description string `json:"description"`
	// DependsOn are the dependencies: concept ids of existing tasks of the bundle (a leading slash and a ".md" suffix are accepted).
	DependsOn []string `json:"depends_on"`
	// Body is the work, as markdown.
	Body string `json:"body"`
	// Assign is the addressee: the login of an account of the installation, or empty for nobody — whoever asks
	// may claim the task.
	Assign string `json:"assign"`
}

// TaskFilter narrows ListTasks.
type TaskFilter struct {
	// Status is one of the task statuses. Empty asks for the open work, and
	// "all" for every status: a closed task is history, read when it is asked for.
	Status string `json:"status"`
	// Prefix is a path prefix.
	Prefix string `json:"prefix"`
	// Limit is the page size (0: 50, at most 200).
	Limit int `json:"limit"`
	// Cursor is the path the previous page ended at.
	Cursor string `json:"cursor"`
	// CursorBundle is the bundle Cursor's path is in, for a listing over every bundle: the page goes on from
	// that bundle's place in the order of the slugs.
	CursorBundle string `json:"cursor_bundle"`
	// Assignee keeps the tasks addressed to one account — a login, as the accounts of the installation are
	// named. Empty asks for every task, whoever it is addressed to.
	Assignee string `json:"assignee"`
	// Unassigned keeps the tasks addressed to nobody: whoever asks may claim them. Assignee stays empty beside
	// it — the two together are refused by ErrInvalidTask before anything is read.
	Unassigned bool `json:"-"`
}

// Unknown is what a view says of an identifier no source named: never guessed, and never an empty cell on the board.
const Unknown = "unknown"

// LeaseView is the live lease of a task: who holds it — the holder's name, the session, the
// harness and the machine when a source named them — and from when until when.
type LeaseView struct {
	Holder    string    `json:"holder"`
	Session   string    `json:"session"`
	Harness   string    `json:"harness"`
	Machine   string    `json:"machine"`
	ClaimedAt time.Time `json:"claimed_at"`
	ExpiresAt time.Time `json:"expires_at"`
	// Warned says the janitor announced the lease as about to run out (task.lease_soon): the server said it, and the
	// page words it from here — never from its own clock.
	Warned bool `json:"warned"`
}

func leaseView(l *store.TaskLease) LeaseView {
	return LeaseView{Holder: l.Holder, Session: known(l.Session), Harness: known(l.Harness), Machine: known(l.Machine),
		ClaimedAt: l.ClaimedAt, ExpiresAt: l.LeaseUntil, Warned: l.Announced}
}

// withLease is d with one entry more: when a lease runs out, why it went.
func withLease(d map[string]any, key string, value any) map[string]any {
	d[key] = value
	return d
}

// leaseDetail is what the audit rows of a claim and a release carry of a lease: identifiers only.
func leaseDetail(l *store.TaskLease) map[string]any {
	d := map[string]any{"holder": l.Holder}
	for _, id := range []struct{ name, value string }{{"session", l.Session}, {"harness", l.Harness}, {"machine", l.Machine}} {
		if id.value != "" {
			d[id.name] = id.value
		}
	}
	return d
}

// TaskView is one task of the listing.
type TaskView struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Version int    `json:"version"`
	// DependsOn are the dependencies' paths; BlockedBy the ones not done yet.
	DependsOn []string `json:"depends_on"`
	BlockedBy []string `json:"blocked_by"`
	// Ready is true of an open task with every dependency done and no live lease: what ClaimNextTask hands out.
	Ready bool       `json:"ready"`
	Lease *LeaseView `json:"lease,omitempty"`
	// Notes is how many notes the task's journal carries: a count, never the notes.
	Notes int `json:"notes"`
	// Rank is the task's place in the board's order (`x-capsa-rank`): the lowest ready one is
	// task_claim next's.
	Rank int64 `json:"rank"`
	// Assign is the task's addressee — a login — and absent when the task is addressed to nobody.
	Assign string `json:"assign,omitempty"`
	// Receipt is the addressee's answer to the assign — seen or declined — and absent without one; ReceiptReason is
	// why it was declined, with a decline alone: the assigner reads the answer where the task stands.
	Receipt       string `json:"receipt,omitempty"`
	ReceiptReason string `json:"receipt_reason,omitempty"`
	// Bundle is the bundle the task is in, named by a listing over every bundle alone: one bundle's listing
	// and the board's cards know it already.
	Bundle string `json:"bundle,omitempty"`
}

// ClaimedTask is a task together with the lease that holds it; the view is the concept, content
// included: that is the work.
type ClaimedTask struct {
	*ConceptView
	Holder  string `json:"holder"`
	Session string `json:"session"`
	Harness string `json:"harness"`
	Machine string `json:"machine"`
	// ClaimedAt is when the lease was taken; LeaseExpiresAt when it runs out.
	ClaimedAt      time.Time `json:"claimed_at"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
	// Notes is the head of the task's journal as the claim's own request read it back: the newest
	// notes, newest first. Absent when the task has none or when no claim read it (a renewal).
	Notes []store.TaskNote `json:"notes,omitempty"`
	// QueueLeft is how many tasks were ready under the prefix after this one when the queue handed it out
	// (ClaimNextTask alone; nil on a claim by path and on a renewal). A count for the caller: the admin API's
	// answer does not carry it — the tool's does (queue_left).
	QueueLeft *int `json:"-"`
}

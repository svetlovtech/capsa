package service

import (
	"errors"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Tasks: concepts of type Task with a lifecycle in the OKF status field
// (open → in_progress → done | failed | cancelled), dependencies in the
// x-capsa-depends-on extension key, and a lease that makes a claim atomic.
// Every write goes through PutConcept: one version per transition is the
// history. The lease itself is the store's (store.ClaimTask); this file holds
// the words of the model and the views, task_claim.go and task_close.go the
// transitions around it.

// Task errors. The transports map them: ErrNoBundle and store.ErrNotFound to
// 404, ErrForbidden to 403, the invalid ones and ErrNotATask, ErrTaskNotReady
// to 400, the conflicts (claimed, not claimed, expired) to 409.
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
	// JanitorActor is the audit actor of the lease janitor (§7: a process).
	JanitorActor = "process:lease-janitor"
	// taskJanitorBatch is how many stale tasks one janitor pass handles.
	taskJanitorBatch = 1000
	// maxHolder bounds the holder name: an identifier, stored unsealed.
	maxHolder = 100
	// Pages of ListTasks.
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
	// DependsOn are the dependencies: concept ids of existing tasks of the
	// bundle (a leading slash and a ".md" suffix are accepted).
	DependsOn []string `json:"depends_on"`
	// Body is the work, as markdown.
	Body string `json:"body"`
}

// TaskFilter narrows ListTasks.
type TaskFilter struct {
	// Status is one of the task statuses. Empty asks for the open work —
	// what waits, ready or blocked — and "all" for every status: a closed
	// task is history, read when it is asked for.
	Status string `json:"status"`
	// Prefix is a path prefix.
	Prefix string `json:"prefix"`
	// Limit is the page size (0: 50, at most 200).
	Limit int `json:"limit"`
	// Cursor is the path the previous page ended at.
	Cursor string `json:"cursor"`
}

// Unknown is what a view says of an identifier no source named: never
// guessed, and never an empty cell on the board (P3c).
const Unknown = "unknown"

// LeaseView is the live lease of a task: who holds it — the holder's name,
// and the session, the harness and the machine when a source named them —
// and from when until when.
type LeaseView struct {
	Holder    string    `json:"holder"`
	Session   string    `json:"session"`
	Harness   string    `json:"harness"`
	Machine   string    `json:"machine"`
	ClaimedAt time.Time `json:"claimed_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// leaseView is the lease's view.
func leaseView(l *store.TaskLease) LeaseView {
	return LeaseView{Holder: l.Holder, Session: known(l.Session), Harness: known(l.Harness), Machine: known(l.Machine),
		ClaimedAt: l.ClaimedAt, ExpiresAt: l.LeaseUntil}
}

// withLease is d with one entry more: what an audit row says of a lease beside
// its identifiers — when it runs out, why it went.
func withLease(d map[string]any, key string, value any) map[string]any {
	d[key] = value
	return d
}

// leaseDetail is what the audit rows of a claim and a release carry of a
// lease: identifiers only (rule 1), the three when a source named them.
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
	// Ready is true of an open task with every dependency done and no live
	// lease: what ClaimNextTask hands out.
	Ready bool       `json:"ready"`
	Lease *LeaseView `json:"lease,omitempty"`
	// Notes is how many notes the task's journal carries — where the
	// workers before stopped. A count, never the notes: task_claim's answer
	// carries the newest, the admin API a page, and the board's card the
	// newest beside it (BoardCard.LastNote).
	Notes int `json:"notes"`
	// Rank is the task's place in the board's order — its `x-capsa-rank`:
	// the lowest ready one is task_claim next's. 0 before a rank was given.
	Rank int64 `json:"rank"`
}

// ClaimedTask is a task together with the lease that holds it. The view is
// the concept, content included: that is the work. Renew it before the lease
// runs out; close or release it after.
type ClaimedTask struct {
	*ConceptView
	Holder  string `json:"holder"`
	Session string `json:"session"`
	Harness string `json:"harness"`
	Machine string `json:"machine"`
	// ClaimedAt is when the lease was taken; LeaseExpiresAt when it runs out.
	ClaimedAt      time.Time `json:"claimed_at"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
	// Notes is the head of the task's journal as the claim's own request
	// read it back: the newest notes, newest first — where the holders
	// before stopped. Absent when the task has none or when no claim read
	// it (a renewal): an answer with no notes is the answer of before.
	Notes []store.TaskNote `json:"notes,omitempty"`
}

package service

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ResumeBrief is where the work stood when Resume read it: identifiers and times, never a title, a body or a note.
type ResumeBrief struct {
	// Token is whose brief it is: a name, and the bundles it may read.
	Token ResumeToken `json:"token"`
	// Tasks are the open and the in-progress tasks of the bundle named, in path order. Nil when no bundle was named or the read failed.
	Tasks []ResumeTask `json:"tasks"`
	// Changes are the newest changes of the token's reach, newest first. Nil when the read failed.
	Changes []store.Change `json:"changes"`
	// Waiting is the count of the named bundle's waiting episodes. Nil when no bundle was named or the read failed.
	Waiting *ResumeWaiting `json:"waiting,omitempty"`
	// Unread names each part that could not be read, with a class of why: a part that failed leaves the others whole.
	Unread []string `json:"unread,omitempty"`
}

// ResumeToken is the token as the brief names it.
type ResumeToken struct {
	Name string `json:"name"`
	// Bundles are the slugs or the ids the token is restricted to; empty means every bundle.
	Bundles []string `json:"bundles"`
}

// ResumeTask is one task of the brief.
type ResumeTask struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Version int    `json:"version"`
	Notes   int    `json:"notes"`
	// ChangedAt is when the feed last shows the path; nil when its last change is older than the feed's page.
	ChangedAt *time.Time `json:"changed_at,omitempty"`
	// Holder is the live lease's holder, empty when none; ClaimedAt when it was taken; ExpiresAt when it runs out.
	Holder    string     `json:"holder,omitempty"`
	ClaimedAt *time.Time `json:"claimed_at,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// BlockedBy are the dependencies not done yet.
	BlockedBy []string `json:"blocked_by,omitempty"`
}

// ResumeWaiting is the count of a bundle's waiting episodes.
type ResumeWaiting struct {
	Count int `json:"count"`
	// OldestAt is when the oldest of them happened; nil when none waits.
	OldestAt *time.Time `json:"oldest_at,omitempty"`
}

// Resume composes the reads a session starts from: the open and the in-progress tasks of the bundle
// named, the last limit changes of the token's reach and the count of the bundle's waiting episodes.
// limit bounds the tasks and the changes; 0 is the default. No model is called and nothing is written.
// A part that fails is named in Unread and leaves the others whole.
func (s *Service) Resume(ctx context.Context, tok *store.Token, bundle string, limit int) *ResumeBrief {
	if limit <= 0 {
		limit = DefaultResumeLimit
	}
	limit = min(limit, MaxResumeLimit)
	b := &ResumeBrief{
		Token: ResumeToken{Name: tok.Name, Bundles: tok.BundleIDs},
	}
	if page, err := s.RecentChanges(ctx, tok, bundle, limit); err != nil {
		b.Unread = append(b.Unread, "changes: "+unreadClass(err))
	} else {
		b.Changes = page.Changes
	}
	// The tasks and the queue are of one bundle: both reads need a slug.
	if bundle == "" {
		b.Unread = append(b.Unread, "tasks and waiting episodes: no bundle named")
		return b
	}
	q, err := s.inboxBundle(ctx, tok, bundle)
	if err != nil {
		b.Unread = append(b.Unread, "tasks and waiting episodes: "+unreadClass(err))
		return b
	}
	changed := lastChanges(b.Changes)
	views, unread := s.resumeTaskViews(ctx, tok, bundle, limit)
	if unread != "" {
		b.Unread = append(b.Unread, "tasks: "+unread)
	}
	b.Tasks = resumeTasks(views, limit, changed)
	n, oldest, err := s.repo.CountEpisodeQueue(ctx, q.ID)
	if err != nil {
		b.Unread = append(b.Unread, "waiting episodes: "+unreadClass(err))
		return b
	}
	b.Waiting = &ResumeWaiting{Count: n}
	if !oldest.IsZero() {
		at := oldest.UTC()
		b.Waiting.OldestAt = &at
	}
	return b
}

// lastChanges is the newest change of each path on the page.
func lastChanges(changes []store.Change) map[string]time.Time {
	last := make(map[string]time.Time, len(changes))
	for _, c := range changes {
		if c.Path != "" {
			if _, seen := last[c.Path]; !seen {
				last[c.Path] = c.At
			}
		}
	}
	return last
}

// resumeTaskViews is the open work and the held tasks, two listings: the default one leaves out a
// status of its own. A listing that fails is named and the other stands.
func (s *Service) resumeTaskViews(ctx context.Context, tok *store.Token, bundle string, limit int) (views []TaskView, unread string) {
	views, classes := []TaskView{}, []string{}
	for _, status := range []string{"", okf.TaskInProgress} {
		rows, _, err := s.ListTasks(ctx, tok, bundle, TaskFilter{Status: status, Limit: limit})
		if err != nil {
			classes = append(classes, statusName(status)+" "+unreadClass(err))
			continue
		}
		views = append(views, rows...)
	}
	if len(classes) == 2 {
		return nil, strings.Join(classes, "; ") // unread: nil, as a page the brief could not read
	}
	return views, strings.Join(classes, "; ")
}

// statusName is a listing's status as Unread names it: the default listing is the open work.
func statusName(status string) string {
	if status == "" {
		return okf.TaskOpen
	}
	return status
}

// resumeTasks is the first limit views in path order with what the brief keeps of each.
func resumeTasks(views []TaskView, limit int, changed map[string]time.Time) []ResumeTask {
	tasks := make([]ResumeTask, 0, min(len(views), limit))
	slices.SortStableFunc(views, func(a, b TaskView) int { return strings.Compare(a.Path, b.Path) })
	for i := range views {
		if len(tasks) == limit {
			break
		}
		v := &views[i]
		t := ResumeTask{Path: v.Path, Status: v.Status, Version: v.Version, Notes: v.Notes, BlockedBy: append([]string{}, v.BlockedBy...)}
		if at, ok := changed[v.Path]; ok {
			u := at.UTC()
			t.ChangedAt = &u
		}
		if v.Lease != nil {
			t.Holder = v.Lease.Holder
			claimed, expires := v.Lease.ClaimedAt.UTC(), v.Lease.ExpiresAt.UTC()
			t.ClaimedAt, t.ExpiresAt = &claimed, &expires
		}
		tasks = append(tasks, t)
	}
	return tasks
}

// unreadClass is a failure as the brief names it: a class, never the server's message.
func unreadClass(err error) string {
	switch {
	case errors.Is(err, ErrNoBundle), errors.Is(err, store.ErrNotFound):
		return "no such bundle"
	case errors.Is(err, ErrForbidden):
		return "not allowed for this token"
	case errors.Is(err, context.DeadlineExceeded):
		return "the server did not answer in time"
	default:
		if _, unreachable := errors.AsType[net.Error](err); unreachable {
			return "server unreachable"
		}
		return "failed"
	}
}

// The brief's sizes: a page of the default, never over the maximum. A limit under 1 is the default.
const (
	DefaultResumeLimit = 10
	MaxResumeLimit     = 100
)

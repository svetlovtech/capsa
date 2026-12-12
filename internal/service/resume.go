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
	// Tasks are the open and the in-progress tasks of the bundle named, in path order. Nil when no bundle was
	// named, empty when the read failed.
	Tasks []ResumeTask `json:"tasks"`
	// Changes are the newest changes of the token's reach, newest first. Nil when the read failed.
	Changes []store.Change `json:"changes"`
	// Unanswered is what the agents asked and did not find in the last seven days of the token's reach: nil when
	// the window holds no such search, when the read failed, and for a token that may not search.
	Unanswered *UnansweredBrief `json:"unanswered,omitempty"`
	// Unread names each part that could not be read, with a class of why: a part that failed leaves the others whole.
	Unread []string `json:"unread,omitempty"`
}

// UnansweredBrief closes the loop between what was asked and what is stored: the counts of a window of the query
// log and the first lines of the list of the searches that found nothing or weakly — their words among them, which
// the agent may store. Nothing else of a logged search is in it.
type UnansweredBrief struct {
	Days     int             `json:"days"`
	Searches int             `json:"searches"`
	Empty    int             `json:"empty"`
	Weak     int             `json:"weak"`
	Rows     []QueryMissView `json:"rows"`
}

// unansweredRows is how many lines of the list the brief carries.
const unansweredRows = 3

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

// Resume composes the reads a session starts from: the open and the in-progress tasks of the bundle
// named and the last limit changes of the token's reach.
// limit bounds the tasks and the changes; 0 is the default. No model is called and nothing is written.
// A part that fails is named in Unread and leaves the others whole.
func (s *Service) Resume(ctx context.Context, tok *store.Token, bundle string, limit int) *ResumeBrief {
	if limit <= 0 {
		limit = DefaultResumeLimit
	}
	limit = min(limit, MaxResumeLimit)
	var unread string
	b := &ResumeBrief{
		Token: ResumeToken{Name: tok.Name, Bundles: tok.BundleIDs},
	}
	if page, err := s.RecentChanges(ctx, tok, bundle, limit); err != nil {
		b.Unread = append(b.Unread, "changes: "+unreadClass(err))
	} else {
		b.Changes = page.Changes
	}
	if b.Unanswered, unread = s.unansweredOf(ctx, tok); unread != "" {
		b.Unread = append(b.Unread, "unanswered: "+unread)
	}
	// The tasks are of one bundle: the read needs a slug.
	if bundle == "" {
		b.Unread = append(b.Unread, "tasks: no bundle named")
		return b
	}
	if _, err := s.resumeBundle(ctx, tok, bundle); err != nil {
		b.Unread = append(b.Unread, "tasks: "+unreadClass(err))
		return b
	}
	changed := lastChanges(b.Changes)
	views, unread := s.resumeTaskViews(ctx, tok, bundle, limit)
	if unread != "" {
		b.Unread = append(b.Unread, "tasks: "+unread)
	}
	b.Tasks = resumeTasks(views, limit, changed)
	return b
}

// unansweredOf is what the agents asked and did not find in the last seven days of the token's reach, the first
// lines of the list; unread is the class of why when the read failed. Nothing is answered for a token that may not
// search and when the window holds no such search: a brief that has nothing to say about it says nothing.
func (s *Service) unansweredOf(ctx context.Context, tok *store.Token) (brief *UnansweredBrief, unread string) {
	if !tok.HasScope(store.ScopeRead) && !tok.HasScope(store.ScopeAdmin) {
		return nil, ""
	}
	misses, err := s.QueryMisses(ctx, tok, DefaultMissesDays, "", "", unansweredRows)
	if err != nil {
		return nil, unreadClass(err)
	}
	if misses.Empty+misses.Weak == 0 {
		return nil, ""
	}
	return &UnansweredBrief{Days: misses.Days, Searches: misses.Searches, Empty: misses.Empty, Weak: misses.Weak, Rows: misses.Rows}, ""
}

// resumeBundle is the bundle the brief's tasks are of; one outside the token's restriction answers like an
// unknown one.
func (s *Service) resumeBundle(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	return b, nil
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

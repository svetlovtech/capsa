package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The board of a bundle's tasks: one read, every lane. The server names the
// lane of every card and the health of its lease, on its own clock; a page
// draws what it is told. A move is a transition, through the service's own
// methods.

// The lanes of the board: what is next, what waits, what is moving, what
// needs a person and what is closed. Done, failed and cancelled stay the
// statuses they are: a lane is the board's reading of them.
const (
	LaneReady      = "ready"
	LaneWaiting    = "waiting"
	LaneInProgress = "in_progress"
	LaneAttention  = "attention"
	LaneClosed     = "closed"
)

// boardLanes are the lanes, in the order the board shows them.
var boardLanes = []string{LaneReady, LaneWaiting, LaneInProgress, LaneAttention, LaneClosed}

// The reason a card stands in the attention lane.
const (
	ReasonFailed               = "failed"
	ReasonLeaseRanOut          = "lease_ran_out"
	ReasonBlockedByAClosedTask = "blocked_by_a_closed_task"
)

// The health of a lease, on the server's clock.
const (
	LeaseLive       = "live"
	LeaseRunningOut = "running_out"
	LeaseRanOut     = "ran_out"
)

// A lease is running out when less remains than the least of thirty minutes and the most of
// five minutes and a fifth of its own length. A short lease is running out from its claim.
const (
	leaseRunningOutMost  = 30 * time.Minute
	leaseRunningOutLeast = 5 * time.Minute
	leaseRunningOutShare = 5
)

// leaseRunningOut is how long before its end a lease of that length is running out.
func leaseRunningOut(length time.Duration) time.Duration {
	return min(leaseRunningOutMost, max(leaseRunningOutLeast, length/leaseRunningOutShare))
}

// TaskBoard is every lane of a bundle's board in one answer.
type TaskBoard struct {
	Bundle string      `json:"bundle"`
	Lanes  []BoardLane `json:"lanes"`
	// Total is every task of the bundle.
	Total int `json:"total"`
	// Next is the first card of the ready lane: what task_claim next takes. Empty when nothing is ready.
	Next string `json:"next"`
}

// BoardLane is one lane: its count and its first cards.
type BoardLane struct {
	Lane string `json:"lane"`
	// Count is every task in the lane.
	Count int `json:"count"`
	// Cards are the first tasks in the lane's order, at most the limit.
	Cards []BoardCard `json:"cards"`
	// More says the lane has cards past its page: the rest is the listing's, by that status and its cursor.
	More bool `json:"more"`
	// Closed is the closed lane's: its count by status, and how many closed today.
	Closed *ClosedCount `json:"closed,omitempty"`
	// Attention is the attention lane's: its count by status.
	Attention *AttentionCount `json:"attention,omitempty"`
}

// AttentionCount is the attention lane by status, over the whole lane — a card past its page
// is counted too: a task in progress whose lease ran out or is gone, an open task a closed
// task blocks, and a failed one.
type AttentionCount struct {
	InProgress int `json:"in_progress"`
	Open       int `json:"open"`
	Failed     int `json:"failed"`
}

// ClosedCount is the closed lane by status. Today is the server's day, in UTC.
type ClosedCount struct {
	Done      int `json:"done"`
	Cancelled int `json:"cancelled"`
	Today     int `json:"today"`
}

// BoardCard is a task on the board: the listing's view, its lane, what the card shows of its
// dependencies and of its journal. A closed card carries no dependencies: they are the listing's.
type BoardCard struct {
	TaskView
	// Lane is the card's lane; Reason is the attention lane's word for why it stands there.
	Lane   string `json:"lane"`
	Reason string `json:"reason,omitempty"`
	// Health is the lease's — live, running_out or ran_out; absent when the task holds no lease.
	Health string `json:"health,omitempty"`
	// ClosedAt is a closed task's last version: when it closed, unless it was edited after.
	ClosedAt *time.Time `json:"closed_at,omitempty"`
	// WaitsFor are the dependencies not done yet, by the tasks' names.
	WaitsFor []BoardDep `json:"waits_for"`
	// LastNote is the newest note of the journal; absent when the journal is empty.
	LastNote *store.TaskNote `json:"last_note,omitempty"`
}

// BoardDep is a dependency as the board names it.
type BoardDep struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// TaskBoard answers the board of a bundle's tasks: every lane with its count and its first limit
// cards (0: the default page) in the board's order. A lane's count is had by counting its tasks: a
// counter is a conflict under parallel writers. A bundle the token may not read answers
// ErrNoBundle, like an unknown one.
func (s *Service) TaskBoard(ctx context.Context, tok *store.Token, slug string, limit int) (*TaskBoard, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	rows, err := repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{})
	if err != nil {
		return nil, wrap("board tasks", err)
	}
	return s.boardOf(ctx, repo, b, rows, boardLimit(limit))
}

// boardLimit is how many cards a lane shows: the default page for 0 or a negative number, never more than the largest page.
func boardLimit(limit int) int {
	if limit <= 0 {
		return defaultTaskPage
	}
	return min(limit, maxTaskPage)
}

// boardTask is one task of the listing with what places it in a lane: its view, the lease on it
// (live or ran out, nil without one) and whether a failed or a cancelled task blocks it.
type boardTask struct {
	row   store.TypedConcept
	view  TaskView
	lease *store.TaskLease
	lane  string
	// reason is the attention lane's word; health the lease's, empty without one.
	reason           string
	health           string
	blockedByAClosed bool
}

// boardOf is the board of a bundle's tasks from its listing. The reads are the bundle's leases,
// the dependencies of the open and the in-progress tasks (whose lane depends on them) and the
// journals of the cards shown.
func (s *Service) boardOf(ctx context.Context, repo store.Store, b *store.Bundle, rows []store.TypedConcept, limit int) (*TaskBoard, error) {
	leases, err := repo.ListTaskLeases(ctx, b.ID)
	if err != nil {
		return nil, wrap("list task leases", err)
	}
	deps, err := s.activeDependencies(ctx, repo, rows)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	groups := laneTasks(rows, deps, leases, now)
	board := &TaskBoard{Bundle: b.Slug, Total: len(rows), Lanes: make([]BoardLane, len(boardLanes))}
	var shown []boardTask
	for i := range boardLanes {
		group := groups[i][:min(len(groups[i]), limit)]
		board.Lanes[i] = BoardLane{Lane: boardLanes[i], Count: len(groups[i]), Cards: []BoardCard{}, More: len(groups[i]) > limit}
		switch boardLanes[i] {
		case LaneClosed:
			board.Lanes[i].Closed = closedCount(groups[i], now)
		case LaneAttention:
			board.Lanes[i].Attention = attentionCount(groups[i])
		}
		shown = append(shown, group...)
	}
	counts, last, err := s.taskNotes(ctx, repo, taskIDs(shown), true)
	if err != nil {
		return nil, err
	}
	boardCards(board, taskTitles(rows), shown, counts, last)
	board.Next = firstReady(board.Lanes[0].Cards)
	return board, nil
}

// activeDependencies reads the dependencies of the open and the in-progress tasks, a page of ids
// a request: the lane of a closed task depends on nothing.
func (s *Service) activeDependencies(ctx context.Context, repo store.Store, rows []store.TypedConcept) ([]store.DependencyEdge, error) {
	var active []store.TypedConcept
	for i := range rows {
		if status := okf.TaskStatusOf(rows[i].Status); status == okf.TaskOpen || status == okf.TaskInProgress {
			active = append(active, rows[i])
		}
	}
	var deps []store.DependencyEdge
	for ids := range slices.Chunk(conceptIDs(active), maxTaskPage) {
		part, err := repo.ListDependsOn(ctx, ids)
		if err != nil {
			return nil, wrap("list dependencies", err)
		}
		deps = append(deps, part...)
	}
	return deps, nil
}

func taskIDs(tasks []boardTask) []int64 {
	ids := make([]int64, 0, len(tasks))
	for i := range tasks {
		ids = append(ids, tasks[i].row.ID)
	}
	return ids
}

func taskTitles(rows []store.TypedConcept) map[string]string {
	titles := make(map[string]string, len(rows))
	for i := range rows {
		titles[rows[i].Path] = rows[i].Title
	}
	return titles
}

// laneTasks is the listing's rows in their lanes, each in the board's order; the closed lane is
// the newest first. A status outside the vocabulary is in no lane: its task is counted in the
// total and shown nowhere else.
func laneTasks(rows []store.TypedConcept, deps []store.DependencyEdge, leases []store.TaskLease, now time.Time) [][]boardTask {
	on := leasesByConcept(leases)
	live := liveLeases(leases)
	groups := make([][]boardTask, len(boardLanes))
	sorted := taskColumn(rows)
	for i := range sorted {
		t := boardTaskOf(&sorted[i], deps, live, on, now)
		ci := slices.Index(boardLanes, t.lane)
		if ci >= 0 {
			groups[ci] = append(groups[ci], t)
		}
	}
	slices.SortStableFunc(groups[len(groups)-1], func(a, b boardTask) int {
		return cmp.Or(cmp.Compare(b.row.UpdatedAt.UnixNano(), a.row.UpdatedAt.UnixNano()), strings.Compare(a.row.Path, b.row.Path))
	})
	return groups
}

// leasesByConcept is the bundle's leases by the concept each sits on, live or ran out.
func leasesByConcept(leases []store.TaskLease) map[int64]*store.TaskLease {
	on := make(map[int64]*store.TaskLease, len(leases))
	for i := range leases {
		on[leases[i].ConceptID] = &leases[i]
	}
	return on
}

// boardTaskOf is one row with its view, its lease, its health and its lane. The card names the
// lease on the task, a ran-out one too: its holder is known until the task is taken again.
func boardTaskOf(r *store.TypedConcept, deps []store.DependencyEdge, live map[int64]store.TaskLease, on map[int64]*store.TaskLease, now time.Time) boardTask {
	t := boardTask{row: *r, view: taskView(r, 0, deps, live)}
	for _, d := range deps {
		if d.SrcPath == r.Path && isClosedStatus(okf.TaskStatusOf(d.DstStatus)) {
			t.blockedByAClosed = true
		}
	}
	if t.lease = on[r.ID]; t.lease != nil {
		view := leaseView(t.lease)
		t.view.Lease = &view
	}
	t.health = leaseHealth(t.lease, now)
	t.lane, t.reason = t.laneOf()
	return t
}

func isClosedStatus(status string) bool {
	return status == okf.TaskFailed || status == okf.TaskCancelled
}

// laneOf is the task's lane, and the attention lane's reason: a failed task; one in progress
// whose lease ran out or is gone; one open that a failed or a cancelled task blocks.
func (t *boardTask) laneOf() (lane, reason string) {
	switch t.view.Status {
	case okf.TaskOpen:
		switch {
		case t.blockedByAClosed:
			return LaneAttention, ReasonBlockedByAClosedTask
		case !t.view.Ready:
			return LaneWaiting, ""
		}
		return LaneReady, ""
	case okf.TaskInProgress:
		if t.health == "" || t.health == LeaseRanOut {
			return LaneAttention, ReasonLeaseRanOut
		}
		return LaneInProgress, ""
	case okf.TaskFailed:
		return LaneAttention, ReasonFailed
	case okf.TaskDone, okf.TaskCancelled:
		return LaneClosed, ""
	}
	return "", ""
}

// leaseHealth is the board's word for the lease on a task at a moment: the empty word without
// one. Ran out when the store read it so, or when its end is past at that moment; running out
// inside leaseRunningOut of its end; live otherwise.
func leaseHealth(l *store.TaskLease, now time.Time) string {
	if l == nil {
		return ""
	}
	remaining := l.LeaseUntil.Sub(now)
	switch {
	case !l.Live || remaining <= 0:
		return LeaseRanOut
	case remaining < leaseRunningOut(l.LeaseUntil.Sub(l.ClaimedAt)):
		return LeaseRunningOut
	}
	return LeaseLive
}

// closedCount is the closed lane by status, and how many closed on the server's day, in UTC.
func closedCount(group []boardTask, now time.Time) *ClosedCount {
	c := &ClosedCount{}
	utc := now.UTC()
	start := time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
	for i := range group {
		switch group[i].view.Status {
		case okf.TaskDone:
			c.Done++
		case okf.TaskCancelled:
			c.Cancelled++
		}
		if !group[i].row.UpdatedAt.Before(start) {
			c.Today++
		}
	}
	return c
}

// attentionCount is the attention lane by status, over the whole lane: what is in progress there
// is a task its holder will not finish, and what is open there is never ready by itself.
func attentionCount(group []boardTask) *AttentionCount {
	c := &AttentionCount{}
	for i := range group {
		switch group[i].view.Status {
		case okf.TaskInProgress:
			c.InProgress++
		case okf.TaskOpen:
			c.Open++
		case okf.TaskFailed:
			c.Failed++
		}
	}
	return c
}

// boardCards fills the lanes' pages from the cards shown, in the lanes' order.
func boardCards(board *TaskBoard, titles map[string]string, shown []boardTask, counts map[int64]int, last map[int64]store.TaskNote) {
	for i := range shown {
		t := shown[i]
		card := BoardCard{TaskView: t.view, Lane: t.lane, Reason: t.reason, Health: t.health, WaitsFor: []BoardDep{}}
		card.Notes = counts[t.row.ID]
		for _, p := range t.view.BlockedBy {
			card.WaitsFor = append(card.WaitsFor, BoardDep{Path: p, Title: titles[p]})
		}
		if note, ok := last[t.row.ID]; ok {
			card.LastNote = &note
		}
		if t.lane == LaneClosed {
			card.ClosedAt = &t.row.UpdatedAt
		}
		ci := slices.Index(boardLanes, t.lane)
		board.Lanes[ci].Cards = append(board.Lanes[ci].Cards, card)
	}
}

func firstReady(cards []BoardCard) string {
	for i := range cards {
		if cards[i].Ready {
			return cards[i].Path
		}
	}
	return ""
}

// MoveInput is one move on the board: the task and the column it goes to.
type MoveInput struct {
	Path string `json:"path"`
	// To is the column the card goes to: a task status.
	To string `json:"to"`
	// Reason is the outcome written by a move to failed.
	Reason string `json:"reason"`
}

// MoveTask is a drag: the transition its arrow means, and no other write.
// Open → in progress is a claim by the caller's token; in progress → done is
// complete, → failed is fail, → open is release; a closed task → open is
// reopen, → in progress is a reopen and then a claim — two transitions, each
// its own version and audit row; → cancelled is cancel. Every rule of the
// transition holds: only the holder completes, fails or releases.
func (s *Service) MoveTask(ctx context.Context, tok *store.Token, slug string, in MoveInput) (*ConceptView, error) {
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, repo, b, in.Path)
	if err != nil {
		return nil, err
	}
	from, to, err := moveColumns(c, in.To)
	if err != nil {
		return nil, err
	}
	return s.moveTo(ctx, tok, b.Slug, c.Path, from, to, in.Reason)
}

func moveColumns(c *store.Concept, to string) (from, target string, err error) {
	if to == "" || !okf.IsTaskStatus(to) {
		return "", "", fmt.Errorf("%w: unknown column %q", ErrInvalidTask, to)
	}
	from, target = okf.TaskStatusOf(c.Status), okf.TaskStatusOf(to)
	if from == target {
		return "", "", fmt.Errorf("%w: %s is already %s", ErrInvalidTask, c.Path, target)
	}
	return from, target, nil
}

// moveTo is the transition a move means, by the column the card goes to; open and in progress ask
// where the card comes from.
func (s *Service) moveTo(ctx context.Context, tok *store.Token, slug, path, from, to, reason string) (*ConceptView, error) {
	switch to {
	case okf.TaskCancelled:
		return s.CancelTask(ctx, tok, slug, path, "")
	case okf.TaskOpen:
		if from == okf.TaskInProgress {
			return s.ReleaseTask(ctx, tok, slug, path, "")
		}
		return s.ReopenTask(ctx, tok, slug, path, "")
	case okf.TaskInProgress:
		if from == okf.TaskOpen {
			return s.claimFor(ctx, tok, slug, path)
		}
		return s.reopenAndClaim(ctx, tok, slug, path)
	case okf.TaskDone:
		return s.CompleteTask(ctx, tok, slug, path, "")
	default: // failed
		return s.FailTask(ctx, tok, slug, path, "", reason)
	}
}

// reopenAndClaim is a move of a closed task to in progress: two transitions, each its own version and
// audit row. A claim refused after the reopen leaves the task open.
func (s *Service) reopenAndClaim(ctx context.Context, tok *store.Token, slug, path string) (*ConceptView, error) {
	if _, err := s.ReopenTask(ctx, tok, slug, path, ""); err != nil {
		return nil, err
	}
	return s.claimFor(ctx, tok, slug, path)
}

func (s *Service) claimFor(ctx context.Context, tok *store.Token, slug, path string) (*ConceptView, error) {
	got, err := s.ClaimTask(ctx, tok, slug, path, "")
	if err != nil {
		return nil, err
	}
	return got.ConceptView, nil
}

// TaskForm is the card's editor as it opens: the task's fields and the version they were read at — the save sends that version back.
type TaskForm struct {
	Path        string   `json:"path"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	DependsOn   []string `json:"depends_on"`
	// Body is the work as it is stored, the `## Outcome` a failure wrote included.
	Body string `json:"body"`
	// Status is the task's status: the editor changes it never.
	Status  string `json:"status"`
	Version int    `json:"version"`
}

// TaskForm answers what the editor of a card shows: one read of the task
// and one of its dependencies. The body is content: the route is the admin API's.
func (s *Service) TaskForm(ctx context.Context, tok *store.Token, slug, conceptPath string) (*TaskForm, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, repo, b, conceptPath)
	if err != nil {
		return nil, err
	}
	deps, err := repo.ListDependsOn(ctx, []int64{c.ID})
	if err != nil {
		return nil, wrap("list dependencies", err)
	}
	f := &TaskForm{Path: c.Path, Title: c.Title, Description: c.Description, Body: strings.TrimSpace(c.Body), Status: okf.TaskStatusOf(c.Status), Version: c.Version, DependsOn: []string{}}
	for _, d := range deps {
		if d.SrcPath == c.Path {
			f.DependsOn = append(f.DependsOn, d.DstPath)
		}
	}
	return f, nil
}

// TaskEdit is the card's editor on the board. Each field given replaces the stored one and an absent
// field stays; the path is not among them — a task's path is its id.
type TaskEdit struct {
	Path string `json:"path"`
	// Title is required when given.
	Title *string `json:"title"`
	// Description, given empty, removes the description.
	Description *string `json:"description"`
	// DependsOn replaces the dependencies: concept ids of existing tasks.
	DependsOn *[]string `json:"depends_on"`
	// Body replaces the work. It may carry one `## Outcome` section, as the stored body does.
	Body *string `json:"body"`
	// ExpectedVersion, when given, is the version the editor read: another write in between is a conflict, never an overwrite.
	ExpectedVersion *int `json:"expected_version"`
}

// EditTask saves the card's editor. The write is the one every concept takes (PutConcept), with one audit
// row, `concept.edit`, naming the fields and never their text; a claimed task is its holder's to write.
//
// The edit is made to the task as it stands when its write lands: each round reads the task and writes
// conditional on that version, so a claim between the read and the write cannot be undone. Without an
// expected version the conflict is the round's alone and the edit is made again; with one it is the caller's.
func (s *Service) EditTask(ctx context.Context, tok *store.Token, slug string, in TaskEdit) (*ConceptView, error) {
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	var v *ConceptView
	for range writeAttempts {
		if v, err = s.editRound(ctx, tok, repo, b, in); !errors.Is(err, ErrVersionConflict) || in.ExpectedVersion != nil {
			return v, err
		}
		// An unchecked edit that met another: read again, edit again.
	}
	return v, err
}

// editRound is one round of the editor's save: the task as it stands with the fields given set on it.
func (s *Service) editRound(ctx context.Context, tok *store.Token, repo store.Store, b *store.Bundle, in TaskEdit) (*ConceptView, error) {
	c, err := s.task(ctx, repo, b, in.Path)
	if err != nil {
		return nil, err
	}
	deps, err := s.checkTaskEdit(ctx, repo, b, c.Path, in)
	if err != nil {
		return nil, err
	}
	content, fields, err := taskEdited(c, in, deps)
	if err != nil {
		return nil, err
	}
	content, changed, err := renewIfChanged(c.Content, content, "capsa/"+tok.Name)
	if err != nil {
		return nil, err
	}
	var expected []WriteOption
	if in.ExpectedVersion != nil {
		expected = append(expected, ExpectVersion(*in.ExpectedVersion))
	}
	v, _, err := s.PutConcept(ctx, tok, b.Slug, c.Path, content, append(orExpected(expected, c.Version), auditAs("concept.edit", taskEditDetail(in, deps, fields)), inBundle(b), justRead(c))...)
	if errors.Is(err, store.ErrLeaseHeld) {
		return nil, s.leaseTaken(ctx, repo, c, tok)
	}
	if v != nil {
		v.Changed = changed
	}
	return v, err
}

// checkTaskEdit refuses an edit the editor cannot save — a title given blank — and answers the
// dependencies it names: nil when the edit leaves them; when it replaces them, the list normalized,
// every one an existing task of the bundle.
func (s *Service) checkTaskEdit(ctx context.Context, repo store.Store, b *store.Bundle, path string, in TaskEdit) ([]string, error) {
	if in.Title != nil && strings.TrimSpace(*in.Title) == "" {
		return nil, fmt.Errorf("%w: a task needs a title", ErrInvalidTask)
	}
	if in.DependsOn == nil {
		return nil, nil
	}
	deps, err := normalizeDependencies(path, *in.DependsOn)
	if err != nil {
		return nil, err
	}
	if err := s.dependenciesExist(ctx, repo, b.ID, deps); err != nil {
		return nil, err
	}
	return deps, nil
}

// taskEditDetail is what the audit row of the editor's save says: the names of the fields given, never their text.
func taskEditDetail(in TaskEdit, deps, fields []string) map[string]any {
	detail := map[string]any{"fields": fields}
	if in.DependsOn != nil {
		detail["depends_on"] = deps
	}
	return detail
}

// taskEdited is the task's file after the editor. The frontmatter is edited line by line, never
// re-marshalled, so the status and the rank of a task in progress survive an edit of its title.
func taskEdited(c *store.Concept, in TaskEdit, deps []string) (content string, fields []string, err error) {
	content = c.Content
	if content, fields, err = editTaskFields(content, in); err != nil {
		return "", nil, err
	}
	if in.DependsOn != nil {
		if content, err = dependsOnLines(content, deps); err != nil {
			return "", nil, err
		}
		fields = append(fields, okf.DependsOnKey)
	}
	if in.Body != nil {
		if content, err = editTaskBody(content, *in.Body); err != nil {
			return "", nil, err
		}
		fields = append(fields, "body")
	}
	return content, fields, nil
}

func editTaskFields(content string, in TaskEdit) (edited string, fields []string, err error) {
	fields = []string{}
	if in.Title == nil && in.Description == nil {
		return content, fields, nil
	}
	kv := map[string]string{}
	if in.Title != nil {
		kv["title"] = yamlValue(strings.TrimSpace(*in.Title))
		fields = append(fields, "title")
	}
	if in.Description != nil {
		kv["description"] = yamlValue(strings.TrimSpace(*in.Description))
		fields = append(fields, "description")
	}
	edited, err = setFrontmatterKeys(content, kv)
	return edited, fields, err
}

func dependsOnLines(content string, deps []string) (string, error) {
	return editFrontmatter(content, func(lines []string, nl string) []string {
		return withDependsOn(lines, dependsOnBlock(deps, nl))
	})
}

// dependsOnBlock is the dependencies' block as the YAML encoder writes a list of strings, each line
// with the file's line break; nothing when there are no dependencies.
func dependsOnBlock(deps []string, nl string) []string {
	if len(deps) == 0 {
		return nil
	}
	raw, _ := yaml.Marshal(deps) //nolint:errchkjson // a list of strings
	block := []string{okf.DependsOnKey + ":" + nl}
	for item := range strings.SplitSeq(strings.TrimRight(string(raw), "\n"), "\n") {
		block = append(block, item+nl)
	}
	return block
}

// withDependsOn is the frontmatter's lines with the dependencies' block in place of the old one; a
// task without the key gets it right after `type:`, as a new task does.
func withDependsOn(lines, block []string) []string {
	out := make([]string, 0, len(lines)+len(block))
	placed := false
	// put writes the block once, at the first place met.
	put := func() {
		if !placed && len(block) > 0 {
			out = append(out, block...)
			placed = true
		}
	}
	inBlock := false
	for _, line := range lines {
		if inBlock {
			if isItem(line) {
				continue
			}
			inBlock = false
		}
		if strings.HasPrefix(line, okf.DependsOnKey+":") {
			inBlock = true
			put()
			continue
		}
		out = append(out, line)
		if strings.HasPrefix(line, "type:") {
			put()
		}
	}
	put()
	return out
}

// isItem says a frontmatter line is an item of the list above it: indented, or a dash at the key's own column.
func isItem(line string) bool {
	return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "- ")
}

// editTaskBody replaces the work: the frontmatter as it is, then the body given, trimmed. The body
// may carry one `## Outcome` section; two are refused.
func editTaskBody(content, body string) (string, error) {
	front, oldBody, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	body = strings.TrimSpace(body)
	if n := len(okf.SplitSections(body).FindAll(outcomeName)); n > 1 {
		return "", fmt.Errorf("%w: the body has %d sections named %s", ErrInvalidTask, n, outcomeName)
	}
	if body == "" {
		return front.String(), nil
	}
	return front.String() + bodyLineBreak(oldBody) + body + bodyLineBreak(oldBody), nil
}

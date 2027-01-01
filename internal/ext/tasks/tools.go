package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// Task tools over service/tasks.go. A task is a concept of type Task whose
// status is its lifecycle; the claim is a lease, and the answer of a claim
// carries when it runs out — the one thing a worker must know. The handlers
// are methods of tools, built for the door that mounts the rows: they take
// the door's needs by mcp.Door, and the domain stays the service's.

var (
	taskCreateTool = &gomcp.Tool{
		Name:  "task_create",
		Title: "Create a task",
		Description: "When the user speaks of a task, leave work in capsa for later or for another agent; depends_on are tasks to finish first; " +
			"assign names the account it is for. Does not claim it: task_claim does.",
		Annotations: &mcp.Additive,
		InputSchema: json.RawMessage(taskCreateSchema),
	}
	taskListTool = &gomcp.Tool{
		Name:  "task_list",
		Title: "List tasks",
		Description: "To see what is open: a bundle's tasks in path order, the order task_claim next follows; " +
			"ready ones, blocked ones with blocked_by; other statuses with status; assignee (a login or mine): every bundle without bundle; " +
			"fields picks keys, view board: ready ones, counts always. memory_search never shows them. Follow next_cursor.",
		Annotations: &mcp.ReadOnly,
		InputSchema: json.RawMessage(taskListSchema),
	}
	taskClaimTool = &gomcp.Tool{
		Name:  "task_claim",
		Title: "Claim a task",
		Description: "Take and read a task before you work it: next:true takes the next ready task under prefix and counts the rest (queue_left); " +
			"path takes that task; task:null when none is claimable: empty, blocked, another's or held; " +
			"renewed:true when this token holds it. Call again before lease_expires_at; close with task_update.",
		Annotations: &mcp.Additive,
		InputSchema: json.RawMessage(taskClaimSchema),
	}
	taskUpdateTool = &gomcp.Tool{
		Name:  "task_update",
		Title: "Update a task",
		Description: "When the work is done, fails or changes hands, close, address or answer the task: complete or fail with its last note, " +
			"cancel, assign, seen or declined (the addressee's receipt), release with a handoff; reopen. " +
			"A claimed task is its holder's alone; an open one is any writer's.",
		Annotations: &mcp.Additive,
		InputSchema: json.RawMessage(taskUpdateSchema),
	}
	taskNoteTool = &gomcp.Tool{
		Name:  "task_note",
		Title: "Note a task",
		Description: "As you work, under your claim, leave a note — where you stopped; task_claim's answer carries the newest notes. " +
			"Refused under another token's claim. Writes no status, no version; under your live lease it renews the lease. " +
			"A note is 2000 characters at most; longer work is memory_store's.",
		Annotations: &mcp.Additive,
		InputSchema: json.RawMessage(taskNoteSchema),
	}
)

// taskNoteInput is a note on a task: the journal is where a worker says where it stopped (a node
// behind the task — never a part of the body, never exported).
type taskNoteInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	Text   string `json:"text"`
}

// noteRef is a stored note as task_note's answer names it: where it is in
// the journal. The text is the caller's own; the answer does not echo it.
type noteRef struct {
	ID int64     `json:"id"`
	At time.Time `json:"at"`
}

type taskNoteOutput struct {
	Bundle string  `json:"bundle"`
	Path   string  `json:"path"`
	Note   noteRef `json:"note"`
	// LeaseExpiresAt is the end of the lease the note renewed; absent when the writer held no live lease.
	LeaseExpiresAt *time.Time `json:"lease_expires_at,omitempty"`
}

// tools is the plugin's five handlers with the door they were built for: one per mount, its rows
// answered by the Plugin's Tools.
type tools struct{ door mcp.Door }

type taskCreateInput struct {
	Bundle      string   `json:"bundle"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Path        string   `json:"path"`
	DependsOn   []string `json:"depends_on"`
	Body        string   `json:"body"`
	// Assign is the addressee: the login of an account of the installation that holds a grant on the bundle; absent, the task is whoever asks'.
	Assign string `json:"assign"`
}

type taskCreateOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Version int    `json:"version"`
	// Assign is the addressee the task stands with after the write — a login, as a row of task_list names it;
	// absent when the task is addressed to nobody.
	Assign string `json:"assign,omitempty"`
}

type taskListInput struct {
	Bundle string `json:"bundle"`
	Status string `json:"status"`
	Prefix string `json:"prefix"`
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor"`
	// Assignee is the account the tasks are addressed to: a login, mine for the caller's, or unassigned for the
	// tasks addressed to nobody.
	Assignee string `json:"assignee"`
	// Fields names the keys a row answers; absent, the row is whole.
	Fields []string `json:"fields"`
	// View is the board's: "board" answers the board's ready tasks alone — the scope's readiness, any
	// addressee, where task_claim next passes a ready task addressed to another account —, the first of
	// them in path order; the counts stand in every answer.
	View string `json:"view"`
}

// taskAssigneeMine is task_list's assignee that names the caller's own account.
const taskAssigneeMine = service.LoginMine

// taskScopeEvery marks, in a page's cursor, the listing over every bundle. It stands before the addressee in the
// cursor's own field: a byte outside the grammar of a login, so it is never a login's, and a page's cursor is told
// from a listing of one bundle by it alone. A cursor continues the listing that made it and no other: one made
// over every bundle is refused by a listing of one bundle, and the other way round.
const taskScopeEvery = "*"

// taskScopeBoardMark is the mark, beside a cursor's scope, of the page that the board's view made: `#` stands
// outside the grammar of a login and of `unassigned`, so a cursor of the board is refused by the plain listing
// of the same scope, and one of the plain listing by the board — a cursor continues the view that made it, or
// nothing.
const taskScopeBoardMark = "#board"

// taskScopeKey is what a page's cursor is bound to beside the prefix and the status: the addressee, marked as
// over every bundle where the listing names no bundle, and as the board's view when the listing asked for it.
func taskScopeKey(bundle, assignee, view string) string {
	key := assignee
	if bundle == "" {
		key = taskScopeEvery + assignee
	}
	if view == taskViewBoard {
		key += taskScopeBoardMark
	}
	return key
}

type taskListOutput struct {
	Tasks      []taskRow `json:"tasks"`
	NextCursor string    `json:"next_cursor,omitempty"`
	// Counts is the board's counts of the listing's scope — the prefix and the addressee, every status: by
	// status, by the first folder of the path, and the ready ones. Always in the answer, whatever the page.
	Counts *service.TaskCounts `json:"counts"`
}

// TaskRowKeys are a task row's keys, in the type's order: what `fields` may name.
var TaskRowKeys = []string{"bundle", "path", "title", "status", "version", "depends_on", "blocked_by", "ready", "lease", "notes", "rank",
	"assign", "receipt", "receipt_reason"}

// taskRow is a row of a page as answered: the service's view, whole, or projected to the keys `fields` named
// — in the order of TaskRowKeys, which is the type's own. The schema stays the whole row's: a partial object
// validates because the catalog's schema carries no `required`.
type taskRow struct {
	service.TaskView
	keep map[string]bool
}

func (r taskRow) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value, as the answer holds them
	b, err := mcp.Project(r.TaskView, TaskRowKeys, r.keep)
	if err != nil {
		return nil, fmt.Errorf("task row: %w", err)
	}
	return b, nil
}

// taskRows is the service's views as the page's rows, projected by keep (nil: whole).
func taskRows(views []service.TaskView, keep map[string]bool) []taskRow {
	out := make([]taskRow, len(views))
	for i := range views {
		out[i] = taskRow{TaskView: views[i], keep: keep}
	}
	return out
}

// taskViewBoard is task_list's view that answers the board: the ready tasks alone.
const taskViewBoard = "board"

// taskFieldsUnknown is the refusal of a key `fields` named that a task row has not.
const taskFieldsUnknown = "fields names a key a task row has not: %q; the keys are %s"

// taskViewUnknown is the refusal of a view that is not the board's.
const taskViewUnknown = "unknown view %q: board answers the ready tasks alone"

// taskBoardNeedsBundle is the refusal of the board's view over every bundle: its cards are a bundle's.
const taskBoardNeedsBundle = "view board names a bundle: its cards are one bundle's"

// taskFields is the projection `fields` asked for, or a refusal: a key a row has not is refused before
// anything is read.
func (t *tools) taskFields(fields []string) (map[string]bool, *gomcp.CallToolResult) {
	if len(fields) == 0 {
		return nil, nil
	}
	known := map[string]bool{}
	for _, key := range TaskRowKeys {
		known[key] = true
	}
	keep := map[string]bool{}
	for _, key := range fields {
		if !known[key] {
			return nil, t.door.Invalid("task_list", taskFieldsUnknown, key, strings.Join(TaskRowKeys, ", "))
		}
		keep[key] = true
	}
	return keep, nil
}

type taskClaimInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	Next   bool   `json:"next"`
	Prefix string `json:"prefix"`
	Holder string `json:"holder"`
	// Session, Harness and Machine name who takes the lease when the
	// transport could not: they fill what it left empty, and a value
	// outside the lease's grammar is invalid.
	Session string `json:"session"`
	Harness string `json:"harness"`
	Machine string `json:"machine"`
	// Context asks for what the memory holds on the task: the concepts
	// nearest to its title and its dependencies, on a fresh claim alone.
	Context bool `json:"context"`
}

// claimedTask is a claimed task: the work (content, in a window of the byte budget), where it is,
// its status and version, and the lease — who holds it (the holder, and the session, the harness and
// the machine when a source named them: the word unknown otherwise) and from when until when. It is
// what a worker needs and nothing else: the concept's neighbours and metadata are a memory_get away.
type claimedTask struct {
	Bundle         string    `json:"bundle"`
	Path           string    `json:"path"`
	Title          string    `json:"title"`
	Status         string    `json:"status"`
	Version        int       `json:"version"`
	Content        string    `json:"content"`
	Truncated      bool      `json:"truncated"`
	NextOffset     int       `json:"next_offset,omitempty"`
	ContentBytes   int       `json:"content_bytes,omitempty"`
	Holder         string    `json:"holder"`
	Session        string    `json:"session"`
	Harness        string    `json:"harness"`
	Machine        string    `json:"machine"`
	ClaimedAt      time.Time `json:"claimed_at"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
	// Notes is the head of the task's journal — where the holders before
	// stopped — newest first, as many as fit in the notes' bound of the
	// budget (notesBound). Absent when the task has none, and on a
	// renewal (no claim read it).
	Notes []taskNoteView `json:"notes,omitempty"`
}

// taskNoteView is a note of a claim's answer. truncated says the text was
// cut to fit the budget of notes: nothing older follows it.
type taskNoteView struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Actor     string    `json:"actor"`
	Text      string    `json:"text"`
	Truncated bool      `json:"truncated,omitempty"`
}

// claimNotesBytes is how much of the byte budget a claim's answer spends on the journal's notes at
// most: the newest that fit in it — under the door's budget when that is smaller (notesBound) —, the
// last one cut with truncated.
const claimNotesBytes = 1500

// notesKeyBytes is what the answer's encoding spends on the key that carries the notes — the comma
// and the name with its colon — beside the array itself.
const notesKeyBytes = len(`,"notes":`)

// notesBound is the room a claim's answer gives its journal: the notes' allowance of claimNotesBytes,
// never more than the door's budget leaves beside the task's own fields and the key that carries the
// notes — the subtraction claimed() makes, its envelope measured as claimed() measures it, so the
// notes spend nothing the answer does not have.
func (t *tools) notesBound(task *service.ClaimedTask) int {
	return min(claimNotesBytes, t.door.MaxResultBytes()-claimedMetaBytes(task, nil)-notesKeyBytes)
}

// noted is the journal's head for a claim's answer: the notes newest first, as many whole as fit in
// bound encoded bytes; the one that does not is cut to the longest prefix of its text that fits — never
// splitting a character — and nothing older follows it; a note whose record alone stands over the
// bound is answered without, the notes before it standing. nil when there are none.
func noted(notes []store.TaskNote, bound int) []taskNoteView {
	if len(notes) == 0 {
		return nil
	}
	out := []taskNoteView{}
	for i := range notes {
		v := taskNoteView{ID: notes[i].ID, At: notes[i].At, Actor: notes[i].Actor, Text: notes[i].Text}
		next := append(append([]taskNoteView{}, out...), v)
		if sdk.JSONBytes(next) <= bound {
			out = next
			continue
		}
		// The record's own keys come before any of its text: a bound that does not hold the record
		// with no text holds no note at all, and the ones selected already are the head — a record
		// past the bound would push the answer over the budget the bound reserves.
		empty := v
		empty.Truncated = true
		empty.Text = ""
		next[len(next)-1] = empty
		if sdk.JSONBytes(next) > bound {
			if len(out) == 0 {
				return nil
			}
			return out
		}
		// The longest prefix that fits (the encoded length only grows with it), found by bisection;
		// truncated is part of what the answer carries, so it is measured too.
		v.Truncated = true
		next[len(next)-1] = v
		lo, hi := 0, len(v.Text)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			t := v
			t.Text = v.Text[:mid]
			next[len(next)-1] = t
			if sdk.JSONBytes(next) <= bound {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		v.Text = v.Text[:lo]
		for v.Text != "" && !utf8.ValidString(v.Text) {
			v.Text = v.Text[:len(v.Text)-1]
		}
		return append(out, v)
	}
	return out
}

// taskClaimOutput is one shape for every claim: the task, or null when the
// queue had nothing ready.
type taskClaimOutput struct {
	Task *claimedTask `json:"task"`
	// Renewed says the token already held this task and the lease was
	// extended; no version was written.
	Renewed bool `json:"renewed,omitempty"`
	// Context is what the memory holds on the task: present on a fresh
	// claim that asked for it, absent otherwise (tasks_context.go).
	Context *taskContextView `json:"context,omitempty"`
	// QueueLeft is how many tasks are ready under the prefix after the one taken, the queue's own count
	// by the board's order: an agent skips task_list before the next claim. Answered by next:true alone,
	// when a task was taken; absent when none was (nothing is ready) and on a claim by path.
	QueueLeft *int `json:"queue_left,omitempty"`
}

type taskUpdateInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	Action string `json:"action"`
	Reason string `json:"reason"`
	// Handoff goes with action release alone: where the holder stopped, a
	// note of the task's journal written with the release, in one request.
	Handoff string `json:"handoff"`
	// Note goes with action complete or fail alone: the task's last note, written under the
	// claim before the transition.
	Note string `json:"note"`
	// Assign goes with action assign alone: the addressee's login, or an empty
	// string that clears it.
	Assign *string `json:"assign"`
}

type taskUpdateOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Version int    `json:"version"`
	// Note is the note the action wrote — a release's handoff, or the last note of a complete or a fail; absent without one.
	Note *noteRef `json:"note,omitempty"`
	// Assign is the addressee the task stands with after the action — the one an assign stored, or the one every
	// other action leaves as it was; absent when the task is addressed to nobody.
	Assign string `json:"assign,omitempty"`
	// Receipt is the addressee's answer to the assign — seen or declined — as the task stands after the action;
	// ReceiptReason why it was declined, with a decline alone. Absent without a receipt.
	Receipt       string `json:"receipt,omitempty"`
	ReceiptReason string `json:"receipt_reason,omitempty"`
}

func (t *tools) taskCreate(ctx context.Context, _ *gomcp.CallToolRequest, in taskCreateInput) (*gomcp.CallToolResult, taskCreateOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out taskCreateOutput
	tok, res := t.door.RequireScope(ctx, mcp.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	v, err := t.door.Service().TaskCreate(ctx, tok, in.Bundle, service.TaskInput{
		Path: in.Path, Title: in.Title, Description: in.Description, DependsOn: in.DependsOn, Body: in.Body, Assign: in.Assign,
	})
	if err != nil {
		return t.door.Fail("task_create", err), out, nil
	}
	out = taskCreateOutput{Bundle: v.Bundle, Path: v.Path, Title: v.Title, Status: v.Status, Version: v.Version, Assign: v.Assignee}
	return nil, out, nil
}

func (t *tools) taskList(ctx context.Context, _ *gomcp.CallToolRequest, in taskListInput) (*gomcp.CallToolResult, taskListOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out taskListOutput
	tok, res := t.door.RequireScope(ctx, mcp.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	keep, res := t.taskFields(in.Fields)
	if res != nil {
		return res, out, nil
	}
	if in.View != "" && in.View != taskViewBoard {
		return t.door.Invalid("task_list", taskViewUnknown, in.View), out, nil
	}
	if in.View == taskViewBoard && in.Bundle == "" {
		return t.door.Invalid("task_list", taskBoardNeedsBundle), out, nil
	}
	assignee, asked := t.taskAssignee(&in, tok)
	if asked && assignee == "" {
		// mine from a token of the installation: the caller has no account, and no task is addressed to one — the
		// empty page, a bundle named or none. The page issues no cursor, so one given is another listing's: refused
		// here as on every other path, before the page is answered.
		if in.Cursor != "" {
			return t.door.Invalid("task_list", taskCursorAnother), out, nil
		}
		return nil, taskListOutput{Tasks: []taskRow{}, Counts: &service.TaskCounts{ByStatus: map[string]int{}, ByFolder: map[string]int{}}}, nil
	}
	// An addressee and no bundle: every bundle the token reads, each by its own order.
	if assignee != "" && in.Bundle == "" {
		return t.taskListAddressed(ctx, tok, &in, assignee, keep)
	}
	_, after, res := t.taskListAfter(&in, assignee)
	if res != nil {
		return res, out, nil
	}
	filter := taskListFilter(&in, assignee, after)
	counts, err := t.door.Service().CountTasks(ctx, tok, in.Bundle, filter)
	if err != nil {
		return t.door.Fail("task_list", err), out, nil
	}
	var (
		rows []service.TaskView
		next string
	)
	if in.View == taskViewBoard {
		rows, next, err = t.door.Service().BoardTasks(ctx, tok, in.Bundle, filter)
	} else {
		rows, next, err = t.door.Service().ListTasks(ctx, tok, in.Bundle, filter)
	}
	if err != nil {
		return t.door.Fail("task_list", err), out, nil
	}
	return t.taskListFitted(&in, assignee, rows, next, counts, keep)
}

// taskAssigneeUnassigned is task_list's assignee that asks for the tasks addressed to nobody.
const taskAssigneeUnassigned = service.LoginUnassigned

// taskAssignee is the addressee task_list was asked by: mine is the caller's account — the login the token
// was made for, or the login of a session —, unassigned is the tasks addressed to nobody, a scope of its own that
// consults no account, and any other value is a login, as the accounts are named. asked says the listing is by an
// addressee. A token of the installation has no account: mine from it asks for the account that is none, and the
// page is the empty one — nothing is addressed to an account the caller has none of; unassigned from it is
// answered as from any token, for nothing of it is the caller's.
func (t *tools) taskAssignee(in *taskListInput, tok *store.Token) (assignee string, asked bool) {
	switch a := strings.ToLower(strings.TrimSpace(in.Assignee)); {
	case a == "":
		return "", false
	case a == taskAssigneeUnassigned:
		return a, true
	case a == taskAssigneeMine && tok.UserLogin == "":
		return "", true
	case a == taskAssigneeMine:
		return tok.UserLogin, true
	default:
		return a, true
	}
}

// taskListFilter is the service's filter of a listing. The word unassigned asks for the tasks addressed to nobody:
// Assignee stays empty beside Unassigned, as the service requires. The cursor's scope keeps the word itself, in the
// addressee's place, so a page of the unassigned is continued as its own listing and refused by any other.
func taskListFilter(in *taskListInput, assignee, after string) service.TaskFilter {
	f := service.TaskFilter{Status: in.Status, Prefix: in.Prefix, Limit: in.Limit, Cursor: after, Assignee: assignee}
	if assignee == taskAssigneeUnassigned {
		f.Assignee, f.Unassigned = "", true
	}
	return f
}

// taskListAddressed is task_list with an addressee and no bundle: every bundle the token reads, the bundles in
// the order of their slugs and each in path order, one page; its cursor names the bundle the page stopped in.
func (t *tools) taskListAddressed(ctx context.Context, tok *store.Token, in *taskListInput, assignee string, keep map[string]bool) (*gomcp.CallToolResult, taskListOutput, error) {
	var out taskListOutput
	bundle, after, res := t.taskListAfter(in, assignee)
	if res != nil {
		return res, out, nil
	}
	filter := taskListFilter(in, assignee, after)
	filter.CursorBundle = bundle
	// The counts are the scope's, never a page's: the cursor is not theirs.
	counts, err := t.door.Service().CountTasksAddressed(ctx, tok, &service.TaskFilter{Prefix: in.Prefix, Assignee: filter.Assignee, Unassigned: filter.Unassigned})
	if err != nil {
		return t.door.Fail("task_list", err), out, nil
	}
	rows, _, next, err := t.door.Service().ListTasksAddressed(ctx, tok, &filter)
	if err != nil {
		return t.door.Fail("task_list", err), out, nil
	}
	return t.taskListFitted(in, assignee, rows, next, counts, keep)
}

// taskListAfter is where the page starts: the bundle and the row after which its cursor names. A cursor of
// another listing — another addressee, scope, status or prefix — is refused, not continued: the scope is one named
// bundle or every bundle, and over every bundle the cursor names the bundle the page stopped in, which is a place
// in that listing and not its scope.
func (t *tools) taskListAfter(in *taskListInput, assignee string) (bundle, after string, res *gomcp.CallToolResult) {
	if in.Cursor == "" {
		return in.Bundle, "", nil
	}
	bundle, after, ok := t.door.PageBy(in.Cursor, taskScopeKey(in.Bundle, assignee, in.View), in.Prefix, in.Status)
	if !ok || in.Bundle != "" && bundle != in.Bundle {
		return "", "", t.door.Invalid("task_list", taskCursorAnother)
	}
	return bundle, after, nil
}

// taskCursorAnother is the refusal of a cursor of another listing — another addressee, scope, view, status or
// prefix: it is not continued. The listing that answers the empty page issues no cursor, and refuses one the
// same way.
const taskCursorAnother = "the cursor belongs to another listing (another addressee, scope, view, status or prefix); start again without it"

// taskCountsFolderCap is how many folders the answer's by_folder carries at most: the counts are the scope's,
// whatever the page, and a key for every first path segment of a scope of many folders could outweigh the rows
// — the highest counts are kept, ties by folder name, and the rest named by their number alone.
const taskCountsFolderCap = 64

// fitCounts is the counts a page answers, bounded: the folder cap first, then — while the envelope of the
// page and its first row exceeds the byte budget — by_folder's least folders dropped, in the order the cap
// kept them. FitRowsTo can give up only rows, so the counts leave the room the rows spend first: a page
// whose counts alone stand over the budget would refuse every non-empty page of the scope.
func (t *tools) fitCounts(in *taskListInput, assignee string, counts *service.TaskCounts, first []taskRow) *service.TaskCounts {
	if counts == nil {
		return nil
	}
	kept := counts.CapFolders(taskCountsFolderCap)
	for len(kept) > 0 && !sdk.FitsBudget(t.taskListPage(in, assignee, first, counts), t.door.MaxResultBytes()) {
		delete(counts.ByFolder, kept[len(kept)-1])
		counts.ByFolderOmitted++
		kept = kept[:len(kept)-1]
	}
	return counts
}

// taskListFitted is the page as answered: the service pages by the limit; the byte budget may cut the page
// shorter, and the cursor follows the last row kept. The counts are fitted before the rows — the folder cap,
// then the budget, so they are never what keeps a row out. Counts that stand over the budget even shrunk
// refuse the page — an empty page's too, whose envelope is the counts alone. A page with rows of which none
// fits is refused, naming the budget and the first row: an empty page without a cursor reads as the
// listing's end, and the tasks after that row would stay out of reach.
func (t *tools) taskListFitted(in *taskListInput, assignee string, views []service.TaskView, next string, counts *service.TaskCounts, keep map[string]bool) (*gomcp.CallToolResult, taskListOutput, error) {
	var out taskListOutput
	rows := taskRows(views, keep)
	first := rows
	if len(first) > 1 {
		first = first[:1]
	}
	counts = t.fitCounts(in, assignee, counts, first)
	kept := mcp.FitRowsTo(t.door.MaxResultBytes(), rows, func(rows []taskRow) any { return t.taskListPage(in, assignee, rows, counts) })
	if counts != nil && !sdk.FitsBudget(t.taskListPage(in, assignee, nil, counts), t.door.MaxResultBytes()) {
		return t.door.Fail("task_list", fmt.Errorf("the byte budget (%d bytes) cannot hold the scope's counts (%d folders left out already); narrow the prefix",
			t.door.MaxResultBytes(), counts.ByFolderOmitted)), out, nil
	}
	if len(kept) == 0 && len(rows) > 0 {
		return t.door.Fail("task_list", fmt.Errorf("the byte budget (%d bytes) cannot hold the first task of the page, %s; raise CAPSA_MCP_MAX_RESULT_BYTES",
			t.door.MaxResultBytes(), views[0].Path)), out, nil
	}
	out = *t.taskListPage(in, assignee, kept, counts)
	if out.Tasks == nil {
		out.Tasks = []taskRow{}
	}
	if len(kept) == len(rows) && next == "" {
		out.NextCursor = ""
	}
	return nil, out, nil
}

// taskListPage is a page as answered: its rows, the counts, and the cursor of the last row kept — bound to the
// listing's addressee, and over every bundle made for the bundle the last row is in.
func (t *tools) taskListPage(in *taskListInput, assignee string, rows []taskRow, counts *service.TaskCounts) *taskListOutput {
	o := taskListOutput{Tasks: rows, Counts: counts}
	if len(rows) > 0 {
		// The cursor names the bundle the page stopped in: the listing's own, or — over every bundle, where a
		// row names its — the last row's.
		bundle := in.Bundle
		if bundle == "" {
			bundle = rows[len(rows)-1].Bundle
		}
		o.NextCursor = t.door.PageByCursor(taskScopeKey(in.Bundle, assignee, in.View), bundle, in.Prefix, in.Status, rows[len(rows)-1].Path)
	}
	return &o
}

func (t *tools) taskClaim(ctx context.Context, req *gomcp.CallToolRequest, in taskClaimInput) (*gomcp.CallToolResult, taskClaimOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out taskClaimOutput
	tok, res := t.door.RequireScope(ctx, mcp.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	// The lease names who is calling: the transport first, the call's own
	// parameters for what it left empty.
	ctx, err := t.door.CallerOf(ctx, req, in.Session, in.Harness, in.Machine)
	if err != nil {
		return t.door.Invalid("task_claim", "%s", err), out, nil
	}
	var (
		task    *service.ClaimedTask
		renewed bool
	)
	// The two forms are told apart here, not by the schema: a `oneOf` of the two refused a call that
	// carried `next: false` beside its path, in words that named two anonymous schemas.
	switch {
	case in.Path != "" && in.Next:
		return t.door.Invalid("task_claim", "give path (this task) or next:true (the next ready task), not both"), out, nil
	case in.Path != "":
		task, err = t.door.Service().ClaimTask(ctx, tok, in.Bundle, in.Path, in.Holder)
		if errors.Is(err, service.ErrTaskClaimed) {
			// A live lease stands on the task. This token's own is renewed
			// (no version is written); another token's leaves the claim's
			// error standing, which names the holder and when the lease ends.
			if again, rerr := t.door.Service().RenewTask(ctx, tok, in.Bundle, in.Path); rerr == nil {
				task, err, renewed = again, nil, true
			}
		}
	case in.Next:
		task, err = t.door.Service().ClaimNextTask(ctx, tok, in.Bundle, in.Prefix, in.Holder)
	default:
		return t.door.Invalid("task_claim", "give path (this task) or next:true (the next ready task)"), out, nil
	}
	if err != nil {
		return t.door.NotFoundAnswer(ctx, "task_claim", in.Bundle, in.Path, "task_list shows the tasks of "+in.Bundle, err), out, nil
	}
	if task == nil {
		return nil, out, nil // nothing ready: task:null
	}
	out.Renewed = renewed
	out.QueueLeft = task.QueueLeft
	out.Task = t.claimed(task, nil)
	if in.Context && !renewed {
		// A read of its own, after the claim: a renewal answers none, as it
		// answers no notes.
		block := t.claimContext(ctx, tok, task)
		out.Task, out.Context = t.claimed(task, block), block
	}
	return nil, out, nil
}

// claimedMetaBytes is what a claim's answer carries beside the content and the context: the task's own
// fields and its journal, measured as claimed() measures them — the paging keys at their longest — so
// the window the content's cut leaves and the one the passages' cut leaves agree.
func claimedMetaBytes(task *service.ClaimedTask, notes []taskNoteView) int {
	return sdk.JSONBytes(claimedTask{Bundle: task.Bundle, Path: task.Path, Title: task.Title, Status: task.Status, Version: task.Version,
		Truncated: true, NextOffset: 1 << 30, ContentBytes: 1 << 31, Holder: task.Holder, Session: task.Session, Harness: task.Harness,
		Machine: task.Machine, ClaimedAt: task.ClaimedAt, LeaseExpiresAt: task.LeaseExpiresAt, Notes: notes})
}

// claimed is the answer's view of a claimed task, its content in a window
// that leaves room for the context beside it (nil: none).
func (t *tools) claimed(task *service.ClaimedTask, block *taskContextView) *claimedTask {
	// The journal's head came back in the claim's own request; its bytes are
	// part of the answer, so the content's window leaves room for them.
	notes := noted(task.Notes, t.notesBound(task))
	out := &claimedTask{Bundle: task.Bundle, Path: task.Path, Title: task.Title, Status: task.Status, Version: task.Version,
		Holder: task.Holder, Session: task.Session, Harness: task.Harness, Machine: task.Machine, ClaimedAt: task.ClaimedAt,
		LeaseExpiresAt: task.LeaseExpiresAt, Notes: notes}
	overhead := claimedMetaBytes(task, notes)
	// The context beside the task is part of the answer too: its bytes are
	// the window's to leave.
	if block != nil {
		overhead += sdk.JSONBytes(block)
	}
	part, more, next, size := t.door.CutText(task.Content, 0, 0, t.door.MaxResultBytes()-overhead)
	out.Content, out.Truncated = part, more
	if more {
		out.NextOffset, out.ContentBytes = next, size
	}
	return out
}

func (t *tools) taskNote(ctx context.Context, _ *gomcp.CallToolRequest, in taskNoteInput) (*gomcp.CallToolResult, taskNoteOutput, error) {
	var out taskNoteOutput
	tok, res := t.door.RequireScope(ctx, mcp.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	noted, err := t.door.Service().NoteTask(ctx, tok, in.Bundle, in.Path, in.Text)
	if err != nil {
		return t.door.NotFoundAnswer(ctx, "task_note", in.Bundle, in.Path, "task_list shows the tasks of "+in.Bundle, err), out, nil
	}
	out = taskNoteOutput{Bundle: in.Bundle, Path: in.Path, Note: noteRef{ID: noted.ID, At: noted.At}, LeaseExpiresAt: noted.LeaseUntil}
	return nil, out, nil
}

// fitReason fits the reason of a decline to the byte budget, as the budget fits a page: the envelope is the answer
// as it is encoded with the reason in its place, and the reason is the longest prefix of itself — never through a
// character — that stands with the marker saying how many bytes were left out. The stored reason is whole: the cut
// is the answer's alone, after the write has landed.
func (t *tools) fitReason(out *taskUpdateOutput) {
	reason, budget := out.ReceiptReason, t.door.MaxResultBytes()
	if reason == "" {
		return
	}
	with := func(s string) taskUpdateOutput {
		c := *out
		c.ReceiptReason = s
		return c
	}
	if sdk.FitsBudget(with(reason), budget) {
		return
	}
	// The answer only grows with the prefix — a byte of it adds at least one encoded byte, and the marker loses a
	// digit far more rarely —, so the longest one that fits is found by halves.
	lo, hi := 0, len(reason)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if sdk.FitsBudget(with(reason[:mid]+mcp.CutMarker(len(reason)-mid)), budget) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	// The prefix ends at a character's start; one that lost a digit's room steps back by a character.
	for lo > 0 && !utf8.RuneStart(reason[lo]) {
		lo--
	}
	for lo > 0 && !sdk.FitsBudget(with(reason[:lo]+mcp.CutMarker(len(reason)-lo)), budget) {
		_, w := utf8.DecodeLastRuneInString(reason[:lo])
		lo -= w
	}
	if lo == 0 && !sdk.FitsBudget(with(mcp.CutMarker(len(reason))), budget) {
		out.ReceiptReason = ""
		return
	}
	out.ReceiptReason = reason[:lo] + mcp.CutMarker(len(reason)-lo)
}

func (t *tools) taskUpdate(ctx context.Context, _ *gomcp.CallToolRequest, in *taskUpdateInput) (*gomcp.CallToolResult, taskUpdateOutput, error) {
	var out taskUpdateOutput
	if in == nil { // a call with no arguments gives a pointer input as nil: it reads as the zero value
		in = new(taskUpdateInput)
	}
	tok, res := t.door.RequireScope(ctx, mcp.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	if in.Handoff != "" && in.Action != "release" {
		// The schema cannot refuse the mix of two optional properties.
		return t.door.Invalid("task_update", "handoff goes with action release alone: a %s writes no handoff", in.Action), out, nil
	}
	if in.Reason != "" && in.Action != "fail" && in.Action != "declined" {
		return t.door.Invalid("task_update", "reason goes with action fail or declined alone: a %s writes no reason", in.Action), out, nil
	}
	if in.Note != "" && in.Action != "complete" && in.Action != "fail" {
		// The schema cannot refuse the mix of two optional properties.
		return t.door.Invalid("task_update", "note goes with action complete or fail alone: a %s writes no note", in.Action), out, nil
	}
	v, note, res := t.taskTransition(ctx, tok, in)
	if res != nil {
		return res, out, nil
	}
	out = taskUpdateOutput{Bundle: v.Bundle, Path: v.Path, Status: v.Status, Version: v.Version, Note: note, Assign: v.Assignee,
		Receipt: v.Receipt, ReceiptReason: v.ReceiptReason}
	t.fitReason(&out)
	return nil, out, nil
}

// taskTransition makes the task's transition and answers with the task as it
// stands — and the note, when a release carried a handoff; a refusal or a
// failure is the answer instead.
func (t *tools) taskTransition(ctx context.Context, tok *store.Token, in *taskUpdateInput) (*service.ConceptView, *noteRef, *gomcp.CallToolResult) {
	var (
		v    *service.ConceptView
		note *noteRef
		err  error
	)
	switch in.Action {
	case "complete", "fail":
		if in.Note != "" {
			return t.closedWithNote(ctx, tok, in)
		}
		if in.Action == "complete" {
			v, err = t.door.Service().CompleteTask(ctx, tok, in.Bundle, in.Path)
		} else {
			v, err = t.door.Service().FailTask(ctx, tok, in.Bundle, in.Path, in.Reason)
		}
	case "cancel":
		v, err = t.door.Service().CancelTask(ctx, tok, in.Bundle, in.Path)
	case "release":
		return t.released(ctx, tok, in)
	case "reopen":
		v, err = t.door.Service().ReopenTask(ctx, tok, in.Bundle, in.Path)
	case "assign":
		if in.Assign == nil {
			// The schema cannot refuse an action that needs a property.
			return nil, nil, t.door.Invalid("task_update", "action assign needs assign: the addressee's login, or an empty string to clear it")
		}
		v, err = t.door.Service().AssignTask(ctx, tok, in.Bundle, in.Path, *in.Assign)
	case "seen":
		v, err = t.door.Service().ReceiptTask(ctx, tok, in.Bundle, in.Path, okf.ReceiptSeen, "")
	case "declined":
		if strings.TrimSpace(in.Reason) == "" {
			// The schema cannot refuse an action that needs a property.
			return nil, nil, t.door.Invalid("task_update", "action declined needs reason: why you decline, one to 2000 characters")
		}
		v, err = t.door.Service().ReceiptTask(ctx, tok, in.Bundle, in.Path, okf.ReceiptDeclined, in.Reason)
	default:
		return nil, nil, t.door.Invalid("task_update", "unknown action %q", in.Action)
	}
	if err != nil {
		return nil, nil, t.taskUpdateFailure(ctx, in, err)
	}
	return v, note, nil
}

// closedWithNote is a complete or a fail carrying the task's last note: the note is written under the claim
// first, then the transition — and the note is for the answer. A refusal or a failure is the answer.
func (t *tools) closedWithNote(ctx context.Context, tok *store.Token, in *taskUpdateInput) (*service.ConceptView, *noteRef, *gomcp.CallToolResult) {
	var (
		out *service.ClosedTask
		err error
	)
	if in.Action == "fail" {
		out, err = t.door.Service().FailTaskWithNote(ctx, tok, in.Bundle, in.Path, in.Reason, in.Note)
	} else {
		out, err = t.door.Service().CompleteTaskWithNote(ctx, tok, in.Bundle, in.Path, in.Note)
	}
	if err != nil {
		return nil, nil, t.taskUpdateFailure(ctx, in, err)
	}
	return out.ConceptView, &noteRef{ID: out.Note.ID, At: out.Note.At}, nil
}

// released is a release: with a handoff, through the release that writes the note with its version —
// and the note for the answer; without one, the plain release. A refusal or a failure is the answer.
func (t *tools) released(ctx context.Context, tok *store.Token, in *taskUpdateInput) (*service.ConceptView, *noteRef, *gomcp.CallToolResult) {
	if in.Handoff == "" {
		v, err := t.door.Service().ReleaseTask(ctx, tok, in.Bundle, in.Path)
		if err != nil {
			return nil, nil, t.taskUpdateFailure(ctx, in, err)
		}
		return v, nil, nil
	}
	out, err := t.door.Service().ReleaseTaskWithHandoff(ctx, tok, in.Bundle, in.Path, in.Handoff)
	if err != nil {
		return nil, nil, t.taskUpdateFailure(ctx, in, err)
	}
	if out.Note == nil {
		return out.ConceptView, nil, nil
	}
	return out.ConceptView, &noteRef{ID: out.Note.ID, At: out.Note.At}, nil
}

// taskUpdateFailure is a transition's failure as the tool answers it: a task
// no lease of this token holds names the way in, a missing task is not found
// — and the service's own error is the answer for the rest.
func (t *tools) taskUpdateFailure(ctx context.Context, in *taskUpdateInput, err error) *gomcp.CallToolResult {
	switch {
	case errors.Is(err, service.ErrTaskNotClaimed):
		// No lease of this token is on the task — never claimed, released,
		// or run out: the claim is the way in, the same call follows it.
		return t.door.Fail("task_update", fmt.Errorf("%s/%s has no claim of this token (never claimed, released, or run out); task_claim %s/%s, then repeat the call with the same token", in.Bundle, in.Path, in.Bundle, in.Path))
	case service.TaskHeldByAnother(err):
		// Another token's lease: its holder's word stands, and the claim
		// takes the task once the lease runs out.
		return t.door.Fail("task_update", fmt.Errorf("%s — its holder renews or releases it; task_claim takes the task once the lease runs out", err.Error()))
	case errors.Is(err, service.ErrNotFound):
		return t.door.NotFoundResult(ctx, "task_update", in.Bundle, in.Path, "task_list shows the tasks of "+in.Bundle, err)
	}
	return t.door.Fail("task_update", err)
}

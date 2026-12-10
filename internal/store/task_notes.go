package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// A task's journal: the notes a worker leaves behind the task, where it
// stopped. A note is a node of the label TaskNote behind a HAS_NOTE edge from
// the task's own node — not a property of the task and not a part of its body
// — and it is never OKF content: an export writes none of it. An entry of
// the journal is a Concept behind the same edge (concepts_write.go, a write
// under a task); every read here answers the notes alone.
//
// There is no counter and no version (doc.go, rule 3 is kept another way):
// the journal's order is the node's own id, `nid`, set by the entry after
// the create — as QueryLog's is — because a counter is a conflict under
// parallel writers. The notes are read through the traversal from
// the task, never as a label scan.

// MaxTaskNoteText is the most characters a note's text carries, after
// trimming. The least is one.
const MaxTaskNoteText = 2000

// TaskNotePage is how many notes one page of the journal reads when the
// caller names no limit.
const TaskNotePage = 50

// ActionTaskNote is the audit action of a note: identifiers only — the
// bundle, the task's path and its id. It is how the change feed shows it.
const ActionTaskNote = "task.note"

// ActionTaskEntry is the audit action of an entry's write: a concept written
// under its task (WriteOptions.UnderTask), with the row of a concept write.
const ActionTaskEntry = "task.entry"

// noteProps are what a read of the journal asks of a note.
var noteProps = []string{propID, "nid", "at", "actor", propText}

// notesBehind is the journal of the nodes a traversal stands on: the notes
// behind their HAS_NOTE edges. An entry of the journal is a Concept behind
// the same edge, and no read of the notes answers it: the label alone does.
func notesBehind(from *helix.Traversal) *helix.Traversal {
	return from.Out(helixdb.EdgeHasNote).HasLabel(helixdb.LabelTaskNote)
}

// headOf is the head of the journal of the nodes of from: the newest notes
// behind them, at most limit, newest first — the newest-first page's one
// bound (below the smallest id a node has), read through the traversal.
func headOf(from string, limit int) *helix.Traversal {
	return notesBehind(helix.G().N(helix.NodeVar(from))).
		Where(helix.PredGt("nid", -1)).
		OrderBy("nid", helix.OrderDesc).Limit(limit)
}

// Notes decodes a variable's rows as notes of a journal, newest first; nil
// when there are none.
func (a *Answer) Notes(name string) ([]TaskNote, error) {
	rows, err := a.Rows(name)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return notesOfRows(rows)
}

// notesOfRows is rows of noteProps as notes.
func notesOfRows(rows []Row) ([]TaskNote, error) {
	out := make([]TaskNote, 0, len(rows))
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
		out = append(out, TaskNote{ID: rows[i].ID(), At: rows[i].Time("at"), Actor: rows[i].Str("actor"), Text: rows[i].Str(propText)})
	}
	return out, nil
}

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

// LeaseHeldError is ErrLeaseHeld with what the next holder needs to know:
// who holds the task and until when (the server's clock, as the lease names
// it). The holder is an identifier — never content. Path is the task's path,
// where the store read it: a concept write names the task that refused — the
// one the file names or the one the stored entry stands behind.
type LeaseHeldError struct {
	Holder string
	Until  time.Time
	Path   string
}

func (e *LeaseHeldError) Error() string {
	return fmt.Sprintf("%v: %s until %s", ErrLeaseHeld, e.Holder, e.Until.UTC().Format(time.RFC3339))
}

func (e *LeaseHeldError) Unwrap() error { return ErrLeaseHeld }

// AddTaskNote appends a note to the journal of the task conceptID, in one
// request: the note's node behind a HAS_NOTE edge, then its audit row —
// last, under the same lane, so a refused note writes no row. The lane is
// the lease rule of a put (lease.go, exceptLeaseOf): the holder
// notes freely, a lease of ANOTHER token on the task — ran out or not —
// refuses the note with an error that is ErrLeaseHeld and names the holder
// and the end (LeaseHeldError). b and path are what the audit row names,
// and the lane checks them against the task: anything else — an unknown id,
// a concept that is not a task, another bundle's or path's — is
// ErrNotFound. No version is written: a note is not a transition.
func (r *Repo) AddTaskNote(ctx context.Context, conceptID int64, tokenID, text string, audit AuditRow, b *Bundle, path string) (TaskNote, error) {
	const op = "add task note"
	text, err := noteText(text, b, path)
	if err != nil {
		return TaskNote{}, err
	}
	w := newWrite("task_note")
	token := w.Str("token", tokenID)
	w.Bind("t", taskNode(conceptID))
	w.When("ok", "t", Of("t",
		helix.PredEq(propType, okf.TaskType),
		helix.PredEq("bundle", w.Str("bundle", b.Slug)),
		helix.PredEq(propPath, w.Str(propPath, path)),
		exceptLeaseOf(token),
	))
	w.When("n", "ok", helix.G().N(helix.NodeVar("ok")).AddN(helixdb.LabelTaskNote, helix.Props{
		helix.Prop("at", now()),
		helix.Prop("actor", token),
		helix.Prop(propText, w.Str(propText, text)),
	}))
	w.Edge("e", "n", "ok", helixdb.EdgeHasNote, "n", nil)
	// nid is the node's own id (ExprID() inside the add_n is not it: the
	// create has no current element of its own): the entry after sets it.
	w.When("nid", "n", helix.G().N(helix.NodeVar("n")).SetProperty("nid", helix.ExprID()))
	// The lease that refused the lane — another token's, ran out or not —
	// read in the same request, so the refusal names the holder and the end.
	w.Bind("held", taskNode(conceptID).
		Where(helix.PredAnd(helix.PredEq(propType, okf.TaskType), leaseOfAnother(token))).
		ValueMap(leaseHolder, leaseUntil))
	w.Project("got", "n", propID, "at")
	// The row's action is the store's to name, whatever the caller passed.
	audit.Action = ActionTaskNote
	w.CounterIf("n", helixdb.AuditCounter)
	w.AuditIf("n", audit, b, path, map[string]any{"task": conceptID, propChanged: true})
	ans, err := r.Send(ctx, w)
	if err != nil {
		return TaskNote{}, fmt.Errorf("%s: %w", op, err)
	}
	return noteAnswer(ans, op, conceptID, tokenID, text)
}

// noteText is a note's text as it is stored — trimmed, 1 to MaxTaskNoteText
// characters — and the bundle and the task's path the audit row names; a
// note without them is ErrInvalidTaskNote.
func noteText(text string, b *Bundle, path string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > MaxTaskNoteText {
		return "", fmt.Errorf("%w: a note is 1 to %d characters, after trimming", ErrInvalidTaskNote, MaxTaskNoteText)
	}
	if b == nil || path == "" {
		return "", fmt.Errorf("%w: the audit row names the bundle and the task's path", ErrInvalidTaskNote)
	}
	return text, nil
}

// noteAnswer reads what the request's answer brought back: the note's row;
// else the lease that refused the lane, as ErrLeaseHeld naming the holder and
// the end; else no task of that bundle and path, ErrNotFound.
func noteAnswer(ans *Answer, op string, conceptID int64, tokenID, text string) (TaskNote, error) {
	row, found, err := ans.Row("got")
	if err != nil {
		return TaskNote{}, fmt.Errorf("%s: the note did not come back: %w", op, err)
	}
	if found {
		if err := row.Err(); err != nil {
			return TaskNote{}, fmt.Errorf("%s: %w", op, err)
		}
		return TaskNote{ID: row.ID(), At: row.Time("at"), Actor: tokenID, Text: text}, nil
	}
	if held, ok, err := ans.Row("held"); err != nil {
		return TaskNote{}, fmt.Errorf("%s: the lease that refused it: %w", op, err)
	} else if ok {
		if err := held.Err(); err != nil {
			return TaskNote{}, fmt.Errorf("%s: the lease that refused it: %w", op, err)
		}
		return TaskNote{}, &LeaseHeldError{Holder: held.Str(leaseHolder), Until: held.Time(leaseUntil)}
	}
	return TaskNote{}, fmt.Errorf("%s: no task %d at that bundle and path, or it is the holder's: %w", op, conceptID, ErrNotFound)
}

// ListTaskNotes reads a page of the task's journal, newest first: the notes
// behind its HAS_NOTE edges whose id is below before — 0 is the head of
// journal — down to limit rows (TaskNotePage when limit is not positive).
// One native read with one bound (doc.go, rule 1), through the traversal
// from the task; the next page starts at the last note's ID. An unknown id
// is an empty page.
func (r *Repo) ListTaskNotes(ctx context.Context, conceptID, before int64, limit int) ([]TaskNote, error) {
	const op = "list task notes"
	if limit <= 0 {
		limit = TaskNotePage
	}
	q := helix.ReadQuery("task_notes")
	notes := notesBehind(taskNode(conceptID))
	if before > 0 {
		notes = notes.Where(helix.PredLt("nid", q.ParamI64("before", before)))
	} else {
		// Below the smallest id a node has: 0, in a fresh graph.
		notes = notes.Where(helix.PredGt("nid", q.ParamI64("head", -1)))
	}
	q.VarAs("notes", notes.OrderBy("nid", helix.OrderDesc).Limit(limit).ValueMap(noteProps...))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("notes"), &out); err != nil {
		return nil, opErr(op, err)
	}
	rows, err := Rows(out["notes"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	page, err := notesOfRows(rows)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return page, nil
}

// noteEdge is one HAS_NOTE edge as the edges read answers it: the task
// (`$from`) and the note (`$to`).
type noteEdge struct{ from, to int64 }

// handoffOf is the handoff a concept write carries (WriteOptions.Handoff)
// as it is stored — trimmed, 1 to MaxTaskNoteText characters; "" when the
// write carries none — and its refusals, before anything is sent: a handoff
// is a note that the write of a stored Task leaves, with its audit row and
// the token that notes — the note's actor, the journal's rule — so a
// creation, a concept of another type and a write without its row leave
// none (ErrInvalidTaskNote).
func handoffOf(o *WriteOptions, c *Concept, b *Bundle) (string, error) {
	if o.Handoff == "" {
		return "", nil
	}
	if o.MustNotExist || c.Type != okf.TaskType || o.Audit == nil || o.Audit.TokenID == "" {
		return "", fmt.Errorf("%w: a handoff is a note the write of a stored Task leaves, with its audit row and the token that notes", ErrInvalidTaskNote)
	}
	return noteText(o.Handoff, b, c.Path)
}

// handoff is the note a concept write carries with it, under the lane that
// changed the concept (concepts_write.go, changedLane) — after the version,
// before the audit row: one request holds them, so the lane's guards, the
// version and the lease rule, are the note's, and a refused write leaves no
// note. The node, its HAS_NOTE edge and its nid are written as AddTaskNote
// writes them; the row comes back for the answer (handoffWrote). The actor
// is the token's id, as every note's is.
func (x *conceptRequest) handoff(lane string) {
	w := x.w
	if x.o.Handoff == "" {
		return
	}
	w.When("handoff", lane, helix.G().N(helix.NodeVar(lane)).AddN(helixdb.LabelTaskNote, helix.Props{
		helix.Prop("at", now()),
		helix.Prop("actor", w.Str("handoff_actor", x.o.Audit.TokenID)),
		helix.Prop(propText, w.Str("handoff_text", strings.TrimSpace(x.o.Handoff))),
	}))
	w.Edge("handoff_edge", "handoff", lane, helixdb.EdgeHasNote, "handoff", nil)
	w.When("handoff_nid", "handoff", helix.G().N(helix.NodeVar("handoff")).SetProperty("nid", helix.ExprID()))
	w.Project("handoff_got", "handoff", propID, "at")
}

// handoffWrote is the note the changed lane wrote (conceptRequest.handoff),
// as its own request answered it. The lane wrote, so the note's row is
// there: one that is not is an error, never a note guessed.
func handoffWrote(ans *Answer, o *WriteOptions) (*TaskNote, error) {
	const op = "upsert concept"
	row, found, err := ans.Row("handoff_got")
	if err != nil {
		return nil, fmt.Errorf("%s: the handoff did not come back: %w", op, err)
	}
	if !found {
		return nil, fmt.Errorf("%s: the changed write left no handoff: %w", op, ErrInvalidTaskNote)
	}
	if err := row.Err(); err != nil {
		return nil, fmt.Errorf("%s: the handoff: %w", op, err)
	}
	return &TaskNote{ID: row.ID(), At: row.Time("at"), Actor: o.Audit.TokenID, Text: strings.TrimSpace(o.Handoff)}, nil
}

// taskNoteEdges is one native read of the HAS_NOTE edges that leave the
// tasks conceptIDs and lead to a note — an entry of the journal is a
// Concept behind the same edge, and is no note here — each with its `$from`
// (the shape ListDependsOn reads links in): the edges as they stand, and the
// notes among the nodes they lead to, in one request. No ids, no request; no
// edge, nil. The read is bounded by the tasks it starts from; the journal
// itself is paged by ListTaskNotes.
func (r *Repo) taskNoteEdges(ctx context.Context, conceptIDs []int64) ([]noteEdge, error) {
	const op = "count task notes"
	if len(conceptIDs) == 0 {
		return nil, nil
	}
	q := helix.ReadQuery("task_note_counts")
	ids := q.ParamArray("ids", conceptIDs, helix.ParamTypeI64())
	q.VarAs("edges", helix.G().N(helix.NodeParam(ids.Name)).OutE(helixdb.EdgeHasNote).ValueMap("$from", "$to"))
	q.VarAs("notes", notesBehind(helix.G().N(helix.NodeParam(ids.Name))).ValueMap(propID))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("edges", "notes"), &out); err != nil {
		return nil, opErr(op, err)
	}
	rows, err := Rows(out["edges"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	notes, err := Rows(out["notes"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	isNote := make(map[int64]bool, len(notes))
	for i := range notes {
		if err := notes[i].Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		isNote[notes[i].ID()] = true
	}
	edges := make([]noteEdge, 0, len(rows))
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		if to := rows[i].Int64("$to"); isNote[to] {
			edges = append(edges, noteEdge{from: rows[i].Int64("$from"), to: to})
		}
	}
	return edges, nil
}

// TasksBehind is the tasks the concepts conceptIDs stand behind today: a
// HAS_NOTE edge runs from each of them to a concept, as an entry of a journal
// hangs under its task. In one read — the edges that reach the concepts, and
// the Tasks among the nodes they come from — each concept's tasks, each with
// its id and its path, in path order. Only a Task is answered, and a concept
// behind no task, or no concept, is absent from the answer. No ids, no
// request. The read is bounded by the concepts it starts from. A write of a
// concept asks the lease of each, beside the one its new file names
// (WriteOptions.UnderTask): a file that drops x-capsa-task or names another
// task leaves a journal only by its holder's hand.
func (r *Repo) TasksBehind(ctx context.Context, conceptIDs []int64) (map[int64][]UnderTask, error) {
	const op = "tasks behind"
	behind := make(map[int64][]UnderTask, len(conceptIDs))
	if len(conceptIDs) == 0 {
		return behind, nil
	}
	q := helix.ReadQuery("tasks_behind")
	ids := q.ParamArray("ids", conceptIDs, helix.ParamTypeI64())
	q.VarAs("edges", helix.G().N(helix.NodeParam(ids.Name)).InE(helixdb.EdgeHasNote).ValueMap("$from", "$to"))
	q.VarAs("tasks", helix.G().N(helix.NodeParam(ids.Name)).In(helixdb.EdgeHasNote).
		Where(helix.PredEq(propType, okf.TaskType)).ValueMap(propID, propPath))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("edges", "tasks"), &out); err != nil {
		return nil, opErr(op, err)
	}
	edges, err := Rows(out["edges"])
	if err != nil {
		return nil, opErr(op, err)
	}
	nodes, err := Rows(out["tasks"])
	if err != nil {
		return nil, opErr(op, err)
	}
	tasks := make(map[int64]UnderTask, len(nodes))
	for i := range nodes {
		if err := nodes[i].Err(); err != nil {
			return nil, opErr(op, err)
		}
		tasks[nodes[i].ID()] = UnderTask{ConceptID: nodes[i].ID(), Path: nodes[i].Str(propPath)}
	}
	for i := range edges {
		if err := edges[i].Err(); err != nil {
			return nil, opErr(op, err)
		}
		if task, ok := tasks[edges[i].Int64("$from")]; ok {
			behind[edges[i].Int64("$to")] = append(behind[edges[i].Int64("$to")], task)
		}
	}
	for id, list := range behind {
		slices.SortFunc(list, func(a, b UnderTask) int { return cmp.Compare(a.Path, b.Path) })
		behind[id] = list
	}
	return behind, nil
}

// CountTaskNotes is how many notes each of the tasks conceptIDs carries, by
// the task's id: the edges read (taskNoteEdges), counted here — a counter
// would be a conflict under parallel writers. A task with no note is
// absent from the answer. No ids, no request.
func (r *Repo) CountTaskNotes(ctx context.Context, conceptIDs []int64) (map[int64]int, error) {
	edges, err := r.taskNoteEdges(ctx, conceptIDs)
	if err != nil || len(edges) == 0 {
		return nil, err
	}
	counts := make(map[int64]int, len(edges))
	for _, e := range edges {
		counts[e.from]++
	}
	return counts, nil
}

// TaskNoteHeads is CountTaskNotes carrying each task's newest note: the
// same edges read — a note's nid is its node's own id, so the greatest
// `$to` behind a task is its newest note — and then one read of those
// notes' nodes by their ids. Two requests, both bounded by the tasks they
// start from: at most one note a task, whatever the journal carries. A task
// with no note is absent from both answers; no ids, no request. It is the
// board's read: a card shows the count and the newest note.
func (r *Repo) TaskNoteHeads(ctx context.Context, conceptIDs []int64) (counts map[int64]int, heads map[int64]TaskNote, err error) {
	const op = "task note heads"
	edges, err := r.taskNoteEdges(ctx, conceptIDs)
	if err != nil || len(edges) == 0 {
		return nil, nil, err
	}
	counts, newest := taskNoteCounts(edges)
	byID, err := r.notesByID(ctx, newestNoteIDs(conceptIDs, newest), op)
	if err != nil {
		return nil, nil, err
	}
	heads = make(map[int64]TaskNote, len(byID))
	for task, n := range newest {
		if note, ok := byID[n]; ok {
			heads[task] = note
		}
	}
	return counts, heads, nil
}

// taskNoteCounts counts the notes behind the edges read, task by task, and
// names the newest of each: a note's nid is its node's own id, so the
// greatest `$to` behind a task is its newest note.
func taskNoteCounts(edges []noteEdge) (counts map[int64]int, newest map[int64]int64) {
	counts = make(map[int64]int, len(edges))
	newest = make(map[int64]int64)
	for _, e := range edges {
		counts[e.from]++
		if n, ok := newest[e.from]; !ok || e.to > n {
			newest[e.from] = e.to
		}
	}
	return counts, newest
}

// newestNoteIDs is the notes to read, in the caller's order, each once.
func newestNoteIDs(conceptIDs []int64, newest map[int64]int64) []int64 {
	var wanted []int64
	seen := make(map[int64]bool, len(newest))
	for _, id := range conceptIDs {
		if _, ok := newest[id]; ok && !seen[id] {
			seen[id] = true
			wanted = append(wanted, newest[id])
		}
	}
	return wanted
}

// notesByID reads those notes' nodes by their ids — one request, bounded by
// the tasks it starts from — and holds them by id. A task with no note is
// absent from its answer.
func (r *Repo) notesByID(ctx context.Context, wanted []int64, op string) (map[int64]TaskNote, error) {
	q := helix.ReadQuery("task_note_heads")
	ids := q.ParamArray("ids", wanted, helix.ParamTypeI64())
	q.VarAs("notes", helix.G().N(helix.NodeParam(ids.Name)).ValueMap(noteProps...))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("notes"), &out); err != nil {
		return nil, opErr(op, err)
	}
	rows, err := Rows(out["notes"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	notes, err := notesOfRows(rows)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	byID := make(map[int64]TaskNote, len(notes))
	for _, n := range notes {
		byID[n.ID] = n
	}
	return byID, nil
}

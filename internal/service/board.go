package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The board of a bundle's tasks (journal 027, 4): one read, every column.
// A card is a task of the listing in the board's order (P3g: by rank, a tie
// in path order); no move is made here — a move is the transition an agent
// would make, through the service's own methods, under the same lease,
// version and audit row. The task journal is a default taken, not a
// decision: a note is a separate node behind the task (P3b).

// boardStatuses are the columns, in the order the board shows them.
var boardStatuses = []string{okf.TaskOpen, okf.TaskInProgress, okf.TaskDone, okf.TaskFailed, okf.TaskCancelled}

// TaskBoard is every column of a bundle's board in one answer.
type TaskBoard struct {
	Bundle  string        `json:"bundle"`
	Columns []BoardColumn `json:"columns"`
	// Total is every task of the bundle.
	Total int `json:"total"`
	// Next is the first ready card of the open column in its order: what
	// task_claim next takes. Empty when nothing is ready.
	Next string `json:"next"`
}

// BoardColumn is one status column: its count and its first cards.
type BoardColumn struct {
	Status string `json:"status"`
	// Count is every task in the column.
	Count int `json:"count"`
	// Cards are the first tasks in the column's order, at most the limit.
	Cards []BoardCard `json:"cards"`
	// More says the column has cards past its page: the rest is the
	// listing's, asked for by that status and its cursor.
	More bool `json:"more"`
}

// BoardCard is a task on the board: the listing's view, and beside it what
// the card shows of its dependencies — their titles — and of its journal —
// the newest note.
type BoardCard struct {
	TaskView
	// WaitsFor are the dependencies not done yet: what the card says it
	// waits for, by the tasks' names.
	WaitsFor []BoardDep `json:"waits_for"`
	// LastNote is the newest note of the journal, as it is stored — at most
	// MaxTaskNoteText characters; the count is Notes. Absent when the
	// journal is empty. A note is where a worker stopped: the card shows it
	// whole, and the journal's page has the rest.
	LastNote *store.TaskNote `json:"last_note,omitempty"`
}

// BoardDep is a dependency as the board names it.
type BoardDep struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// TaskBoard answers the board of a bundle's tasks: every column with its
// count and its first limit cards (0: the default page, at most the
// largest) in the board's order. One listing of the tasks, then the reads
// the listing makes for its rows — once, for the cards shown — and the
// newest note of each card's journal beside its count. A column's
// count is had by counting its tasks: no counter exists, and none is added
// (a counter is a conflict under parallel writers). A bundle the token may
// not read answers ErrNoBundle, like an unknown one.
func (s *Service) TaskBoard(ctx context.Context, tok *store.Token, slug string, limit int) (*TaskBoard, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultTaskPage
	}
	limit = min(limit, maxTaskPage)
	rows, err := s.repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{})
	if err != nil {
		return nil, wrap("board tasks", err)
	}
	cols := make([][]store.TypedConcept, len(boardStatuses))
	at := make(map[string]int, len(boardStatuses))
	titles := make(map[string]string, len(rows))
	for i, st := range boardStatuses {
		at[st] = i
	}
	for i := range rows {
		r := &rows[i]
		titles[r.Path] = r.Title
		if ci, ok := at[okf.TaskStatusOf(r.Status)]; ok {
			cols[ci] = append(cols[ci], *r) // a status outside the vocabulary is no column
		}
	}
	board := &TaskBoard{Bundle: b.Slug, Total: len(rows), Columns: make([]BoardColumn, len(boardStatuses))}
	var shown []store.TypedConcept
	for i := range cols {
		col := taskColumn(cols[i])
		board.Columns[i] = BoardColumn{Status: boardStatuses[i], Count: len(col), Cards: []BoardCard{}, More: len(col) > limit}
		shown = append(shown, col[:min(len(col), limit)]...)
	}
	views, last, err := s.taskViewsWith(ctx, b, shown, true)
	if err != nil {
		return nil, err
	}
	for i := range views {
		ci := at[views[i].Status]
		card := BoardCard{TaskView: views[i], WaitsFor: []BoardDep{}}
		for _, p := range views[i].BlockedBy {
			card.WaitsFor = append(card.WaitsFor, BoardDep{Path: p, Title: titles[p]})
		}
		if note, ok := last[shown[i].ID]; ok {
			card.LastNote = &note
		}
		board.Columns[ci].Cards = append(board.Columns[ci].Cards, card)
	}
	first := board.Columns[0].Cards
	for i := range first {
		if first[i].Ready {
			board.Next = first[i].Path
			break
		}
	}
	return board, nil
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
// complete, → failed is fail, → open is release; a closed task (done,
// failed, cancelled) → open is reopen, → in progress is a reopen and then a
// claim — two transitions, each its own version and audit row, so a claim
// refused after the reopen leaves the task open, and the answer says why;
// any open or in-progress task → cancelled is cancel. Every rule of the
// transition holds: only the holder completes, fails or releases, and a
// write under another token's lease is refused. The caller reads the card
// again on a refusal: a drag is a wish until the answer comes.
func (s *Service) MoveTask(ctx context.Context, tok *store.Token, slug string, in MoveInput) (*ConceptView, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, in.Path)
	if err != nil {
		return nil, err
	}
	if in.To == "" || !okf.IsTaskStatus(in.To) {
		return nil, fmt.Errorf("%w: unknown column %q", ErrInvalidTask, in.To)
	}
	from, to := okf.TaskStatusOf(c.Status), okf.TaskStatusOf(in.To)
	if from == to {
		return nil, fmt.Errorf("%w: %s is already %s", ErrInvalidTask, c.Path, to)
	}
	switch to {
	case okf.TaskCancelled:
		return s.CancelTask(ctx, tok, b.Slug, c.Path, "")
	case okf.TaskOpen:
		if from == okf.TaskInProgress {
			return s.ReleaseTask(ctx, tok, b.Slug, c.Path, "")
		}
		return s.ReopenTask(ctx, tok, b.Slug, c.Path, "")
	case okf.TaskInProgress:
		if from == okf.TaskOpen {
			return s.claimFor(ctx, tok, b.Slug, c.Path)
		}
		if _, err := s.ReopenTask(ctx, tok, b.Slug, c.Path, ""); err != nil {
			return nil, err
		}
		return s.claimFor(ctx, tok, b.Slug, c.Path)
	case okf.TaskDone:
		return s.CompleteTask(ctx, tok, b.Slug, c.Path, "")
	default: // failed
		return s.FailTask(ctx, tok, b.Slug, c.Path, "", in.Reason)
	}
}

// claimFor is the claim of a move to in progress: the view of the claimed
// task.
func (s *Service) claimFor(ctx context.Context, tok *store.Token, slug, path string) (*ConceptView, error) {
	got, err := s.ClaimTask(ctx, tok, slug, path, "")
	if err != nil {
		return nil, err
	}
	return got.ConceptView, nil
}

// TaskForm is the card's editor as it opens: the task's fields and the
// version they were read at — the save sends that version back.
type TaskForm struct {
	Path        string   `json:"path"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	DependsOn   []string `json:"depends_on"`
	// Body is the work as it is stored, the `## Outcome` a failure wrote
	// included: the form shows the whole body and saves what it shows.
	Body string `json:"body"`
	// Status is the task's status: the editor changes it never.
	Status  string `json:"status"`
	Version int    `json:"version"`
}

// TaskForm answers what the editor of a card shows: one read of the task
// and one of its dependencies. The body is content: the route is the admin
// API's, behind its scope.
func (s *Service) TaskForm(ctx context.Context, tok *store.Token, slug, conceptPath string) (*TaskForm, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	deps, err := s.repo.ListDependsOn(ctx, []int64{c.ID})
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

// TaskEdit is the card's editor on the board (journal 027, 4): what a person
// changes on a card. Each field given replaces the stored one and an absent
// field stays as it is; the path is not among them — a task's path is its id,
// and agents hold it by that.
type TaskEdit struct {
	Path string `json:"path"`
	// Title is required when given.
	Title *string `json:"title"`
	// Description, given empty, removes the description.
	Description *string `json:"description"`
	// DependsOn replaces the dependencies: concept ids of existing tasks.
	DependsOn *[]string `json:"depends_on"`
	// Body replaces the work. It may carry one `## Outcome` section — the
	// record of a failure — as the stored body does.
	Body *string `json:"body"`
	// ExpectedVersion, when given, is the version the editor read: another
	// write in between is a conflict, never an overwrite. Absent: no check.
	ExpectedVersion *int `json:"expected_version"`
}

// EditTask saves the card's editor. The four fields change and nothing else:
// the type, the status, the rank and every other key stay as written, and the
// write is the one every concept takes (PutConcept) — a new version, the
// chunks and the edges made again, and one audit row, `concept.edit`, with
// the names of the fields and never their text. Under journal 021's rule a
// claimed task is its holder's to write: the write is refused under another
// token's lease, and the answer names the holder. `concept.edit` is the kind
// every person's edit of a concept has in the change feed: a kind of its own
// would be a nineteenth there.
//
// The edit is made to the task as it stands when its write lands. Each round
// reads the task, sets the fields given on what it read and writes it
// conditional on that version: a write that met another is a conflict, never
// a file read earlier over a change that landed. Without that, the same
// token's claim between the read and the write let the write through — the
// lease rule names the holder — with the status the file still carried: the
// task back in `open`, the claim's lease on it. Without an expected version
// the conflict is the round's alone and the edit is read and made again
// (writeAttempts rounds, then the conflict is the answer); with one it is the
// caller's, as asked.
func (s *Service) EditTask(ctx context.Context, tok *store.Token, slug string, in TaskEdit) (*ConceptView, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	var v *ConceptView
	for range writeAttempts {
		if v, err = s.editRound(ctx, tok, b, in); !errors.Is(err, ErrVersionConflict) || in.ExpectedVersion != nil {
			return v, err
		}
		// An unchecked edit that met another: read again, edit again.
	}
	return v, err
}

// editRound is one round of the editor's save: the task as it stands with the
// fields given set on it, written under the version the round read — the
// caller's when it named one (orExpected), so the write never lands over a
// change that came between its read and itself.
func (s *Service) editRound(ctx context.Context, tok *store.Token, b *store.Bundle, in TaskEdit) (*ConceptView, error) {
	c, err := s.task(ctx, b, in.Path)
	if err != nil {
		return nil, err
	}
	var opts []WriteOption
	if in.ExpectedVersion != nil {
		opts = append(opts, ExpectVersion(*in.ExpectedVersion))
	}
	if in.Title != nil && strings.TrimSpace(*in.Title) == "" {
		return nil, fmt.Errorf("%w: a task needs a title", ErrInvalidTask)
	}
	var deps []string
	if in.DependsOn != nil {
		deps, err = normalizeDependencies(c.Path, *in.DependsOn)
		if err != nil {
			return nil, err
		}
		if err := s.dependenciesExist(ctx, b.ID, deps); err != nil {
			return nil, err
		}
	}
	content, fields, err := taskEdited(c, in, deps)
	if err != nil {
		return nil, err
	}
	changed := content != c.Content
	if changed {
		// capsa changed the body: a new generation (as on a section edit).
		if content, err = renewGenerated(content, "capsa/"+tok.Name); err != nil {
			return nil, err
		}
	}
	detail := map[string]any{"fields": fields}
	if in.DependsOn != nil {
		detail["depends_on"] = deps
	}
	v, _, err := s.PutConcept(ctx, tok, b.Slug, c.Path, content, append(orExpected(opts, c.Version), auditAs("concept.edit", detail), inBundle(b), justRead(c))...)
	if errors.Is(err, store.ErrLeaseHeld) {
		return nil, s.leaseTaken(ctx, c, tok)
	}
	if v != nil {
		v.Changed = changed
	}
	return v, err
}

// taskEdited is the task's file after the editor: the given fields in place,
// every other line as it was. The frontmatter is edited line by line, never
// re-marshalled, so the status and the rank of a task in progress survive an
// edit of its title. It answers the names of the fields that were given.
func taskEdited(c *store.Concept, in TaskEdit, deps []string) (content string, fields []string, err error) {
	fields = []string{}
	content = c.Content
	if in.Title != nil || in.Description != nil {
		kv := map[string]string{}
		if in.Title != nil {
			kv["title"] = yamlValue(strings.TrimSpace(*in.Title))
			fields = append(fields, "title")
		}
		if in.Description != nil {
			kv["description"] = yamlValue(strings.TrimSpace(*in.Description))
			fields = append(fields, "description")
		}
		if content, err = setFrontmatterKeys(content, kv); err != nil {
			return "", nil, err
		}
	}
	if in.DependsOn != nil {
		// The key's line and the items under it go — the encoder writes them
		// at the key's own column, as taskFile does — and the list is written
		// as the YAML encoder forms it, or not at all when nothing is left.
		if content, err = editFrontmatter(content, func(lines []string, nl string) []string {
			var block []string
			if len(deps) > 0 {
				raw, _ := yaml.Marshal(deps) //nolint:errchkjson // a list of strings
				block = append(block, okf.DependsOnKey+":"+nl)
				for item := range strings.SplitSeq(strings.TrimRight(string(raw), "\n"), "\n") {
					block = append(block, item+nl)
				}
			}
			// The list stands where the old one did; a task without the key
			// gets it right after `type:`, as a new task does.
			out := make([]string, 0, len(lines)+len(block))
			placed := false
			put := func() {
				if !placed && len(block) > 0 {
					out = append(out, block...)
					placed = true
				}
			}
			inBlock := false
			for _, line := range lines {
				if inBlock {
					if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "- ") {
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
		}); err != nil {
			return "", nil, err
		}
		fields = append(fields, okf.DependsOnKey)
	}
	if in.Body != nil {
		front, oldBody, ok := okf.SplitFrontmatter(content)
		if !ok {
			return "", nil, ErrInvalidConcept
		}
		body := strings.TrimSpace(*in.Body)
		if n := len(okf.SplitSections(body).FindAll(outcomeName)); n > 1 {
			return "", nil, fmt.Errorf("%w: the body has %d sections named %s", ErrInvalidTask, n, outcomeName)
		}
		content = front.String()
		if body != "" {
			content += bodyLineBreak(oldBody) + body + bodyLineBreak(oldBody)
		}
		fields = append(fields, "body")
	}
	return content, fields, nil
}

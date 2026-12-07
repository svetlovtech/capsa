package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	rows, err := s.repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{})
	if err != nil {
		return nil, wrap("board tasks", err)
	}
	return s.boardOf(ctx, b, rows, boardLimit(limit))
}

// boardLimit is how many cards a column shows: the default page for 0 or a
// negative number, and never more than the largest page.
func boardLimit(limit int) int {
	if limit <= 0 {
		return defaultTaskPage
	}
	return min(limit, maxTaskPage)
}

// boardOf is the board of a bundle's tasks: every column with its count and
// its first limit cards in the board's order. The rows are the bundle's
// tasks; the reads a card needs are made once, for the cards shown.
func (s *Service) boardOf(ctx context.Context, b *store.Bundle, rows []store.TypedConcept, limit int) (*TaskBoard, error) {
	cols := taskColumns(rows)
	board := &TaskBoard{Bundle: b.Slug, Total: len(rows), Columns: make([]BoardColumn, len(boardStatuses))}
	var shown []store.TypedConcept
	for i := range cols.cols {
		col := taskColumn(cols.cols[i])
		board.Columns[i] = BoardColumn{Status: boardStatuses[i], Count: len(col), Cards: []BoardCard{}, More: len(col) > limit}
		shown = append(shown, col[:min(len(col), limit)]...)
	}
	views, last, err := s.taskViewsWith(ctx, b, shown, true)
	if err != nil {
		return nil, err
	}
	boardCards(board, cols.titles, shown, views, last)
	board.Next = firstReady(board.Columns[0].Cards)
	return board, nil
}

// boardTasks is a bundle's tasks as the board arranges them: each column's
// tasks before the board's order is applied, and every task's title by its
// path — what a card says it waits for.
type boardTasks struct {
	cols   [][]store.TypedConcept
	titles map[string]string
}

// taskColumns is the listing's rows in their columns — by the status as the
// vocabulary names it, in boardStatuses' order — and each task's title by its
// path. A status outside the vocabulary is no column: its task is counted in
// the board's total and shown nowhere else.
func taskColumns(rows []store.TypedConcept) boardTasks {
	t := boardTasks{cols: make([][]store.TypedConcept, len(boardStatuses)), titles: make(map[string]string, len(rows))}
	for i := range rows {
		r := &rows[i]
		t.titles[r.Path] = r.Title
		if ci := boardColumnOf(okf.TaskStatusOf(r.Status)); ci >= 0 {
			t.cols[ci] = append(t.cols[ci], *r)
		}
	}
	return t
}

// boardColumnOf is the column a status is: its place among boardStatuses, or
// -1 when it is none of them.
func boardColumnOf(status string) int {
	return slices.Index(boardStatuses, status)
}

// boardCards puts each shown task's card in its column, in the order the
// columns listed it: the view the listing makes of the task, what it waits
// for — the dependencies not done yet, by their titles — and the newest note
// of its journal when it has one.
func boardCards(board *TaskBoard, titles map[string]string, shown []store.TypedConcept, views []TaskView, last map[int64]store.TaskNote) {
	for i := range views {
		ci := boardColumnOf(views[i].Status)
		card := BoardCard{TaskView: views[i], WaitsFor: []BoardDep{}}
		for _, p := range views[i].BlockedBy {
			card.WaitsFor = append(card.WaitsFor, BoardDep{Path: p, Title: titles[p]})
		}
		if note, ok := last[shown[i].ID]; ok {
			card.LastNote = &note
		}
		board.Columns[ci].Cards = append(board.Columns[ci].Cards, card)
	}
}

// firstReady is the first ready card of the open column in its order — what
// task_claim next takes — and "" when nothing is ready.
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
	from, to, err := moveColumns(c, in.To)
	if err != nil {
		return nil, err
	}
	return s.moveTo(ctx, tok, b.Slug, c.Path, from, to, in.Reason)
}

// moveColumns is a move's two ends: the column the task is in and the one the
// card goes to, as the vocabulary names them. The column named must be one of
// the board's, and another than the task's own.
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

// moveTo is the transition a move means, by the column the card goes to: the
// service's own method for each, under the same lease, version and audit row.
// Open and in progress ask where the card comes from; the others do not.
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

// reopenAndClaim is a move of a closed task to in progress: a reopen and then
// a claim — two transitions, each its own version and audit row. A claim
// refused after the reopen leaves the task open, and the answer says why.
func (s *Service) reopenAndClaim(ctx context.Context, tok *store.Token, slug, path string) (*ConceptView, error) {
	if _, err := s.ReopenTask(ctx, tok, slug, path, ""); err != nil {
		return nil, err
	}
	return s.claimFor(ctx, tok, slug, path)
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
	deps, err := s.checkTaskEdit(ctx, b, c.Path, in)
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
		return nil, s.leaseTaken(ctx, c, tok)
	}
	if v != nil {
		v.Changed = changed
	}
	return v, err
}

// checkTaskEdit refuses an edit the editor cannot save — a title given blank
// — and answers the dependencies it names: nil when the edit leaves them, and
// when it replaces them, the list normalized — concept ids, the task itself
// left out — and every one an existing task of the bundle.
func (s *Service) checkTaskEdit(ctx context.Context, b *store.Bundle, path string, in TaskEdit) ([]string, error) {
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
	if err := s.dependenciesExist(ctx, b.ID, deps); err != nil {
		return nil, err
	}
	return deps, nil
}

// taskEditDetail is what the audit row of the editor's save says: the names
// of the fields given — never their text — and the dependencies when the
// edit replaces them.
func taskEditDetail(in TaskEdit, deps, fields []string) map[string]any {
	detail := map[string]any{"fields": fields}
	if in.DependsOn != nil {
		detail["depends_on"] = deps
	}
	return detail
}

// taskEdited is the task's file after the editor: the given fields in place,
// every other line as it was. The frontmatter is edited line by line, never
// re-marshalled, so the status and the rank of a task in progress survive an
// edit of its title. It answers the names of the fields that were given.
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

// editTaskFields sets the title and the description the editor gave — each
// trimmed and written as a YAML value — in the frontmatter's own lines, and
// names the fields it set: title, then description.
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

// dependsOnLines replaces the dependencies in the frontmatter: the key's line
// and the items under it go, and the list is written as the YAML encoder
// forms it — at the key's own column, as taskFile does — or not at all when
// nothing is left.
func dependsOnLines(content string, deps []string) (string, error) {
	return editFrontmatter(content, func(lines []string, nl string) []string {
		return withDependsOn(lines, dependsOnBlock(deps, nl))
	})
}

// dependsOnBlock is the dependencies' block as the YAML encoder writes a list
// of strings: the key's line and an item on each line after it, each with the
// file's line break. Nothing when there are no dependencies.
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

// withDependsOn is the frontmatter's lines with the dependencies' block in
// place of the old one. The list stands where the old one did; a task without
// the key gets it right after `type:`, as a new task does. A block of nothing
// only removes.
func withDependsOn(lines, block []string) []string {
	out := make([]string, 0, len(lines)+len(block))
	placed := false
	// put writes the block once, at the first place met: where the old list
	// stood, or right after `type:`.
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

// isItem says a frontmatter line is an item of the list above it: indented,
// or a dash at the key's own column — where the encoder writes an item, as
// taskFile does.
func isItem(line string) bool {
	return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "- ")
}

// editTaskBody replaces the work: the frontmatter as it is, then the body
// given, trimmed, after the body's own line break. The body may carry one
// `## Outcome` section, as the stored body does; two are refused.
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

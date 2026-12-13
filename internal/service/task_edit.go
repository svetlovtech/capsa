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

// The editor of a task: the form as it opens and the save that writes it back. The save is a
// write like every concept's, and a claimed task is its holder's alone to write.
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

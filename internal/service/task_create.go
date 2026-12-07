package service

// A task's creation: its dependencies, and the file a new task is stored as

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// outcomeHeading is the body section a failure writes: its name as an
// editor addresses it, and with its hashes as it is appended.
const (
	outcomeName    = "Outcome"
	outcomeHeading = "## " + outcomeName
)

// TaskCreate stores a new task: type Task, status open, its dependencies in
// x-capsa-depends-on. The bundle is created on first use, like any write.
// opts are the write's: DerivedFrom cites the episodes the task comes from,
// as on any write.
func (s *Service) TaskCreate(ctx context.Context, tok *store.Token, slug string, in TaskInput, opts ...WriteOption) (*ConceptView, error) { //nolint:gocritic // a request value of 88 bytes; nil is not a state
	// The scope first: a refused task leaves no bundle and no version.
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	title, p, err := taskPath(&in)
	if err != nil {
		return nil, err
	}
	// The form of a dependency is checked before anything is resolved: a bad
	// value is a bad request whatever the bundle. Then an existing task is
	// needed, so an existing bundle: the check runs before the bundle would
	// be created, and a refused task leaves no empty bundle behind.
	deps, err := normalizeDependencies(p, in.DependsOn)
	if err != nil {
		return nil, err
	}
	b, err := s.bundleForNewTask(ctx, tok, slug, deps)
	if err != nil {
		return nil, err
	}
	if err := s.dependenciesExist(ctx, b.ID, deps); err != nil {
		return nil, err
	}
	if err := s.pathIsFree(ctx, b, p); err != nil {
		return nil, err
	}
	// The write's own audit row is the transition's: one row, in the write's
	// transaction (as for every task transition). The bundle is resolved
	// and the path was just read as free: the write is told both, and asks
	// neither again — its own condition (MustNotExist) still refuses a path
	// another request made meanwhile.
	v, _, err := s.PutConcept(ctx, tok, slug, p, taskFile(title, in.Description, deps, in.Body),
		append([]WriteOption{auditAs("task.create", map[string]any{"depends_on": deps}), inBundle(b), justRead(nil)}, opts...)...)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// taskPath is the title and the path a new task is stored as: the path asked
// for, or `tasks/` and a slug of the title. A task needs a title, and the
// path must be a concept's.
func taskPath(in *TaskInput) (title, p string, err error) {
	title = strings.TrimSpace(in.Title)
	if title == "" {
		return "", "", fmt.Errorf("%w: a task needs a title", ErrInvalidTask)
	}
	if p = strings.TrimSpace(in.Path); p == "" {
		p = tasksDir + "/" + titleSlug(title)
	}
	if err := ValidatePath(p); err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrInvalidTask, err)
	}
	return title, NormalizePath(p), nil
}

// bundleForNewTask is the bundle a new task goes into, and which the token
// may write: an existing one — a dependency needs one — and, when there is
// none and nothing is depended on, the one the write creates. A refused task
// leaves no empty bundle behind.
func (s *Service) bundleForNewTask(ctx context.Context, tok *store.Token, slug string, deps []string) (*store.Bundle, error) {
	b, err := s.bundle(ctx, slug)
	if errors.Is(err, ErrNoBundle) && len(deps) == 0 {
		b, err = s.bundleForWrite(ctx, tok, slug)
	}
	if err != nil {
		return nil, err
	}
	if err := allowed(tok, b); err != nil {
		return nil, err
	}
	return b, nil
}

// pathIsFree refuses the path of a concept that exists already (ErrExists);
// any other failure of the read is the read's.
func (s *Service) pathIsFree(ctx context.Context, b *store.Bundle, p string) error {
	_, err := s.repo.GetConceptOf(ctx, b, p)
	switch {
	case err == nil:
		return fmt.Errorf("%w: path %s", ErrExists, p)
	case !errors.Is(err, store.ErrNotFound):
		return wrap("create task", err)
	}
	return nil
}

// normalizeDependencies turns the dependency values into concept ids and
// refuses a value that is not one, or the task itself: a dependency nothing
// can ever satisfy would block the task forever. Repeats are dropped.
func normalizeDependencies(self string, deps []string) ([]string, error) {
	out := []string{}
	for _, d := range deps {
		id, ok := okf.NormalizeDependency(d)
		switch {
		case !ok:
			return nil, fmt.Errorf("%w: dependency %q is not a concept id", ErrInvalidTask, d)
		case id == self:
			return nil, fmt.Errorf("%w: dependency %s is the task itself", store.ErrNotFound, id)
		case slices.Contains(out, id):
			continue
		}
		out = append(out, id)
	}
	return out, nil
}

// dependenciesExist refuses a dependency that is not an existing task of the
// bundle.
func (s *Service) dependenciesExist(ctx context.Context, bundleID string, deps []string) error {
	for _, id := range deps {
		c, err := s.repo.GetConcept(ctx, bundleID, id)
		switch {
		case errors.Is(err, store.ErrNotFound), err == nil && c.Type != okf.TaskType:
			return fmt.Errorf("%w: dependency %s is not a task of the bundle", store.ErrNotFound, id)
		case err != nil:
			return wrap("check dependency", err)
		}
	}
	return nil
}

// titleSlug makes a path segment of a title: lower-case ASCII letters and
// digits, runs of anything else one hyphen. A title with none of them (in
// another script) falls back to a digest of itself: the same title always
// gives the same path.
func titleSlug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			if b.Len() >= 60 {
				break
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	if slug == "" {
		sum := sha256.Sum256([]byte(title))
		slug = "task-" + hex.EncodeToString(sum[:4])
	}
	return slug
}

// taskFile is the concept of a new task. Every value goes through the YAML
// encoder, so a title with a colon, a quote, a newline or the shape of a
// number cannot break the frontmatter.
func taskFile(title, description string, deps []string, body string) string {
	var b strings.Builder
	b.WriteString("---\ntype: " + okf.TaskType + "\n")
	writeYAML(&b, "title", title)
	if strings.TrimSpace(description) != "" {
		writeYAML(&b, "description", description)
	}
	b.WriteString("status: " + okf.TaskOpen + "\n")
	if len(deps) > 0 {
		raw, _ := yaml.Marshal(deps) //nolint:errchkjson // a list of strings
		fmt.Fprintf(&b, "%s:\n%s", okf.DependsOnKey, raw)
	}
	writeBody(&b, "---\n", body)
	return b.String()
}

// writeYAML writes `key: value` with the value as the YAML encoder forms it.
func writeYAML(b *strings.Builder, key, value string) {
	fmt.Fprintf(b, "%s: %s\n", key, yamlValue(value))
}

// yamlValue is a string as the YAML encoder writes it: quoted whenever a
// plain scalar would not read back as the same string — a colon, a quote, a
// newline, or the shape of a number, a boolean or a date.
func yamlValue(value string) string {
	raw, _ := yaml.Marshal(value) //nolint:errchkjson // a string always encodes
	return strings.TrimRight(string(raw), "\n")
}

// writeBody closes the frontmatter and writes the body after a blank line.
func writeBody(b *strings.Builder, closing, body string) {
	b.WriteString(closing)
	if body = strings.TrimSpace(body); body != "" {
		b.WriteString("\n" + body + "\n")
	}
}

// setOutcome returns the content with text under the `## Outcome` section of
// its body: the section is replaced when the body has one — with everything
// under it — else it is appended at the end. Sections are what the chunker
// says they are (okf.SplitSections), so a heading inside a fenced block is
// text, and the file keeps its own line endings. A body with two Outcome
// headings is refused: writing the reason under the first would be a guess.
func setOutcome(content, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return content, nil
	}
	front, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	o := okf.SplitSections(body)
	nl := bodyLineBreak(body)
	text = sectionText(text, nl)
	matches := o.FindAll(outcomeName)
	switch len(matches) {
	case 1:
		return front.String() + spliceSection(body, o, matches[0], o.SubtreeEnd(matches[0]), text, nl), nil
	case 0:
		out, err := appendSection(body, o, outcomeHeading, text, nl)
		return front.String() + out, err
	default:
		return "", fmt.Errorf("%w: the body has %d sections named Outcome", ErrInvalidTask, len(matches))
	}
}

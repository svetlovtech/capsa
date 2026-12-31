package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// TaskCreate stores a new task: type Task, status open, its dependencies in
// x-capsa-depends-on. The bundle is created on first use, like any write.
func (s *Service) TaskCreate(ctx context.Context, tok *store.Token, slug string, in TaskInput, opts ...WriteOption) (*ConceptView, error) { //nolint:gocritic // a request value of 88 bytes; nil is not a state
	// The scope first: a refused task leaves no bundle and no version.
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	title, p, err := taskPath(&in)
	if err != nil {
		return nil, err
	}
	// The form of a dependency is checked before anything is resolved, so the
	// check runs before the bundle would be created: a refused task leaves no
	// empty bundle behind.
	deps, err := normalizeDependencies(p, in.DependsOn)
	if err != nil {
		return nil, err
	}
	// The addressee too is judged before anything is written: a task addressed to an account the installation
	// has not would be the dead note the addressee exists to end.
	assign, account, err := s.taskAssignee(ctx, in.Assign)
	if err != nil {
		return nil, err
	}
	b, err := s.bundleForNewTask(ctx, tok, slug, deps)
	if err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	if err := s.dependenciesExist(ctx, repo, b.ID, deps); err != nil {
		return nil, err
	}
	if err := s.pathIsFree(ctx, repo, b, p); err != nil {
		return nil, err
	}
	// The caller's right on the bundle is judged; the addressee's grant on it is the last check before the write.
	if err := addresseeGranted(account, b); err != nil {
		return nil, err
	}
	// The bundle is resolved and the path was just read as free: the write is
	// told both, and asks neither again. Its own condition (MustNotExist)
	// refuses a path another request made meanwhile, and that refusal is the
	// write's answer: the write is not read again over it.
	v, _, err := s.PutConcept(ctx, tok, slug, p, taskFile(title, in.Description, deps, in.Body, assign),
		append([]WriteOption{auditAs(store.ActionTaskCreate, taskCreateDetail(deps, assign)), inBundle(b), justRead(nil)}, opts...)...)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// taskCreateDetail is what the audit row of a task's creation carries: the dependencies and, when the task has one,
// the addressee — a login, an identifier — and never the title or the body.
func taskCreateDetail(deps []string, assign string) map[string]any {
	detail := map[string]any{"depends_on": deps}
	if assign != "" {
		detail["assign"] = assign
	}
	return detail
}

// taskAssignee is the addressee of a new task and of an assign: a login, as the accounts of the installation are
// named, and an account the installation has. Empty is no addressee, and no account. Another form, or an account
// nobody has, is ErrInvalidTask naming the login; a failure of the read is the read's. The account is answered
// with its login, that its grant on the task's bundle is judged once the bundle is in hand (addresseeGranted).
func (s *Service) taskAssignee(ctx context.Context, assign string) (string, *store.User, error) {
	login := normalizeLogin(assign)
	if login == "" {
		return "", nil, nil
	}
	if !ValidLogin(login) {
		return "", nil, fmt.Errorf("%w: the addressee is not a login: %d bytes", ErrInvalidTask, len(login))
	}
	u, err := s.console.userByLogin(ctx, login)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "", nil, fmt.Errorf("%w: the installation has no account %s", ErrInvalidTask, login)
	case err != nil:
		return "", nil, wrap("task addressee", err)
	}
	return login, u, nil
}

// addresseeGranted judges, the bundle in hand, that the addressee is given the task's bundle: an account is shown
// the bases its grants give, so a task addressed to an account that holds none on the bundle would never stand in
// its listing. A grant at any level admits — read, write or owner — and an administrator's role on every base: it
// is not made a member, it has every base. nil is no addressee: the clearing of one asks no grant. A bundle the
// write would create has given nobody a grant: an administrator alone is named there.
func addresseeGranted(u *store.User, b *store.Bundle) error {
	if u == nil || u.Role == store.RoleAdmin || slices.ContainsFunc(u.Bundles, func(g store.Grant) bool { return g.ID == b.ID }) {
		return nil
	}
	return fmt.Errorf("%w: the account %s holds no grant on the bundle %s", ErrInvalidTask, u.Login, b.Slug)
}

// addressee is a task's addressee as the store keeps it, and whether the file carries the key in a form that is not one
// login as the accounts are named — the linter's malformed (okf.TaskAssignMalformed judges the file's value as written):
// the write refuses it, ErrBadTaskAssign.
func addressee(c *okf.Concept) (login string, bad bool) {
	return normalizeLogin(c.TaskAssign()), c.TaskAssignMalformed()
}

// taskPath is the title and the path a new task is stored as: the path asked for, or `tasks/`
// and a slug of the title.
func taskPath(in *TaskInput) (title, p string, err error) {
	title = strings.TrimSpace(in.Title)
	if title == "" {
		return "", "", fmt.Errorf("%w: a task needs a title", ErrInvalidTask)
	}
	if p = strings.TrimSpace(in.Path); p == "" {
		p = tasksDir + "/" + titleSlug(title)
	}
	if err := validatePath(p); err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrInvalidTask, err)
	}
	return title, NormalizePath(p), nil
}

// bundleForNewTask is the bundle a new task goes into, and which the token may write: an
// existing one — a dependency needs one — and, when there is none and nothing is depended on, the one
// the write creates.
func (s *Service) bundleForNewTask(ctx context.Context, tok *store.Token, slug string, deps []string) (*store.Bundle, error) {
	b, err := s.bundle(ctx, slug)
	if errors.Is(err, ErrNoBundle) && len(deps) == 0 {
		b, err = s.bundleForWrite(ctx, tok, slug)
	}
	if err != nil {
		return nil, err
	}
	return b, bundlePolicy(tok, b)
}

// pathIsFree refuses the path of a concept that stands already, live or in the trash (ErrExists), and names the
// ways past it: the task there is task_update's to take and change, a path in the trash memory_restore's to bring
// back first, a new path the other way. A creation is refused on a path in the trash as on a live one: the row
// stands, and only a write's read or a listing of the trash sees it. Any other failure of the read is the read's.
func (s *Service) pathIsFree(ctx context.Context, repo store.Concepts, b *store.Bundle, p string) error {
	stored, err := repo.StoredConceptOf(ctx, b, p)
	switch {
	case err == nil && stored.Trashed:
		return fmt.Errorf("%w: path %s stands in the trash — memory_restore it, or another path", ErrExists, p)
	case err == nil:
		return fmt.Errorf("%w: path %s — task_update it after task_claim, or another path", ErrExists, p)
	case !errors.Is(err, store.ErrNotFound):
		return wrap("create task", err)
	}
	return nil
}

// normalizeDependencies turns the dependency values into concept ids and refuses a value that
// is not one, or the task itself: a dependency nothing can ever satisfy would block the task forever.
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

// dependenciesExist refuses a dependency that is not an existing task of the bundle.
func (s *Service) dependenciesExist(ctx context.Context, repo store.Concepts, bundleID string, deps []string) error {
	for _, id := range deps {
		c, err := repo.GetConcept(ctx, bundleID, id)
		switch {
		case errors.Is(err, store.ErrNotFound), err == nil && c.Type != okf.TaskType:
			return fmt.Errorf("%w: dependency %s is not a task of the bundle", store.ErrNotFound, id)
		case err != nil:
			return wrap("check dependency", err)
		}
	}
	return nil
}

// titleSlug makes a path segment of a title: lower-case ASCII letters and digits, runs of
// anything else one hyphen. A title with none of them falls back to a digest of itself: the same
// title always gives the same path.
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

// taskFile is the concept of a new task. Every value goes through the YAML encoder, so a title
// with a colon, a quote, a newline or the shape of a number cannot break the frontmatter. An addressee,
// when there is one, is written under okf.AssignKey: the file names it, as it names the dependencies.
func taskFile(title, description string, deps []string, body, assign string) string {
	var b strings.Builder
	b.WriteString("---\ntype: " + okf.TaskType + "\n")
	writeYAML(&b, "title", title)
	if strings.TrimSpace(description) != "" {
		writeYAML(&b, "description", description)
	}
	b.WriteString("status: " + okf.TaskOpen + "\n")
	if assign != "" {
		writeYAML(&b, okf.AssignKey, assign)
	}
	if len(deps) > 0 {
		b.WriteString(strings.Join(dependsOnBlock(deps, "\n"), ""))
	}
	writeBody(&b, "---\n", body)
	return b.String()
}

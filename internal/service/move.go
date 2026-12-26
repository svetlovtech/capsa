package service

// A document is renamed: the concept is written at its new path, every document that named the old path is written to name
// the new one, and the old path goes to the trash. No transaction spans the three: each write is a request of its own with
// its own version and audit row, and the move's own row says where a run that stopped got to.

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ErrInvalidMove marks a move that cannot be made as it was asked: a path named twice, the target standing in the trash, or
// a document that names the concept by a field a move does not rewrite.
var ErrInvalidMove = errors.New("capsa: invalid move")

// moveKinds are the edges a move rewrites in the files that reach the concept: a link, a succession and a dependency. A
// manifest may map a frontmatter field to a kind of its own, and a resource or a source names a file outside the OKF: an
// edge of another kind that reaches the concept refuses the move before anything is written — the move cannot make it true.
var moveKinds = []string{okf.EdgeLink, okf.EdgeSupersededBy, okf.EdgeDependsOn}

// MoveResult is the answer of a move.
type MoveResult struct {
	Bundle string `json:"bundle"`
	From   string `json:"from"`
	To     string `json:"to"`
	// Version is the new path's version: its first, or the one a move taken up met standing.
	Version int `json:"version"`
	// Relinked is how many documents were written in this call to name the new path.
	Relinked int `json:"relinked"`
	// Content is the moved file as it stands at the new path — for a door to lint, never an answer's field.
	Content string `json:"-"`
}

// relink is one document to write so that it names the new path: the version the move read, and its file rewritten.
type relink struct {
	path    string
	version int
	content string
}

// MoveConcept renames a concept from one path to another in its bundle. The concept is written at the new path with its
// frontmatter and its body as they are, its own relative links and superseded_by made true from the new directory; every
// other document whose link, superseded_by or x-capsa-depends-on named the old path is written to name the new one — each
// its own version (read, then written: a conflict on one is reported, not forced) and its own audit row; the old path goes
// to the trash last, restorable as a delete is. The writes are a sequence: a run that stops after it changed something
// writes its row (concept.move) with complete false, and the same call again takes the move up where it stopped — the new
// path standing with the content the move writes is the move's own, never a target that stands. The refusals write nothing:
// a path that is not a concept's, the old path not there, a Task (its path is the task tools' to write), the target standing
// with another content, a version conflict, a token without write, a bundle the token may not touch or that is read-only.
// expected_version is the old path's, checked as on every write; a document under a badge that changes gets a new
// generation as every write does. No model is called.
func (s *Service) MoveConcept(ctx context.Context, tok *store.Token, slug, from, to string, opts ...WriteOption) (*MoveResult, error) {
	o := writeOpts(opts)
	if o.versionChecked && o.expectedVersion < 1 {
		return nil, fmt.Errorf("%w: %d; a move needs a stored version, 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	for _, p := range []string{from, to} {
		if err := ValidatePath(p); err != nil {
			return nil, err
		}
	}
	old, next := NormalizePath(from), NormalizePath(to)
	if old == next {
		return nil, fmt.Errorf("%w: %s is named twice", ErrInvalidMove, old)
	}
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	// A move creates no bundle: an unknown slug stays unknown.
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := bundlePolicy(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	// The old path: live, not a task, at the version the caller read.
	cur, err := repo.GetConcept(ctx, b.ID, old)
	if err != nil {
		return nil, fmt.Errorf("move %s: %w", old, err)
	}
	if cur.Type == okf.TaskType {
		return nil, fmt.Errorf("%w: %s is a task; its path is the task tools' to write", ErrInvalidMove, old)
	}
	if o.versionChecked && cur.Version != o.expectedVersion {
		return nil, &store.VersionConflictError{Path: old, Stored: cur.Version, Expected: o.expectedVersion}
	}
	moved := cur.Content
	if path.Dir(old) != path.Dir(next) {
		moved, _ = okf.RewriteTargets(cur.Content, path.Dir(old), rebased(old, next))
	}
	// The target: free, or the move's own (a run that stopped — the move is taken up), never another content.
	standing, err := repo.StoredConceptOf(ctx, b, next)
	switch {
	case err == nil && standing.Trashed:
		return nil, fmt.Errorf("%w: the target %s stands in the trash", ErrInvalidMove, next)
	case err == nil && standing.Content != moved:
		return nil, &store.VersionConflictError{Path: next, Stored: standing.Version, MustNotExist: true}
	case err == nil, errors.Is(err, store.ErrNotFound):
	default:
		return nil, fmt.Errorf("move %s: %w", old, err)
	}
	plan, err := s.relinksOf(ctx, repo, cur, old, next, "move", ErrInvalidMove)
	if err != nil {
		return nil, err
	}

	res := &MoveResult{Bundle: b.Slug, From: old, To: next, Content: moved}
	changed := false
	if standing == nil {
		v, _, err := s.PutConcept(ctx, tok, slug, next, moved, MustNotExist(), auditAs(store.ActionConceptMove, moveDetail(old, next)))
		if err != nil {
			return nil, fmt.Errorf("move %s: %w", old, err) // nothing was written: no row of the move
		}
		res.Version, changed = v.Version, true
	} else {
		res.Version = standing.Version
	}
	var failure error
	for _, r := range plan {
		if _, _, err := s.PutConcept(ctx, tok, slug, r.path, r.content, ExpectVersion(r.version), auditAs(store.ActionConceptMove, moveDetail(old, next))); err != nil {
			failure = fmt.Errorf("relink %s: %w", r.path, err)
			break
		}
		res.Relinked, changed = res.Relinked+1, true
	}
	// The old path goes to the trash last: while a document still names it, it answers.
	if failure == nil {
		changed = true
		if err := s.TrashConcept(ctx, tok, slug, old, ExpectVersion(cur.Version), auditAs(store.ActionConceptDelete, map[string]any{"moved_to": next})); err != nil {
			failure = fmt.Errorf("trash %s: %w", old, err)
		}
	}
	if changed {
		// The move's own row: what was done, and whether all of it was. Identifiers and counts alone.
		s.auditNote(ctx, repo, tok.ID, tok.Name, store.ActionConceptMove, b.ID, next, map[string]any{
			"from": old, "to": next, "relinked": res.Relinked, "complete": failure == nil})
	}
	if failure != nil {
		return nil, failure
	}
	return res, nil
}

// moveDetail is what every write of a move carries beside the row's own: the two paths, as the summary row names them.
func moveDetail(from, to string) map[string]any {
	return map[string]any{"from": from, "to": to}
}

// relinksOf reads the live documents whose edges reach the concept and plans the write of each: its file with every target
// that named the old path rewritten to name the new one. A document is planned once, whatever kinds reach the concept; one
// that names it by a kind the rewrite does not cover refuses the call, before anything is written — in the words of the
// call, a move's or a merge's: verb names it and invalid is its refusal.
func (s *Service) relinksOf(ctx context.Context, repo store.Links, cur *store.Concept, old, next, verb string, invalid error) ([]relink, error) {
	inbound, err := repo.LinkersTo(ctx, cur.ID)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", verb, old, err)
	}
	var plan []relink
	planned := map[int64]bool{}
	for _, e := range inbound {
		if !slices.Contains(moveKinds, e.Kind) {
			return nil, fmt.Errorf("%w: %s names %s by a %s, which a %s does not rewrite; change its file", invalid, e.Path, old, e.Kind, verb)
		}
		if planned[e.ID] || e.ID == cur.ID {
			continue
		}
		planned[e.ID] = true
		content, n := okf.RewriteTargets(e.Content, path.Dir(e.Path), renamed(old, next))
		if c, k := okf.RewriteDependency(content, old, next); k > 0 {
			content, n = c, n+k
		}
		if n > 0 {
			plan = append(plan, relink{path: e.Path, version: e.Version, content: content})
		}
	}
	return plan, nil
}

// rebased is the moved file's own rule: a relative target that resolves inside the bundle is written again from the directory
// the file moves to, naming the same file; a link to itself names the file's new place. A root-absolute target and an
// external one stay.
func rebased(old, to string) okf.TargetFunc {
	return func(asWritten, resolved string, inBundle bool) string {
		if !inBundle || strings.HasPrefix(asWritten, "/") {
			return asWritten
		}
		target, suffix := resolved, ""
		if strings.HasSuffix(resolved, ".md") {
			suffix = ".md"
		}
		if strings.TrimSuffix(resolved, ".md") == old {
			target = to + suffix
		}
		rel := relativePath(path.Dir(to), target)
		if strings.HasPrefix(asWritten, "./") && !strings.HasPrefix(rel, ".") {
			rel = "./" + rel
		}
		return okf.EncodeTarget(rel)
	}
}

// renamed is a linker's rule: a target that named the old path names the new one, written the way the old one was — from
// the root when it began with a slash, else from the linking file's own directory — and a target that named another file stays.
func renamed(old, to string) okf.TargetFunc {
	return func(asWritten, resolved string, inBundle bool) string {
		if !inBundle || strings.TrimSuffix(resolved, ".md") != old {
			return asWritten
		}
		return okf.EncodeTarget(retarget(asWritten, resolved, to))
	}
}

// retarget names the new path the way the old target named the old one: root-absolute or relative to the linking file's
// directory, with ".md" when the old target had it.
func retarget(asWritten, resolved, to string) string {
	suffix := ""
	if strings.HasSuffix(asWritten, ".md") {
		suffix = ".md"
	}
	if strings.HasPrefix(asWritten, "/") {
		return "/" + to + suffix
	}
	dir, _ := path.Split(asWritten)
	return dir + relativePath(path.Dir(resolved), to) + suffix
}

// relativePath is target as written from baseDir — both clean slash-separated bundle paths, baseDir "." for the root — the
// way down through ".." and up to the target.
func relativePath(baseDir, target string) string {
	base := []string{}
	if baseDir != "." {
		base = strings.Split(baseDir, "/")
	}
	parts := strings.Split(target, "/")
	k := 0
	for k < len(base) && k < len(parts) && base[k] == parts[k] {
		k++
	}
	out := strings.Repeat("../", len(base)-k) + strings.Join(parts[k:], "/")
	if out == "" {
		return "."
	}
	return out
}

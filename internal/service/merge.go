package service

// Two documents are joined: the kept one takes the dropped one's blocks, every document that named the dropped path
// names the kept one, and the dropped one is deprecated pointing at the kept. No transaction spans the writes: each is
// a request of its own with its own version and audit row, and the merge's own row says where a run that stopped got to.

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

// ErrInvalidMerge marks a merge that cannot be made as it was asked: a path named twice, a Task as either side, or a
// document that names the dropped concept by a field a merge does not rewrite.
var ErrInvalidMerge = errors.New("capsa: invalid merge")

// mergeStandingShown is how many standing heading paths the answer names.
const mergeStandingShown = 50

// MergeResult is the answer of a merge.
type MergeResult struct {
	Bundle string `json:"bundle"`
	Keep   string `json:"keep"`
	Drop   string `json:"drop"`
	// Version is the kept path's version after the merge.
	Version int `json:"version"`
	// Sections is how many blocks the kept document took — the dropped one's preamble among them when there is one;
	// a block a stopped run had already given it is counted once.
	Sections int `json:"sections"`
	// Standing is the heading paths the kept document already had, in the dropped one's order: their text stands.
	Standing []string `json:"standing"`
	// Relinked is how many other documents were written in this call to name the kept path.
	Relinked int `json:"relinked"`
	// Content is the kept file as it stands — for a door to lint, never an answer's field.
	Content string `json:"-"`
}

// block is one top-level block of a document's body: its heading path — "" for the text before the first heading —
// and its bytes, the heading, its text and its subsections as the file holds them.
type block struct {
	heading string
	text    string
}

// MergeConcept joins two documents of a bundle: keep takes every top-level block of drop whose heading path it does not
// hold — appended at the end of its body byte for byte, the dropped preamble first, a relative target inside a block
// written again from the kept document's directory — and its frontmatter stays its own; every other document whose link,
// superseded_by or x-capsa-depends-on named the dropped path is written to name the kept one — each its own version
// (read, then written: a conflict on one is reported, not forced) and its own audit row; the dropped path is deprecated
// last, superseded_by the kept one, its body as it is. The writes are a sequence: a run that stops after it changed
// something writes its row (concept.merge) with complete false, and the same call again takes the merge up — a block
// the kept document holds is never appended twice. The refusals write nothing: a path that is not a concept's, either
// path not there, a Task as either side (its body is the task tools' to write), the version conflict on the kept path, a
// token without write, a bundle the token may not touch or that is read-only. expected_version is the kept path's,
// checked as on every write; a document under a badge that changes gets a new generation as every write does. No model
// is called.
func (s *Service) MergeConcept(ctx context.Context, tok *store.Token, slug, keep, drop string, opts ...WriteOption) (*MergeResult, error) {
	o := writeOpts(opts)
	if o.versionChecked && o.expectedVersion < 1 {
		return nil, fmt.Errorf("%w: %d; a merge needs a stored version, 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	for _, p := range []string{keep, drop} {
		if err := ValidatePath(p); err != nil {
			return nil, err
		}
	}
	kept, dropped := NormalizePath(keep), NormalizePath(drop)
	if kept == dropped {
		return nil, fmt.Errorf("%w: %s is named twice", ErrInvalidMerge, kept)
	}
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	// A merge creates no bundle: an unknown slug stays unknown.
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
	cur, err := repo.GetConcept(ctx, b.ID, kept)
	if err != nil {
		return nil, fmt.Errorf("merge %s: %w", kept, err)
	}
	if cur.Type == okf.TaskType {
		return nil, fmt.Errorf("%w: %s is a task; its body is the task tools' to write", ErrInvalidMerge, kept)
	}
	if o.versionChecked && cur.Version != o.expectedVersion {
		return nil, &store.VersionConflictError{Path: kept, Stored: cur.Version, Expected: o.expectedVersion}
	}
	other, err := repo.GetConcept(ctx, b.ID, dropped)
	if err != nil {
		return nil, fmt.Errorf("merge %s into %s: %w", dropped, kept, err)
	}
	if other.Type == okf.TaskType {
		return nil, fmt.Errorf("%w: %s is a task; its body is the task tools' to write", ErrInvalidMerge, dropped)
	}
	plan, err := s.relinksOf(ctx, repo, other, dropped, kept, "merge", ErrInvalidMerge)
	if err != nil {
		return nil, err
	}
	// The kept document's own links to the dropped one are rewritten with its body: it is not a linker's write.
	plan = slices.DeleteFunc(plan, func(r relink) bool { return r.path == kept })

	content, taken, standing := joined(cur.Content, other.Content, kept, dropped)
	res := &MergeResult{Bundle: b.Slug, Keep: kept, Drop: dropped, Sections: taken, Standing: standing, Content: content}
	if len(res.Standing) > mergeStandingShown {
		res.Standing = res.Standing[:mergeStandingShown]
	}
	v, _, err := s.PutConcept(ctx, tok, slug, kept, content, append(orExpected(opts, cur.Version), auditAs(store.ActionConceptMerge, mergeDetail(kept, dropped, taken)))...)
	if err != nil {
		return nil, fmt.Errorf("merge %s: %w", kept, err) // nothing was written: no row of the merge
	}
	res.Version = v.Version
	var failure error
	for _, r := range plan {
		if _, _, err := s.PutConcept(ctx, tok, slug, r.path, r.content, ExpectVersion(r.version), auditAs(store.ActionConceptMove, moveDetail(dropped, kept))); err != nil {
			failure = fmt.Errorf("relink %s: %w", r.path, err)
			break
		}
		res.Relinked++
	}
	// The dropped path is deprecated last: while a document still names it, it answers.
	if failure == nil {
		if _, err := s.DeprecateConcept(ctx, tok, slug, dropped, kept, ExpectVersion(other.Version)); err != nil {
			failure = fmt.Errorf("deprecate %s: %w", dropped, err)
		}
	}
	// The merge's own row: what was done, and whether all of it was. Identifiers and counts alone.
	s.auditNote(ctx, repo, tok.ID, tok.Name, store.ActionConceptMerge, b.ID, kept, map[string]any{
		"keep": kept, "drop": dropped, "sections": res.Sections, "relinked": res.Relinked, "complete": failure == nil})
	if failure != nil {
		return nil, failure
	}
	return res, nil
}

// mergeDetail is what the kept document's write carries beside the row's own: the two paths and how many blocks
// were taken.
func mergeDetail(keep, drop string, sections int) map[string]any {
	return map[string]any{"keep": keep, "drop": drop, "sections": sections}
}

// joined is the kept file with the dropped one's blocks appended and the kept document's own targets to the dropped
// path naming the kept one; the frontmatter is the kept document's as it wrote it. A block whose heading path the kept
// document holds is not taken: its text stands — unless it holds the block as this merge writes it, which is a run that
// stopped after the kept document was written; the block is then counted as taken, once, and never appended again. The
// second answer is how many blocks were taken; the third, the heading paths that stood.
func joined(keep, drop, keepPath, dropPath string) (content string, taken int, standing []string) {
	_, keepBody, ok := okf.SplitFrontmatter(keep)
	if !ok {
		return keep, 0, nil
	}
	_, dropBody, ok := okf.SplitFrontmatter(drop)
	if !ok {
		return keep, 0, nil
	}
	nl := bodyLineBreak(keepBody)
	// The kept document's links to the dropped one name the kept one, as every linker's will; its frontmatter is its own.
	rewritten, _ := okf.RewriteTargets(keep, path.Dir(keepPath), renamed(dropPath, keepPath))
	_, body, _ := okf.SplitFrontmatter(rewritten)
	head := rewritten[:len(rewritten)-len(body)]
	held := map[string]bool{}
	o := okf.SplitSections(body)
	for i := range o.Len() {
		if sec := o.At(i); sec.Level > 0 {
			held[strings.ToLower(headingPath(sec.Breadcrumb))] = true
		}
	}
	var out []string
	for _, bl := range blocksOf(dropBody) {
		text, _ := okf.RewriteLinks(bl.text, path.Dir(dropPath), rebased(dropPath, keepPath))
		text = strings.TrimRight(text, " \t\r\n")
		if bl.heading != "" && held[strings.ToLower(bl.heading)] {
			// Standing: the kept document has the heading path. Its own text stands — or the block is the merge's own.
			if !strings.Contains(body, text) {
				standing = append(standing, bl.heading)
			} else {
				taken++
			}
			continue
		}
		if text == "" {
			continue // a preamble of blank lines
		}
		if strings.Contains(body, text) && bl.heading == "" {
			taken++ // the preamble a stopped run gave it already
			continue
		}
		out = append(out, text)
		taken++
	}
	if len(out) == 0 {
		return head + body, taken, standing
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(body, " \t\r\n"))
	for _, text := range out {
		if b.Len() > 0 {
			b.WriteString(nl)
		}
		b.WriteString(nl)
		b.WriteString(text)
	}
	b.WriteString(nl)
	return head + b.String(), taken, standing
}

// blocksOf cuts a body into its top-level blocks by okf.SplitSections, the one definition of a section: the text
// before the first heading — a block of no heading path — and every heading no other heading stands above, with
// everything under it.
func blocksOf(body string) []block {
	o := okf.SplitSections(body)
	out := make([]block, 0, o.Len())
	for i := range o.Len() {
		sec := o.At(i)
		switch {
		case sec.Level == 0:
			out = append(out, block{text: body[:o.End(i)]})
		case len(sec.Breadcrumb) == 1:
			out = append(out, block{heading: headingPath(sec.Breadcrumb), text: body[sec.Start:o.SubtreeEnd(i)]})
		}
	}
	return out
}

// headingPath is a heading path as a caller names a section: "Parent > Child".
func headingPath(breadcrumb []string) string {
	return strings.Join(breadcrumb, " > ")
}

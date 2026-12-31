package service

// The mechanical reasons of a review applied: a link to a deprecated concept that names its replacement points at it,
// and a dangling link leaves the text — its text stands, its target goes. A dry run answers the edits; an apply writes
// each concept through the one write path — its own version, its own row — and a concept refused writes nothing of itself.

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// FixPageMax is the most concepts one call plans or writes; the rest are a next call's.
const FixPageMax = 50

// The words a refused or a left-out concept is named by: a Task's body is its holder's to write, and a document a person
// verified is not changed by a machine — a text that changes under a badge reads as unverified until a person confirms it.
const (
	FixSkipTask     = "task"
	FixSkipVerified = "verified"
)

// FixEdit is one substitution the fix makes in a concept's file: the link as it is written — whole, its brackets — and
// what it becomes; an empty replacement removes it.
type FixEdit struct {
	Find        string `json:"find"`
	ReplaceWith string `json:"replace_with"`
}

// FixRow is one concept the fix touches: its path, the version the plan read — the one the apply expects — and the
// edits. Written says the apply wrote it, and Version is then the one after the write; Refusal names a write the door
// refused, by its rule alone.
type FixRow struct {
	Path    string    `json:"path"`
	Version int       `json:"version"`
	Edits   []FixEdit `json:"edits"`
	Written bool      `json:"written,omitempty"`
	Refusal string    `json:"refusal,omitempty"`
}

// FixSkip is a candidate the fix leaves out, and the word that says why.
type FixSkip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// FixReport is the answer of a dry run or of an apply: the bundle, the reason, the candidates the reason has, and the
// page — at most limit concepts, in the review's order. A refused write names its concept and the class of its refusal,
// never a text.
type FixReport struct {
	Bundle  string    `json:"bundle"`
	Review  string    `json:"review"`
	Applied bool      `json:"applied"`
	Total   int       `json:"total"`
	Rows    []FixRow  `json:"rows"`
	Skipped []FixSkip `json:"skipped,omitempty"`
	More    bool      `json:"more,omitempty"`
}

// fixable says whether a mechanical fix stands behind the reason.
func fixable(review string) bool {
	return review == string(ReviewLinksToDeprecated) || review == string(ReviewDanglingLink)
}

// FixReview applies the mechanical fix of one reason of a bundle's review — links_to_deprecated or dangling_link. A dry run (apply
// false) writes nothing and answers the edits; an apply writes every concept of the page through PutConcept — the
// expected version of the plan's read, its own audit row — and a write refused there, a stale version among them,
// refuses that concept alone: the others are written and the row names the refusal. A Task and a concept under a
// verified badge are left out and named. The scope is asked before anything is written; a bundle the token may not
// read answers ErrNoBundle, like an unknown one. At most limit concepts, 1 to FixPageMax. No model is called.
func (s *Service) FixReview(ctx context.Context, tok *store.Token, slug, review string, apply bool, limit int) (*FixReport, error) {
	plan, err := s.fixPlanOf(ctx, tok, slug, review, limit)
	if err != nil {
		return nil, err
	}
	if !apply {
		return plan.report(false), nil
	}
	return s.fixApply(ctx, tok, plan)
}

// fixWrite is one concept the plan would write: its path, the version its content was read at, the content as the
// fix leaves it and the edits that made it — identifiers and the link texts alone.
type fixWrite struct {
	path    string
	version int
	content string
	edits   []FixEdit
}

// fixPlan is a review's fix read and not written: the page of the writes, in the review's order, the candidates left
// out, and whether more follow the page.
type fixPlan struct {
	bundle  string
	review  string
	total   int
	writes  []fixWrite
	skipped []FixSkip
	more    bool
}

// fixPlanOf reads the bundle and makes the plan of its fix. The review ranks the candidates — the lint's own answer,
// as memory_health shows it — and the files are read as they stand, one listing: each candidate is parsed from its
// own content, the bytes the apply will write over.
func (s *Service) fixPlanOf(ctx context.Context, tok *store.Token, slug, review string, limit int) (*fixPlan, error) {
	if !fixable(review) {
		return nil, fmt.Errorf("%w: %q; a fix stands behind %s and %s alone", ErrInvalidReview, review, ReviewLinksToDeprecated, ReviewDanglingLink)
	}
	if limit < 1 || limit > FixPageMax {
		return nil, fmt.Errorf("%w: limit must be from 1 to %d", ErrInvalidReview, FixPageMax)
	}
	snap, err := s.lintSnapshotOf(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	rev := reviewOf(&snap.report.LintReport, snap.concepts, snap.rows, review, s.now())
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	listed, err := repo.ListConceptContents(ctx, b.Slug)
	if err != nil {
		return nil, fmt.Errorf("fix bundle %s: %w", slug, err)
	}
	parsed := make(map[string]*okf.Concept, len(listed))
	for i := range listed {
		if p, err := okf.ParseConcept(listed[i].Path, path.Dir(listed[i].Path), []byte(listed[i].Content)); err == nil {
			parsed[listed[i].Path] = p
		}
	}
	// What replaced a deprecated concept: superseded_by, read from the deprecated concept's own directory.
	successors := make(map[string]string, len(listed))
	for id, p := range parsed {
		if p.Status != okf.StatusDeprecated || p.SupersededBy == "" {
			continue
		}
		if to, in := okf.ResolvePath(p.Dir, p.SupersededBy); in {
			successors[id] = strings.TrimSuffix(to, ".md")
		}
	}
	exists := existsOf(parsed)
	plan := &fixPlan{bundle: b.Slug, review: review, total: rev.Total}
	for i := range listed {
		p := parsed[listed[i].Path]
		if p == nil || !reviewNames(rev, listed[i].Path) {
			continue
		}
		switch {
		case p.Type == okf.TaskType:
			plan.skipped = append(plan.skipped, FixSkip{Path: listed[i].Path, Reason: FixSkipTask})
			continue
		case len(p.Verified) > 0:
			plan.skipped = append(plan.skipped, FixSkip{Path: listed[i].Path, Reason: FixSkipVerified})
			continue
		}
		edits, content := planFix(p, review, successors, exists)
		if len(edits) == 0 {
			continue // a link to a deprecated concept that names no replacement, or a broken mapped field alone, stays
		}
		plan.writes = append(plan.writes, fixWrite{path: listed[i].Path, version: listed[i].Version, content: content, edits: edits})
	}
	// The review's order — by the path, as its page does — and the page: the first limit, and whether more follow.
	slices.SortFunc(plan.writes, func(a, b fixWrite) int { return strings.Compare(a.path, b.path) })
	if plan.more = len(plan.writes) > limit; plan.more {
		plan.writes = plan.writes[:limit]
	}
	return plan, nil
}

// reviewNames tells whether the review names the path a candidate of its reason.
func reviewNames(rev *Review, conceptPath string) bool {
	return slices.ContainsFunc(rev.Candidates, func(c ReviewCandidate) bool { return c.Path == conceptPath })
}

// fixApply writes the plan's page: each concept its own write through PutConcept, the version the plan read expected,
// the row of a substitute. The scope is asked first, before anything is written; a write the door refuses — a stale
// version above all — names its concept and its rule, and the others are written.
func (s *Service) fixApply(ctx context.Context, tok *store.Token, plan *fixPlan) (*FixReport, error) {
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	rep := plan.report(true)
	for i, w := range plan.writes {
		row := &rep.Rows[i]
		v, _, err := s.PutConcept(ctx, tok, plan.bundle, w.path, w.content, ExpectVersion(w.version),
			auditAs(store.ActionConceptEdit, fixDetail(plan.review, len(w.edits))))
		if err != nil {
			row.Refusal = refusalClass(err) // the rule alone: an error's text carries a path
			continue
		}
		row.Written, row.Version = true, v.Version
	}
	return rep, nil
}

// report is the plan as an answer: the page's rows with the edits and the version each was read at.
func (plan *fixPlan) report(applied bool) *FixReport {
	rep := &FixReport{Bundle: plan.bundle, Review: plan.review, Applied: applied, Total: plan.total, Rows: []FixRow{}}
	for _, w := range plan.writes {
		rep.Rows = append(rep.Rows, FixRow{Path: w.path, Version: w.version, Edits: w.edits})
	}
	if len(plan.skipped) > 0 {
		rep.Skipped = plan.skipped
	}
	rep.More = plan.more
	return rep
}

// planFix is what the fix of the reason does to one concept's file: the edits, each a link whole and what it becomes,
// and the file as it stands after them. A file the reason leaves alone answers no edits and its own content.
func planFix(c *okf.Concept, review string, successors map[string]string, exists func(string) bool) ([]FixEdit, string) {
	var redirect okf.TargetFunc
	out, n := c.Content, 0
	switch review {
	case string(ReviewLinksToDeprecated):
		redirect = func(asWritten, resolved string, inBundle bool) string {
			if !inBundle {
				return asWritten
			}
			if to, ok := successors[strings.TrimSuffix(resolved, ".md")]; ok {
				return okf.EncodeTarget(retarget(asWritten, resolved, to))
			}
			return asWritten
		}
		out, n = okf.RewriteTargets(c.Content, c.Dir, redirect)
	case string(ReviewDanglingLink):
		redirect = dangling(exists)
		out, n = okf.RemoveTargets(c.Content, c.Dir, redirect)
	default:
		return nil, c.Content
	}
	// One target at a time: each pass takes the k-th of the file's targets — counted as the file is read — and leaves the
	// others, so the two files differ in one span and the edit is read off it exactly.
	edits := make([]FixEdit, 0, n)
	for k := range n {
		seen := 0
		only := func(asWritten, resolved string, inBundle bool) string {
			if redirect(asWritten, resolved, inBundle) == asWritten {
				return asWritten
			}
			if seen == k {
				seen++
				return redirect(asWritten, resolved, inBundle)
			}
			seen++
			return asWritten
		}
		var after string
		var changed int
		if review == string(ReviewDanglingLink) {
			after, changed = okf.RemoveTargets(c.Content, c.Dir, only)
		} else {
			after, changed = okf.RewriteTargets(c.Content, c.Dir, only)
		}
		if changed != 1 {
			continue
		}
		edits = append(edits, diffEdit(c.Content, after, review == string(ReviewLinksToDeprecated)))
	}
	if len(edits) == 0 {
		return nil, c.Content
	}
	return edits, out
}

// dangling is the rule of a dangling link: a target that resolves inside the bundle to no concept and no folder of it.
func dangling(exists func(string) bool) okf.TargetFunc {
	return func(asWritten, resolved string, inBundle bool) string {
		if inBundle && !exists(resolved) {
			return ""
		}
		return asWritten
	}
}

// existsOf says whether a path of the bundle is a concept — as written, or with ".md" — or a folder of one: the linter's
// rule of a broken link.
func existsOf(parsed map[string]*okf.Concept) func(string) bool {
	files, dirs := map[string]bool{}, map[string]bool{}
	for id := range parsed {
		files[id], files[id+".md"] = true, true
		for d := path.Dir(id); ; d = path.Dir(d) {
			dirs[d] = true
			if d == "." || d == "/" {
				break
			}
		}
	}
	return func(p string) bool { return files[p] || dirs[p] }
}

// diffSpan is the one difference between two files: where it starts in the first, where it ends, and where it ends in
// the second — the bytes before and after it being the same in both.
func diffSpan(before, after string) (i, j, k int) {
	i = 0
	for i < len(before) && i < len(after) && before[i] == after[i] {
		i++
	}
	j, k = len(before), len(after)
	for j > i && k > i && before[j-1] == after[k-1] {
		j, k = j-1, k-1
	}
	return i, j, k
}

// diffEdit is the one difference between two files as an edit. A link redirected is widened to the target it stands in —
// the run of bytes around it that is neither whitespace nor a parenthesis — and, in a plain inline link, to the link
// whole; a link removed is the span itself: the link as it stood, and what stands in its place.
func diffEdit(before, after string, widen bool) FixEdit {
	i, j, k := diffSpan(before, after)
	if widen {
		for i > 0 && !targetEdge(before[i-1]) {
			i--
		}
		for j < len(before) && !targetEdge(before[j]) {
			j++
		}
		for k < len(after) && !targetEdge(after[k]) {
			k++
		}
	}
	find, repl := before[i:j], after[i:k]
	if widen {
		if s, e, ok := linkSpan(before, i, j); ok {
			find = before[s:e]
			repl = before[s:i] + repl + before[j:e] // what stood around the target inside the link stands
		}
	}
	return FixEdit{Find: find, ReplaceWith: repl}
}

// spanEdit is the one difference between two files as an edit: the text that changed, widened to the target it stands
// in — the run of bytes around it that is neither whitespace nor a parenthesis — and what it became; a target written in
// a plain inline link is widened again, to the link whole.
func spanEdit(before, after string) FixEdit {
	i := 0
	for i < len(before) && i < len(after) && before[i] == after[i] {
		i++
	}
	j, k := len(before), len(after)
	for j > i && k > i && before[j-1] == after[k-1] {
		j, k = j-1, k-1
	}
	for i > 0 && !targetEdge(before[i-1]) {
		i--
	}
	for j < len(before) && !targetEdge(before[j]) {
		j++
	}
	for k < len(after) && !targetEdge(after[k]) {
		k++
	}
	find, repl := before[i:j], after[i:k]
	if s, e, ok := linkSpan(before, i, j); ok {
		find = before[s:e]
		repl = before[s:i] + repl + before[j:e] // what stood around the target inside the link stands
	}
	return FixEdit{Find: find, ReplaceWith: repl}
}

// targetEdge says whether a byte ends a link's target: whitespace or a parenthesis — a target is neither.
func targetEdge(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '(' || c == ')'
}

// linkSpan widens a target's span to the inline link it is written in — from the "[" to the ")" — when the link is
// plain: the text before the target is "text](" with no bracket of its own, and the target is followed by ")" and
// nothing more. A reference definition, a link with a title and a text that holds a bracket answer false, and the
// target stands as the edit alone.
func linkSpan(content string, start, end int) (int, int, bool) {
	s := start
	for s > 0 && (content[s-1] == ' ' || content[s-1] == '\t') {
		s--
	}
	if s < 2 || content[s-1] != '(' || content[s-2] != ']' {
		return 0, 0, false
	}
	open := strings.LastIndexByte(content[:s-2], '[')
	if open < 0 || strings.ContainsAny(content[open+1:s-2], "[]") {
		return 0, 0, false
	}
	e := end
	for e < len(content) && (content[e] == ' ' || content[e] == '\t') {
		e++
	}
	if e >= len(content) || content[e] != ')' {
		return 0, 0, false
	}
	return open, e + 1, true
}

// fixDetail is what the audit row of a fixed concept says: the reason and how many links it changed — identifiers and
// counts, never a text.
func fixDetail(review string, edits int) map[string]any {
	return map[string]any{"op": opSubstitute, "fix": review, "replaced": edits}
}

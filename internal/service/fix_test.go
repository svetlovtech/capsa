package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The files of a fix: two deprecated concepts — one names its replacement, one names none — a current concept with a
// link to each and a link to a current one, a task with a link to the deprecated one, and a document a person verified.
const (
	fixOldFile      = "---\ntype: Note\ntitle: Old\nstatus: deprecated\nsuperseded_by: ../notes/new.md\n---\nold\n"
	fixOrphanFile   = "---\ntype: Note\ntitle: Orphan\nstatus: deprecated\n---\norphan\n"
	fixNewFile      = "---\ntype: Note\ntitle: New\n---\nnew\n"
	fixCurrentFile  = "---\ntype: Note\ntitle: Current\n---\nSee [old](../archive/old.md), [orphan](../archive/orphan.md) and [new](new.md).\n"
	fixTaskFile     = "---\ntype: Task\ntitle: A task\nstatus: open\n---\nSee [old](../archive/old.md).\n"
	fixVerifiedFile = "---\ntype: Note\ntitle: Verified\nverified:\n  - by: person\n    at: 2026-12-01\n---\nSee [old](../archive/old.md).\n"
)

// A dry run answers the edits and writes nothing; an apply writes each concept through the one write path — the expected
// version, a concept.edit row — and leaves a Task and a verified document out, named.
func TestFixReviewLinksToDeprecated(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	files := map[string]string{"archive/old": fixOldFile, "archive/orphan": fixOrphanFile, "notes/new": fixNewFile,
		"notes/current": fixCurrentFile, "tasks/t": fixTaskFile, "notes/verified": fixVerifiedFile}
	admin := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeAdmin)
	for p, content := range files {
		by := writer
		if p == "notes/verified" {
			by = admin // a verified event is an administrator's to write
		}
		_, _, err := svc.PutConcept(t.Context(), by, f.slug, p, content)
		require.NoError(t, err, p)
	}
	before := len(auditEntries(t, repo))

	plan, err := svc.FixReview(t.Context(), writer, f.slug, "links_to_deprecated", false, 50)
	require.NoError(t, err)
	assert.Equal(t, &FixReport{Bundle: f.slug, Review: "links_to_deprecated", Total: 2,
		Rows:    []FixRow{{Path: "notes/current", Version: 1, Edits: []FixEdit{{Find: "[old](../archive/old.md)", ReplaceWith: "[old](../archive/../notes/new.md)"}}}},
		Skipped: []FixSkip{{Path: "notes/verified", Reason: "verified"}}}, plan)
	assert.Len(t, auditEntries(t, repo), before, "a dry run writes no row")
	assert.Equal(t, fixCurrentFile, mustGet(t, svc, writer, f.slug, "notes/current").Content)

	done, err := svc.FixReview(t.Context(), writer, f.slug, "links_to_deprecated", true, 50)
	require.NoError(t, err)
	assert.Equal(t, []FixRow{{Path: "notes/current", Version: 2, Written: true, Edits: plan.Rows[0].Edits}}, done.Rows)
	kept := mustGet(t, svc, writer, f.slug, "notes/current")
	assert.Equal(t, "---\ntype: Note\ntitle: Current\n---\nSee [old](../archive/../notes/new.md), [orphan](../archive/orphan.md) and [new](new.md).\n", kept.Content)
	assert.Equal(t, "notes/verified", mustGet(t, svc, writer, f.slug, "notes/verified").Path)
	assert.Equal(t, fixVerifiedFile, mustGet(t, svc, writer, f.slug, "notes/verified").Content, "a verified document stands")
	assert.Equal(t, fixTaskFile, mustGet(t, svc, writer, f.slug, "tasks/t").Content, "a task's body is its holder's")
	e := mustAudit(t, repo, store.ActionConceptEdit, "notes/current")
	assert.Equal(t, "substitute", mustKey(t, e.Detail, "op"))
	assert.Equal(t, "links_to_deprecated", mustKey(t, e.Detail, "fix"))

	// The reason is gone from the review for what was written; the orphan's link and the verified document are still
	// candidates.
	_, rev, err := svc.ReviewHygiene(t.Context(), writer, f.slug, "links_to_deprecated")
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/current", "notes/verified"}, candidatePaths(rev))
}

// A dangling link leaves the text — its text stands, its target goes; a reference definition's line goes — and a link
// to a concept that stands and an external link stay.
func TestFixReviewDanglingLink(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	files := map[string]string{"notes/kept": fixNewFile, "notes/a": "---\ntype: Note\ntitle: A\n---\nSee [gone](gone.md), [kept](kept.md) and [site](https://example.com).\n\n[ref]: gone2.md\nAfter.\n"}
	for p, content := range files {
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, p, content)
		require.NoError(t, err, p)
	}
	plan, err := svc.FixReview(t.Context(), writer, f.slug, "dangling_link", false, 50)
	require.NoError(t, err)
	want := []FixEdit{{Find: "[gone](gone.md)", ReplaceWith: "gone"}, {Find: "[ref]: gone2.md\n", ReplaceWith: ""}}
	assert.Equal(t, []FixRow{{Path: "notes/a", Version: 1, Edits: want}}, plan.Rows)
	assert.Equal(t, 1, plan.Total)

	done, err := svc.FixReview(t.Context(), writer, f.slug, "dangling_link", true, 50)
	require.NoError(t, err)
	assert.Equal(t, []FixRow{{Path: "notes/a", Version: 2, Written: true, Edits: want}}, done.Rows)
	assert.Equal(t, "---\ntype: Note\ntitle: A\n---\nSee gone, [kept](kept.md) and [site](https://example.com).\n\nAfter.\n",
		mustGet(t, svc, writer, f.slug, "notes/a").Content)
	assert.Equal(t, "dangling_link", mustKey(t, mustAudit(t, repo, store.ActionConceptEdit, "notes/a").Detail, "fix"))
	_, rev, err := svc.ReviewHygiene(t.Context(), writer, f.slug, "dangling_link")
	require.NoError(t, err)
	assert.Empty(t, candidatePaths(rev), "the reason is gone")
}

// A stale version refuses that concept alone: the plan read version 1, a write moved one concept to 2 before the
// apply, and the apply writes the other and names the refusal — one write, one row.
func TestFixReviewStaleVersionRefusesThatConceptAlone(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	for p, content := range map[string]string{"archive/old": fixOldFile, "notes/new": fixNewFile, "notes/a": fixCurrentFile, "notes/b": fixCurrentFile} {
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, p, content)
		require.NoError(t, err, p)
	}
	plan, err := svc.fixPlanOf(t.Context(), writer, f.slug, "links_to_deprecated", 50)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/a", fixCurrentFile+"\nmore\n")
	require.NoError(t, err)
	before := len(auditEntries(t, repo))

	done, err := svc.fixApply(t.Context(), writer, plan)
	require.NoError(t, err)
	require.Len(t, done.Rows, 2)
	assert.Equal(t, FixRow{Path: "notes/a", Version: 1, Refusal: "version", Edits: done.Rows[0].Edits}, done.Rows[0])
	assert.Equal(t, FixRow{Path: "notes/b", Version: 2, Written: true, Edits: []FixEdit{{Find: "[old](../archive/old.md)", ReplaceWith: "[old](../archive/../notes/new.md)"}}}, done.Rows[1])
	assert.Len(t, auditEntries(t, repo), before+1, "one write, one row: the refused concept's wrote none")
	assert.Equal(t, fixCurrentFile+"\nmore\n", mustGet(t, svc, writer, f.slug, "notes/a").Content, "the refused concept stands")
	assert.Contains(t, mustGet(t, svc, writer, f.slug, "notes/b").Content, "[old](../archive/../notes/new.md)")
}

// The bounds: a reason with no fix behind it and a limit outside 1 to FixPageMax are refused; a read token's apply is
// refused before anything is written; a foreign bundle is an unknown one; a page of one says more follows.
func TestFixReviewRefusals(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	reader := token(t, svc, store.ScopeRead)
	for p, content := range map[string]string{"archive/old": fixOldFile, "notes/new": fixNewFile, "notes/a": fixCurrentFile, "notes/b": fixCurrentFile} {
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, p, content)
		require.NoError(t, err, p)
	}
	_, err := svc.FixReview(t.Context(), writer, f.slug, "island", false, 50)
	require.ErrorIs(t, err, ErrInvalidReview)
	_, err = svc.FixReview(t.Context(), writer, f.slug, "links_to_deprecated", false, 51)
	require.ErrorIs(t, err, ErrInvalidReview)
	_, err = svc.FixReview(t.Context(), reader, f.slug, "links_to_deprecated", false, 50)
	require.NoError(t, err, "a dry run is a read")
	before := len(auditEntries(t, repo))
	_, err = svc.FixReview(t.Context(), reader, f.slug, "links_to_deprecated", true, 50)
	require.ErrorIs(t, err, ErrForbidden)
	assert.Len(t, auditEntries(t, repo), before, "nothing was written")
	_, err = svc.FixReview(t.Context(), writer, "other-bundle", "links_to_deprecated", false, 50)
	require.ErrorIs(t, err, ErrNoBundle)

	page, err := svc.FixReview(t.Context(), writer, f.slug, "links_to_deprecated", false, 1)
	require.NoError(t, err)
	assert.Equal(t, 2, page.Total)
	assert.True(t, page.More)
	assert.Equal(t, []string{"notes/a"}, rowPaths(page))
}

func candidatePaths(rev *Review) []string {
	out := make([]string, 0, len(rev.Candidates))
	for _, c := range rev.Candidates {
		out = append(out, c.Path)
	}
	return out
}

func rowPaths(rep *FixReport) []string {
	out := make([]string, 0, len(rep.Rows))
	for _, r := range rep.Rows {
		out = append(out, r.Path)
	}
	return out
}

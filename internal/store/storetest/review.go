package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The notes and the sources below are invented for this suite.

// aMillisecond is longer than the store's stamp of a write: a source is a change when its write stands in a
// millisecond after the note's, and two writes of one test may land in one. A wait only delays a test; nothing
// in it is measured.
const aMillisecond = 2 * time.Millisecond

var reviewWrites int

// seedWithOptions stores a concept through the one write as seedConcept does, under write options of the
// caller's — an import's, for one.
func seedWithOptions(t *testing.T, r store.Store, b *store.Bundle, o *store.WriteOptions, c *concept) store.UpsertConceptResult {
	t.Helper()
	status := c.status
	if status == "" {
		status = okf.StatusStable
	}
	sum := sha256.Sum256([]byte(c.content))
	in := &store.Concept{BundleID: b.ID, Path: c.path, Type: c.typ, Title: c.title, Description: c.description,
		Tags: c.tags, Status: status, StaleMalformed: c.staleMalformed, Content: c.content,
		ContentHash: hex.EncodeToString(sum[:])}
	res, err := r.UpsertConceptIn(t.Context(), in, b, actorAnn, store.WriteOptions{Imported: o.Imported, Links: c.links})
	require.NoError(t, err)
	return res
}

// writeNote stores a note of the base through the one write, with a body of its own: a path written again is a
// new version. links are the note's edges as it names them; none drops the ones it had. The body is returned
// beside the result: a version's content is compared with it.
func writeNote(t *testing.T, r store.Store, b *store.Bundle, path string, links ...store.LinkInput) (res store.UpsertConceptResult, body string) {
	t.Helper()
	return writeNoteAs(t, r, b, &store.WriteOptions{}, path, links...)
}

// writeNoteAs is writeNote under write options of the caller's.
func writeNoteAs(t *testing.T, r store.Store, b *store.Bundle, o *store.WriteOptions, path string, links ...store.LinkInput) (res store.UpsertConceptResult, body string) {
	t.Helper()
	reviewWrites++
	body = fmt.Sprintf("%s, write %d", path, reviewWrites)
	return seedWithOptions(t, r, b, o, &concept{path: path, typ: typeNote, status: okf.StatusStable, title: path, content: body, links: links}), body
}

// theLink is a note's link to a path.
func theLink(path string) store.LinkInput { return store.LinkInput{Kind: okf.EdgeLink, Path: path} }

// changeCandidates answers the candidates of source_changed of the base behind a path, and their count.
func changeCandidates(t *testing.T, r store.Store, b *store.Bundle, after string, limit int) (page []store.ReviewSourceChange, total int) {
	t.Helper()
	page, counts, err := r.ReviewSourceChanged(t.Context(), b.ID, after, limit)
	require.NoError(t, err)
	return page, counts.Open
}

// theirPaths is the candidates' paths, in the page's order.
func theirPaths(page []store.ReviewSourceChange) []string {
	out := make([]string, 0, len(page))
	for i := range page {
		out = append(out, page[i].Path)
	}
	return out
}

// reviewAuditRows is the audit log from its beginning, at most twenty rows.
func reviewAuditRows(t *testing.T, r store.Store) []store.AuditEntry {
	t.Helper()
	entries, err := r.AuditAfter(t.Context(), 0, 20)
	require.NoError(t, err)
	return entries
}

// Review is the suite of the review's reason source_changed and of its marks through the store: a note whose
// source was written after it is one candidate, however many of its sources changed; a self-link, a deleted
// target and an unchanged source are none; the page is bounded behind a path; a mark keeps the candidate out
// for the revisions it was left on alone, and is written and cleared with its audit row.
func Review(t *testing.T, newStore Factory) {
	t.Helper()
	at := time.Date(2026, 12, 15, 6, 30, 0, 0, time.UTC)
	mark := func(t *testing.T, r store.Store, b *store.Bundle, path string, version int, sources []store.ReviewSource) error {
		t.Helper()
		return r.SetReviewMark(t.Context(), &store.ReviewMark{BundleID: b.ID, Path: path, Version: version, Mark: store.ReviewMarkConfirmed,
			Digest: store.ReviewDigest(sources), MarkedBy: "admin:ada", MarkedAt: at}, store.AuditRow{Actor: "admin:ada", Action: store.ActionReviewSeen})
	}

	t.Run("a source written after the note is one candidate, however many of its sources changed", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/refunds")
		writeNote(t, r, b, "policy/expenses")
		writeNote(t, r, b, "policy/travel")
		writeNote(t, r, b, "notes/refunds", theLink("policy/refunds"), theLink("policy/expenses"))
		writeNote(t, r, b, "notes/untouched", theLink("policy/travel"))
		page, total := changeCandidates(t, r, b, "", 50)
		assert.Empty(t, page, "a source the note was written after is no change")
		assert.Equal(t, 0, total)

		time.Sleep(aMillisecond)
		refunds, _ := writeNote(t, r, b, "policy/refunds")
		page, total = changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1, "one candidate: the note of the source that changed")
		assert.Equal(t, 1, total)
		assert.Equal(t, store.ReviewSourceChange{Path: "notes/refunds", Type: typeNote, Status: okf.StatusStable, Version: 1,
			Sources:   []store.ReviewSource{{Path: "policy/refunds", Version: refunds.Version}},
			Digest:    store.ReviewDigest([]store.ReviewSource{{Path: "policy/refunds", Version: refunds.Version}}),
			UpdatedAt: page[0].UpdatedAt, OldestChangeAt: page[0].OldestChangeAt}, page[0],
			"identifiers, versions and figures alone")
		assert.True(t, page[0].OldestChangeAt.After(page[0].UpdatedAt), "the oldest change is after the note's last write")
		assert.Zero(t, page[0].PriorVersion, "a note of one version: the log holds no version below the one that stands")
		assert.Empty(t, page[0].PriorContent)

		time.Sleep(aMillisecond)
		expenses, _ := writeNote(t, r, b, "policy/expenses")
		page, total = changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1, "still one candidate, with its second source")
		assert.Equal(t, 1, total)
		assert.Equal(t, []store.ReviewSource{{Path: "policy/expenses", Version: expenses.Version}, {Path: "policy/refunds", Version: refunds.Version}}, page[0].Sources,
			"the sources that changed, by path, each as it stands")
	})

	t.Run("a self-link and a deleted target are none", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "notes/self", theLink("notes/self"))
		writeNoteAs(t, r, b, &store.WriteOptions{Imported: true}, "policy/gone")
		writeNote(t, r, b, "notes/dangling", theLink("policy/nowhere"))
		writeNote(t, r, b, "notes/to-gone", theLink("policy/gone"))
		page, _ := changeCandidates(t, r, b, "", 50)
		assert.Empty(t, page, "a target the note was written after is no change")
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "notes/self", theLink("notes/self"))
		writeNoteAs(t, r, b, &store.WriteOptions{Imported: true}, "policy/gone")
		page, _ = changeCandidates(t, r, b, "", 50)
		require.Equal(t, []string{"notes/to-gone"}, theirPaths(page), "until its target is gone")
		gone, _, err := r.DeleteConceptsNotIn(t.Context(), b.ID, []string{"notes/self", "notes/dangling", "notes/to-gone"}, nil)
		require.NoError(t, err, "the target is gone, and its links with it")
		assert.Equal(t, int64(1), gone)

		page, total := changeCandidates(t, r, b, "", 50)
		assert.Empty(t, page)
		assert.Equal(t, 0, total)
	})

	t.Run("a page is bounded behind a path, and the count is the base's", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/one")
		for _, p := range []string{"notes/c", "notes/a", "notes/b"} {
			writeNote(t, r, b, p, theLink("policy/one"))
		}
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "policy/one")

		page, total := changeCandidates(t, r, b, "", 2)
		assert.Equal(t, []string{"notes/a", "notes/b"}, theirPaths(page), "by path")
		assert.Equal(t, 3, total, "the count is of the base, whatever the page holds")
		page, total = changeCandidates(t, r, b, "notes/b", 2)
		assert.Equal(t, []string{"notes/c"}, theirPaths(page))
		assert.Equal(t, 3, total)
		page, _ = changeCandidates(t, r, b, "", 0)
		assert.Empty(t, page, "a limit under one is no page")
	})

	t.Run("the version below the one that stands is read, an import's left out", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/rule")
		writeNoteAs(t, r, b, &store.WriteOptions{Imported: true}, "notes/summary", theLink("policy/rule"))
		first, firstBody := writeNote(t, r, b, "notes/summary", theLink("policy/rule"))
		second, _ := writeNote(t, r, b, "notes/summary", theLink("policy/rule"))
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "policy/rule")

		page, _ := changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1)
		assert.Equal(t, first.Version, page[0].PriorVersion, "the newest version below the one that stands, an import's left out")
		assert.Equal(t, firstBody, page[0].PriorContent, "its content as stored")
		assert.Equal(t, second.Version, page[0].Version)
	})

	t.Run("a note of imports alone has no version below the one that stands", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/rule")
		writeNoteAs(t, r, b, &store.WriteOptions{Imported: true}, "notes/summary", theLink("policy/rule"))
		writeNoteAs(t, r, b, &store.WriteOptions{Imported: true}, "notes/summary", theLink("policy/rule"))
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "policy/rule")

		page, _ := changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1)
		assert.Equal(t, 2, page[0].Version)
		assert.Zero(t, page[0].PriorVersion, "an import's version is no author's write")
		assert.Empty(t, page[0].PriorContent)
	})

	t.Run("a large fan-out is a thousand candidates over pages, the read bounded by each", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/one")
		for i := range 1000 {
			writeNote(t, r, b, fmt.Sprintf("notes/n%04d", i), theLink("policy/one"))
		}
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "policy/one")
		seen, after, slowest := 0, "", time.Duration(0)
		for pages := 1; ; pages++ {
			started := time.Now()
			page, total := changeCandidates(t, r, b, after, 100)
			slowest = max(slowest, time.Since(started))
			if len(page) == 0 {
				require.Equal(t, 11, pages, "ten pages of a hundred, and an empty one behind the last")
				break
			}
			require.Equal(t, 1000, total, "the count is the base's on every page")
			require.LessOrEqual(t, len(page), 100, "a page is never more than its limit")
			for i := range page {
				require.Greater(t, page[i].Path, after, "by path, behind the page before")
				after = page[i].Path
			}
			seen += len(page)
		}
		assert.Equal(t, 1000, seen, "every candidate once")
		t.Logf("the read of a page of a hundred among a thousand candidates: %s at the slowest", slowest)
	})

	t.Run("a mark keeps the candidate out for the revisions it was left on alone", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/rule")
		writeNote(t, r, b, "notes/summary", theLink("policy/rule"))
		time.Sleep(aMillisecond)
		rule, _ := writeNote(t, r, b, "policy/rule")
		page, _ := changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1)
		require.Equal(t, []store.ReviewSource{{Path: "policy/rule", Version: rule.Version}}, page[0].Sources)

		require.NoError(t, mark(t, r, b, "notes/summary", page[0].Version, []store.ReviewSource{{Path: "policy/rule", Version: rule.Version}}))
		entries := reviewAuditRows(t, r)
		require.Len(t, entries, 1, "the seeder's writes leave no row; the mark writes one")
		assert.Equal(t, store.ActionReviewSeen, entries[0].Action)
		assert.Equal(t, "admin:ada", entries[0].Actor)
		assert.Equal(t, "notes/summary", entries[0].Path)
		assert.JSONEq(t, `{"version":1,"mark":"confirmed","sources":1}`, string(entries[0].Detail), "identifiers alone")
		page, total := changeCandidates(t, r, b, "", 50)
		assert.Empty(t, page, "the same revisions keep the mark")
		assert.Equal(t, 0, total)

		// A source written since stands the candidate again, with the source as it stands.
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "policy/rule")
		page, total = changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1, "a later write of the source stands the candidate again")
		assert.Equal(t, 1, total)
		require.Len(t, page[0].Sources, 1)
		assert.Equal(t, rule.Version+1, page[0].Sources[0].Version, "with the source as it stands")

		require.NoError(t, mark(t, r, b, "notes/summary", page[0].Version, page[0].Sources))
		page, _ = changeCandidates(t, r, b, "", 50)
		assert.Empty(t, page, "marked again for these revisions")

		// A note written since is no candidate while its source stands: the note was written against the rule as it
		// is. The mark is the old version's: a source written after the new one stands the candidate again, and the
		// mark hides none of it.
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "notes/summary", theLink("policy/rule"))
		page, total = changeCandidates(t, r, b, "", 50)
		assert.Empty(t, page, "the note was written after its source's change")
		assert.Equal(t, 0, total)
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "policy/rule")
		page, total = changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1, "a later write of the note stands the candidate again at its new version")
		assert.Equal(t, 1, total)
		assert.Equal(t, 2, page[0].Version, "the note's version the mark was not left on")
	})

	t.Run("the marks that still stand are a list of their own, until a write", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/rule")
		writeNote(t, r, b, "notes/summary", theLink("policy/rule"))
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "policy/rule")
		page, _ := changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1)
		assert.Empty(t, page[0].Mark, "an open candidate carries no mark")
		standing := func(t *testing.T, after string, limit int) ([]store.ReviewSourceChange, store.ReviewCounts) {
			t.Helper()
			rows, counts, err := r.ReviewMarkedStanding(t.Context(), b.ID, after, limit)
			require.NoError(t, err)
			return rows, counts
		}
		rows, counts := standing(t, "", 50)
		assert.Empty(t, rows, "no mark, no reviewed")
		assert.Equal(t, 0, counts.Standing)
		assert.Equal(t, 1, counts.Open, "the open count is read with the reviewed page")

		at := time.Date(2026, 12, 15, 7, 0, 0, 0, time.UTC)
		require.NoError(t, r.SetReviewMark(t.Context(), &store.ReviewMark{BundleID: b.ID, Path: "notes/summary", Version: page[0].Version,
			Mark: store.ReviewMarkDismissed, Digest: page[0].Digest, MarkedBy: "admin:ada", MarkedAt: at},
			store.AuditRow{Actor: "admin:ada", Action: store.ActionReviewSeen}))
		rows, counts = standing(t, "", 50)
		require.Len(t, rows, 1)
		assert.Equal(t, 1, counts.Standing)
		assert.Equal(t, 0, counts.Open)
		assert.Equal(t, "notes/summary", rows[0].Path)
		assert.Equal(t, store.ReviewMarkDismissed, rows[0].Mark)
		assert.Equal(t, "admin:ada", rows[0].MarkedBy)
		assert.True(t, at.Equal(rows[0].MarkedAt), "the time the mark was left at: %s", rows[0].MarkedAt)
		assert.Equal(t, page[0].Sources, rows[0].Sources, "the sources the mark was left with, as they still stand")
		page, open := changeCandidates(t, r, b, "", 50)
		assert.Empty(t, page, "the reviewed list is what the open read leaves out")
		assert.Equal(t, 0, open)

		time.Sleep(aMillisecond)
		writeNote(t, r, b, "policy/rule")
		rows, counts = standing(t, "", 50)
		assert.Empty(t, rows, "a source written since: the mark stands no more")
		assert.Equal(t, store.ReviewCounts{Open: 1, Standing: 0}, counts, "an empty page still answers both counts")
		page, open = changeCandidates(t, r, b, "", 50)
		assert.Len(t, page, 1)
		assert.Equal(t, 1, open, "and the candidate is open again")
	})

	t.Run("a deleted concept takes the marks that name it, and its own", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		imported := &store.WriteOptions{Imported: true}
		b := seedBundle(t, r, "kb")
		writeNoteAs(t, r, b, imported, "policy/rule")
		writeNoteAs(t, r, b, imported, "notes/summary", theLink("policy/rule"))
		time.Sleep(aMillisecond)
		rule, _ := writeNoteAs(t, r, b, imported, "policy/rule")
		page, _ := changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1)
		require.NoError(t, mark(t, r, b, "notes/summary", page[0].Version, page[0].Sources))

		// The source is pruned: its mark goes with it, and the source returning under the same path — the row of the
		// trash made live again by a write, at a version of its own — is not reviewed on the strength of the old
		// mark.
		gone, _, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"notes/summary"}, nil)
		require.NoError(t, err)
		assert.Equal(t, int64(1), gone)
		unseen := store.AuditRow{Actor: "admin:ada", Action: store.ActionReviewUnseen}
		require.ErrorIs(t, r.ClearReviewMark(ctx, b.ID, "notes/summary", unseen), store.ErrNotFound, "the mark of a source that was deleted is gone")
		back, _ := writeNote(t, r, b, "policy/rule")
		require.Equal(t, rule.Version+1, back.Version, "the same row, live again at a new version")
		// A write of a concept relinks the notes that name it, as the service does after its own: the pass is
		// asked for the sources that name the recreated path.
		edges, err := r.RelinkBundle(ctx, "kb", "policy/rule", func(store.RelinkSource) ([]store.LinkInput, error) {
			return []store.LinkInput{theLink("policy/rule")}, nil
		})
		require.NoError(t, err)
		require.Equal(t, 1, edges, "the note is linked to the recreated source again")
		page, total := changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1, "a source written again, at a version the mark never kept, is a change again")
		assert.Equal(t, []store.ReviewSource{{Path: "policy/rule", Version: back.Version}}, page[0].Sources)
		assert.Equal(t, 1, total)
		rows, counts, err := r.ReviewMarkedStanding(ctx, b.ID, "", 50)
		require.NoError(t, err)
		assert.Empty(t, rows)
		assert.Equal(t, 0, counts.Standing)

		// A note that is deleted takes its own mark.
		require.NoError(t, mark(t, r, b, "notes/summary", page[0].Version, page[0].Sources))
		gone, _, err = r.DeleteConceptsNotIn(ctx, b.ID, []string{"policy/rule"}, nil)
		require.NoError(t, err)
		assert.Equal(t, int64(1), gone)
		require.ErrorIs(t, r.ClearReviewMark(ctx, b.ID, "notes/summary", unseen), store.ErrNotFound, "the note's mark went with it")
	})

	t.Run("a mark is written over, cleared with its row, and refused for a path that is not the base's", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		other := seedBundle(t, r, "other")
		writeNote(t, r, b, "policy/rule")
		writeNote(t, r, b, "notes/summary", theLink("policy/rule"))
		time.Sleep(aMillisecond)
		writeNote(t, r, b, "policy/rule")
		page, _ := changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1)
		current := page[0].Sources
		writeNote(t, r, other, "notes/foreign")
		require.NoError(t, mark(t, r, b, "notes/summary", page[0].Version, current))
		assert.Len(t, reviewAuditRows(t, r), 1)
		require.NoError(t, mark(t, r, b, "notes/summary", page[0].Version, current), "a row that stands is written over")
		assert.Len(t, reviewAuditRows(t, r), 2, "each write its row")

		for _, path := range []string{"notes/foreign", "notes/nowhere"} {
			require.ErrorIs(t, mark(t, r, b, path, 1, nil), store.ErrNotFound, "a path of another base, or none, is not this base's note")
		}
		assert.Len(t, reviewAuditRows(t, r), 2, "a refused mark writes no row")

		unseen := store.AuditRow{Actor: "admin:ada", Action: store.ActionReviewUnseen}
		require.NoError(t, r.ClearReviewMark(ctx, b.ID, "notes/summary", unseen))
		entries := reviewAuditRows(t, r)
		require.Len(t, entries, 3)
		assert.Equal(t, store.ActionReviewUnseen, entries[2].Action)
		assert.Equal(t, "notes/summary", entries[2].Path)
		assert.JSONEq(t, `{}`, string(entries[2].Detail))
		require.ErrorIs(t, r.ClearReviewMark(ctx, b.ID, "notes/summary", unseen), store.ErrNotFound, "a mark gone meanwhile")
		assert.Len(t, reviewAuditRows(t, r), 3, "and no row for it")
	})

	t.Run("a source named by two edges is one changed source", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/rule")
		writeNote(t, r, b, "notes/summary", theLink("policy/rule"), store.LinkInput{Kind: okf.EdgeResource, Path: "policy/rule"})
		n, err := r.CountLinks(ctx, b.ID)
		require.NoError(t, err)
		require.Equal(t, 2, n, "two edges: a link and a resource")
		time.Sleep(aMillisecond)
		rule, _ := writeNote(t, r, b, "policy/rule")
		page, total := changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1)
		assert.Equal(t, []store.ReviewSource{{Path: "policy/rule", Version: rule.Version}}, page[0].Sources, "the source once")
		assert.Equal(t, 1, total)
	})

	t.Run("a mark is refused for a revision that moved, and the same revisions written again succeed", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/rule")
		writeNote(t, r, b, "notes/summary", theLink("policy/rule"))
		time.Sleep(aMillisecond)
		rule, _ := writeNote(t, r, b, "policy/rule")
		current := []store.ReviewSource{{Path: "policy/rule", Version: rule.Version}}

		require.ErrorIs(t, mark(t, r, b, "notes/summary", 2, current), store.ErrVersionConflict, "the note stands at another version")
		require.ErrorIs(t, mark(t, r, b, "notes/summary", 1, []store.ReviewSource{{Path: "policy/rule", Version: rule.Version - 1}}),
			store.ErrVersionConflict, "a source stands at another version")
		require.ErrorIs(t, mark(t, r, b, "notes/summary", 1, []store.ReviewSource{{Path: "policy/elsewhere", Version: 1}}),
			store.ErrVersionConflict, "a source that stands in no row of the base")
		assert.Empty(t, reviewAuditRows(t, r), "a refused mark writes no row")
		require.NoError(t, mark(t, r, b, "notes/summary", 1, current))
		require.NoError(t, mark(t, r, b, "notes/summary", 1, current), "the same revisions, written again")
		assert.Len(t, reviewAuditRows(t, r), 2)

		// A source written since: the mark of the old revisions is refused, and the new ones are marked.
		time.Sleep(aMillisecond)
		rule, _ = writeNote(t, r, b, "policy/rule")
		require.ErrorIs(t, mark(t, r, b, "notes/summary", 1, current), store.ErrVersionConflict, "the source was written since")
		require.NoError(t, mark(t, r, b, "notes/summary", 1, []store.ReviewSource{{Path: "policy/rule", Version: rule.Version}}))
		page, total := changeCandidates(t, r, b, "", 50)
		assert.Empty(t, page)
		assert.Equal(t, 0, total)
	})

	t.Run("a candidate's digest is of its sources whole, and a mark is written for it alone", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		writeNote(t, r, b, "policy/rule")
		writeNote(t, r, b, "policy/other")
		writeNote(t, r, b, "notes/summary", theLink("policy/rule"), theLink("policy/other"))
		time.Sleep(aMillisecond)
		rule, _ := writeNote(t, r, b, "policy/rule")
		other, _ := writeNote(t, r, b, "policy/other")
		page, _ := changeCandidates(t, r, b, "", 50)
		require.Len(t, page, 1)
		c := page[0]
		want := []store.ReviewSource{{Path: "policy/other", Version: other.Version}, {Path: "policy/rule", Version: rule.Version}}
		require.Equal(t, want, c.Sources)
		assert.Len(t, c.Digest, 64, "64 hexadecimal characters")
		// One set digests alike whatever order it is read in; another version, or a source gone, digests differently.
		assert.Equal(t, c.Digest, store.ReviewDigest([]store.ReviewSource{want[1], want[0]}), "the order of the sources is nothing")
		assert.NotEqual(t, c.Digest, store.ReviewDigest(want[:1]), "a source gone")
		assert.NotEqual(t, c.Digest, store.ReviewDigest([]store.ReviewSource{want[0], {Path: "policy/rule", Version: rule.Version + 1}}), "another version")
		// A path may hold a newline: its length is part of its digest, so two sources and one whose path is the
		// two joined by a version never read alike.
		joined := store.ReviewSource{Path: "policy/other\n" + strconv.Itoa(rule.Version) + "\npolicy/rule", Version: rule.Version}
		assert.NotEqual(t, c.Digest, store.ReviewDigest([]store.ReviewSource{joined}), "a path that carries another two")

		// The mark carries the digest; the store reads the note's sources again and digests them: a mismatch is
		// the conflict and nothing is written — one source alone is refused too, for a candidate is marked whole.
		leave := func(digest string) error {
			return r.SetReviewMark(ctx, &store.ReviewMark{BundleID: b.ID, Path: "notes/summary", Version: c.Version, Mark: store.ReviewMarkConfirmed,
				Digest: digest, MarkedBy: "admin:ada", MarkedAt: at}, store.AuditRow{Actor: "admin:ada", Action: store.ActionReviewSeen})
		}
		require.ErrorIs(t, leave(store.ReviewDigest(want[:1])), store.ErrVersionConflict, "a truncated set is never marked")
		require.ErrorIs(t, leave(c.Digest[:63]+"0"), store.ErrVersionConflict, "a digest of another shape")
		assert.Empty(t, reviewAuditRows(t, r), "a refused mark writes no row")
		require.NoError(t, leave(c.Digest))
		standing, counts, err := r.ReviewMarkedStanding(ctx, b.ID, "", 50)
		require.NoError(t, err)
		require.Len(t, standing, 1)
		assert.Equal(t, want, standing[0].Sources, "the row keeps the sources the store read, whole")
		assert.Equal(t, c.Digest, standing[0].Digest)
		assert.Equal(t, store.ReviewCounts{Open: 0, Standing: 1}, counts)
	})
}

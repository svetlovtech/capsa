package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// ReadsWeekly is the suite of the record of the weeks, through the store: a read writes its own week's row — two
// reads of one concept in a week sum, a read in another week makes another row, a delta of nothing makes no row —,
// the growth over the rows in its order taken before the bound, a Task and a concept in the trash in no row, the
// record's first week, and the prune of the ninth week. Every row is seeded before the first subtest, and no
// subtest leans on another's: each stands alone under -run. The clock is the test's — a Monday, and the Mondays
// around it.
func ReadsWeekly(t *testing.T, newStore Factory) {
	t.Helper()
	ctx := t.Context()
	r := newStore(t)
	ops := seedBundle(t, r, "ops")
	beta := seedBundle(t, r, "beta")
	note := func(b *store.Bundle, path string) int64 {
		return seedFull(t, r, b, &conceptSpec{path: path, typ: typeNote, content: "the body of " + path})
	}
	a, b := note(ops, "a"), note(ops, "b")
	c := note(beta, "c")
	d, e, f, g := note(ops, "d"), note(ops, "e"), note(ops, "f"), note(ops, "g")
	p, q := note(ops, "p"), note(ops, "q")
	task := seedFull(t, r, ops, &conceptSpec{path: "run/errand", typ: "Task", status: "open", content: "---\ntype: Task\n---\nthe errand\n"})
	monday := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	// week(n) is the n-th Monday after the first: week(-1) the Monday before it.
	week := func(n int) time.Time { return monday.AddDate(0, 0, 7*n) }
	grow := func(w time.Time, deltas ...store.ReadDelta) {
		t.Helper()
		require.NoError(t, r.GrowReads(ctx, deltas, w))
	}
	// growth asks the store as the service does: the last closed week against the week before, at most limit rows.
	growth := func(repo store.Store, last, before time.Time, minReads, limit int, bundles []string) (map[string]store.WeekReads, store.WeeksStanding) {
		t.Helper()
		rows, stood, err := repo.ReadsGrowth(ctx, last, before, minReads, limit, bundles)
		require.NoError(t, err)
		by := map[string]store.WeekReads{}
		for _, w := range rows {
			by[w.Path] = w
		}
		return by, stood
	}
	paths := func(repo store.Store, last, before time.Time, minReads, limit int, bundles []string) []string {
		t.Helper()
		rows, _, err := repo.ReadsGrowth(ctx, last, before, minReads, limit, bundles)
		require.NoError(t, err)
		return readPathsOfWeekly(rows)
	}
	// growIn writes one delta of a week to a store of a subtest's own, as grow does to the record's.
	growIn := func(repo store.Store, w time.Time, d store.ReadDelta) {
		t.Helper()
		require.NoError(t, repo.GrowReads(ctx, []store.ReadDelta{d}, w))
	}
	// keysOf asks the growth over every bundle and names each row by the slug of its bundle — of its id, in names —
	// and its path.
	keysOf := func(last, before time.Time, minReads, limit int, names map[string]string) []string {
		t.Helper()
		rows, _, err := r.ReadsGrowth(ctx, last, before, minReads, limit, nil)
		require.NoError(t, err)
		out := make([]string, len(rows))
		for i, w := range rows {
			out[i] = names[w.BundleID] + "/" + w.Path
		}
		return out
	}

	// The record, each row written by the read that made it. Use in thousandths — an opening 1000, a show at its
	// weight. The week before: a 3000 in two reads; b 1500; c 1000; e 1000; p and q 1000. A delta of nothing and
	// an id that is no concept's make no row.
	grow(week(0), store.ReadDelta{ConceptID: a, Opened: 1})
	grow(week(0), store.ReadDelta{ConceptID: a, Opened: 1, ShownW: 1000}, store.ReadDelta{ConceptID: b, ShownVector: 3, ShownW: 1500},
		store.ReadDelta{ConceptID: c, Opened: 1}, store.ReadDelta{ConceptID: e, Opened: 1}, store.ReadDelta{ConceptID: f},
		store.ReadDelta{ConceptID: 1 << 40, Opened: 3})
	// The last closed week: a 2500 against 3000, e 2200 against 1000 — a greater ratio on fewer reads than a's —,
	// c 4000 against 1000, b 800 (under the bound), d 2100 first read here; the Task 5000, read here alone.
	grow(week(1), store.ReadDelta{ConceptID: a, Opened: 2, ShownW: 500}, store.ReadDelta{ConceptID: b, ShownW: 800},
		store.ReadDelta{ConceptID: c, Opened: 4}, store.ReadDelta{ConceptID: e, Opened: 2, ShownW: 200},
		store.ReadDelta{ConceptID: d, Opened: 2, ShownW: 100}, store.ReadDelta{ConceptID: task, Opened: 5},
		store.ReadDelta{ConceptID: f, Opened: 0})
	// Nine weeks, the record's bound: p and q are read in each.
	for i := range store.WeeksKept + 1 {
		grow(week(i), store.ReadDelta{ConceptID: p, Opened: 1}, store.ReadDelta{ConceptID: q, Opened: 1})
	}

	t.Run("nothing stands before the first read: no week, no first week, no row", func(t *testing.T) {
		by, stood := growth(newStore(t), week(1), week(0), 0, 10, nil)
		assert.Equal(t, store.WeeksStanding{}, stood)
		assert.Empty(t, by)
	})
	t.Run("one row, then three weeks of rows: the first week is that of the first read, and a row stands", func(t *testing.T) {
		s := newStore(t)
		own := seedBundle(t, s, "own")
		h := seedFull(t, s, own, &conceptSpec{path: "h", typ: typeNote, content: "the body of h"})
		growIn(s, week(2), store.ReadDelta{ConceptID: h, Opened: 1})
		_, stood := growth(s, week(3), week(2), 0, 10, nil)
		assert.Equal(t, store.WeeksStanding{First: week(2), Stands: true}, stood, "one row: the record began in its week")
		for _, w := range []time.Time{week(3), week(4)} {
			growIn(s, w, store.ReadDelta{ConceptID: h, Opened: 1})
			_, stood = growth(s, week(4), week(3), 0, 10, nil)
			assert.Equal(t, store.WeeksStanding{First: week(2), Stands: true}, stood, "three weeks of rows: the first is still the first read's")
		}
	})
	t.Run("a read writes its own week's row: two reads of one week sum, another week another row", func(t *testing.T) {
		by, stood := growth(r, week(1), week(0), 0, 100, nil)
		assert.Equal(t, store.WeeksStanding{First: week(0), Stands: true}, stood, "the record stands; its first week is the Monday they were first read on")
		// a was read less in the last closed week (2500 against 3000): in no row of the growth. Asked with the week before
		// not measured, its two reads of the first week sum.
		byFirst, _ := growth(r, week(0), week(-1), 0, 100, nil)
		assert.Equal(t, store.WeekReads{BundleID: ops.ID, Path: "a", Last: 3000}, byFirst["a"])
		assert.Equal(t, store.WeekBefore{Use: 1000, Stands: true}, by["c"].Before)
		assert.Equal(t, beta.ID, by["c"].BundleID)
	})
	t.Run("a delta of nothing makes no row, and an id that is no concept's", func(t *testing.T) {
		// The first week against the week before it, which is not measured: every document read in it is in the answer.
		by, _ := growth(r, week(0), week(-1), 0, 100, nil)
		assert.NotContains(t, by, "f")
		assert.Len(t, by, 6, "a, b, c, e, p and q were read in the first week; f, a delta of nothing, and the id that is no concept's are no row")
	})
	t.Run("the list's order over the rows: the new by their reads, then the ratios, the greatest first; among equals the reads, then the path", func(t *testing.T) {
		// d is new: 2100 stands over c's 4000. e's 2.2 on 2200 stands over a's — but a, read less than the week before
		// (2500 against 3000), is in no row; nor are p and q, read the same in both weeks, nor b, falling.
		assert.Equal(t, []string{"d", "c", "e"}, paths(r, week(1), week(0), 0, 100, nil))
	})
	t.Run("a document under the bound is in no row; a Task is left out before the limit", func(t *testing.T) {
		assert.Equal(t, []string{"d", "c", "e"}, paths(r, week(1), week(0), 2000, 10, nil),
			"b's 800 is under two thousand, and a's 2500 stand under its 3000: a document read less is in no row")
		// The Task's 5000 would be the first of ops were it a document: it is new, and read more than any of them.
		assert.Equal(t, []string{"d"}, paths(r, week(1), week(0), 2000, 1, []string{ops.ID}))
	})
	t.Run("the bundles' restriction is the statement's filter", func(t *testing.T) {
		assert.Equal(t, []string{"c"}, paths(r, week(1), week(0), 2000, 10, []string{beta.ID}))
		assert.Equal(t, []string{"d", "e"}, paths(r, week(1), week(0), 2000, 10, []string{ops.ID}))
	})
	t.Run("a week before the record's first is not measured: no row of it stands for any document", func(t *testing.T) {
		by, stood := growth(r, week(1), week(-1), 2000, 10, nil)
		assert.Equal(t, store.WeeksStanding{First: week(0), Stands: true}, stood)
		for _, path := range []string{"c", "a", "e", "d"} {
			assert.False(t, by[path].Before.Stands, path)
			assert.Zero(t, by[path].Before.Use, path)
		}
		assert.Equal(t, []string{"c", "a", "e", "d"}, paths(r, week(1), week(-1), 2000, 10, nil), "nothing measured: by their reads alone")
	})
	t.Run("the order is taken before the bound: a new document at five reads stands over five hundred established ones", func(t *testing.T) {
		many := seedBundle(t, r, "many")
		fresh := note(many, "fresh")
		deltas := make([]store.ReadDelta, 0, 500)
		for i := range 500 {
			id := note(many, fmt.Sprintf("doc-%03d", i))
			deltas = append(deltas, store.ReadDelta{ConceptID: id, Opened: 4})
		}
		// The week before: the five hundred were read four times each — established; the week after: ten times each,
		// and the new one five. The most read first would cut the new one off at five hundred.
		grow(week(2), deltas...)
		for i := range deltas {
			deltas[i] = store.ReadDelta{ConceptID: deltas[i].ConceptID, Opened: 10}
		}
		grow(week(3), deltas...)
		grow(week(3), store.ReadDelta{ConceptID: fresh, Opened: 5})
		got := paths(r, week(3), week(2), 5000, 500, []string{many.ID})
		require.Len(t, got, 500)
		assert.Equal(t, "fresh", got[0], "new at five reads: first, over five hundred at ten")
		assert.Equal(t, "doc-000", got[1])
	})
	t.Run("among equals the bundle's slug, then the path — never its id: the cut falls where the service's order cuts", func(t *testing.T) {
		// Eight bundles, two documents in each, equal in the class and the reads: the new at five. Their ids are the
		// store's own, in no order of the slugs: a statement ordering by them stands in the slugs' order once in
		// sixteen factorial runs.
		slugs := []string{"aid", "bay", "cod", "den", "elm", "fir", "gem", "hub"}
		names := map[string]string{}
		deltas := make([]store.ReadDelta, 0, 2*len(slugs))
		for _, slug := range slugs {
			b := seedBundle(t, r, slug)
			names[b.ID] = slug
			for _, path := range []string{"second", "first"} {
				deltas = append(deltas, store.ReadDelta{ConceptID: note(b, path), Opened: 5})
			}
		}
		grow(week(5), deltas...)
		assert.Equal(t, []string{"aid/first", "aid/second", "bay/first", "bay/second", "cod/first", "cod/second", "den/first", "den/second",
			"elm/first", "elm/second", "fir/first", "fir/second", "gem/first", "gem/second", "hub/first", "hub/second"}, keysOf(week(5), week(4), 5000, 20, names))
		// Six of the sixteen asked: the first three bundles' — a document of a later slug is not kept by an earlier id.
		assert.Equal(t, []string{"aid/first", "aid/second", "bay/first", "bay/second", "cod/first", "cod/second"}, keysOf(week(5), week(4), 5000, 6, names))
	})
	t.Run("a document read less than the week before is in no row, one read the same is in none either; a new one and a growing one are", func(t *testing.T) {
		// The list is of documents read MORE in the last closed week than in the one before: the statement filters so
		// before it is cut — a filter after the cut would let a declining document take a place of the twenty.
		s := newStore(t)
		own := seedBundle(t, s, "own")
		falling := seedFull(t, s, own, &conceptSpec{path: "falling", typ: typeNote, content: "the body of falling"})
		same := seedFull(t, s, own, &conceptSpec{path: "same", typ: typeNote, content: "the body of same"})
		growing := seedFull(t, s, own, &conceptSpec{path: "growing", typ: typeNote, content: "the body of growing"})
		fresh := seedFull(t, s, own, &conceptSpec{path: "fresh", typ: typeNote, content: "the body of fresh"})
		for _, d := range []store.ReadDelta{{ConceptID: falling, Opened: 10}, {ConceptID: same, Opened: 5}, {ConceptID: growing, Opened: 5}} {
			growIn(s, week(0), d)
		}
		for _, d := range []store.ReadDelta{{ConceptID: falling, Opened: 5}, {ConceptID: same, Opened: 5}, {ConceptID: growing, Opened: 6},
			{ConceptID: fresh, Opened: 5}} {
			growIn(s, week(1), d)
		}
		assert.Equal(t, []string{"fresh", "growing"}, paths(s, week(1), week(0), 0, 100, nil),
			"the new first by its reads, then the growing one; a falling and an equal document are in no row")
	})
	t.Run("a concept in the trash is in no row", func(t *testing.T) {
		_, err := r.TrashConcept(ctx, beta.ID, "c", store.WriteOptions{}, store.AuditRow{Actor: actorAnn, Action: store.ActionConceptDelete})
		require.NoError(t, err)
		assert.Equal(t, []string{"d", "e"}, paths(r, week(1), week(0), 2000, 10, nil))
	})
	t.Run("nine weeks: the oldest is pruned and the rest stand; a prune that runs again takes nothing", func(t *testing.T) {
		// p and q were read alike in every week: in no row of a list of documents read more — q one more in the ninth.
		grow(week(8), store.ReadDelta{ConceptID: q, Opened: 1})
		assert.Equal(t, []string{"q"}, paths(r, week(8), week(7), 0, 100, nil))
		_, stood := growth(r, week(8), week(7), 0, 100, nil)
		assert.Equal(t, store.WeeksStanding{First: week(0), Stands: true}, stood)
		gone, err := r.PruneReadsWeekly(ctx, week(1))
		require.NoError(t, err)
		assert.Equal(t, 6, gone, "the rows of the first week: a, b, c, e, p and q; c's among them — the trash takes nothing")
		_, stood = growth(r, week(8), week(7), 0, 100, nil)
		assert.Equal(t, store.WeeksStanding{First: week(1), Stands: true}, stood, "the record's first week is the second now")
		_, stood = growth(r, week(1), week(0), 0, 100, nil)
		assert.Equal(t, store.WeeksStanding{First: week(1), Stands: true}, stood, "the first week is gone")
		gone, err = r.PruneReadsWeekly(ctx, week(1))
		require.NoError(t, err)
		assert.Zero(t, gone)
	})
	t.Run("a document in the trash through a week has no reads that week: its old openings are not the week's", func(t *testing.T) {
		// A hundred openings the week before the record's first week; then the trash, a week with no read, and back.
		grow(week(-1), store.ReadDelta{ConceptID: g, Opened: 100})
		_, err := r.TrashConcept(ctx, ops.ID, "g", store.WriteOptions{}, store.AuditRow{Actor: actorAnn, Action: store.ActionConceptDelete})
		require.NoError(t, err)
		back, err := r.RestoreConcept(ctx, ops.ID, "g", store.AuditRow{Actor: actorAnn, Action: store.ActionConceptRestore})
		require.NoError(t, err)
		grow(week(1), store.ReadDelta{ConceptID: back.ID, Opened: 5})
		by, _ := growth(r, week(1), week(0), 0, 100, nil)
		assert.Equal(t, store.WeekReads{BundleID: ops.ID, Path: "g", Last: 5000, Before: store.WeekBefore{}}, by["g"], "five in the week it came back, none the week before: new")
		by, _ = growth(r, week(0), week(-1), 0, 100, nil)
		assert.NotContains(t, by, "g", "in the trash through that week: in no row of it")
		by, _ = growth(r, week(-1), week(-2), 0, 100, nil)
		assert.Equal(t, int64(100000), by["g"].Last, "the hundred stand in their own week")
	})
	t.Run("a row of the week before that stands at nothing: the document is new, and the order divides by none", func(t *testing.T) {
		// A show with no weight writes a row whose use is zero. The statement classes such a document as new and
		// orders every row by a ratio against the week before: taken by its own, that key divided by the zero and
		// the whole answer failed.
		s := newStore(t)
		own := seedBundle(t, s, "own")
		h := seedFull(t, s, own, &conceptSpec{path: "h", typ: typeNote, content: "the body of h"})
		growIn(s, week(0), store.ReadDelta{ConceptID: h, ShownWord: 1})
		growIn(s, week(1), store.ReadDelta{ConceptID: h, Opened: 5})
		by, stood := growth(s, week(1), week(0), 5000, 10, nil)
		assert.Equal(t, store.WeeksStanding{First: week(0), Stands: true}, stood)
		assert.Equal(t, store.WeekReads{BundleID: own.ID, Path: "h", Last: 5000, Before: store.WeekBefore{Stands: true}}, by["h"],
			"the row of the week before stands at nothing: new")
	})
}

// readPathsOfWeekly is the order the growth answered.
func readPathsOfWeekly(rows []store.WeekReads) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Path
	}
	return out
}

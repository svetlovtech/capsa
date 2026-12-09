package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// seqs are the audit rows' numbers from the counter on, in order: what a
// page of the whole log reads.
func seqs(t *testing.T, r *Repo) []int64 {
	t.Helper()
	rows, err := r.Rows(t.Context(), NewPage(helixdb.LabelAudit).After(auditSeqProp, 0).Asc(auditSeqProp).Limit(0).Props(auditSeqProp))
	require.NoError(t, err)
	out := make([]int64, len(rows))
	for i := range rows {
		out[i] = rows[i].Int64(auditSeqProp)
	}
	return out
}

// An audit row on its own is one transaction: the counter grown and the row
// written together, the first row making the counter at 1. A detail that is
// nil is an empty object.
func TestAnAuditRowIsItsOwnTransaction(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	before := time.Now()
	require.NoError(t, r.Audit(ctx, "", actorImport, "bundle.import", "", pathAMD, nil))

	head, err := r.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), head)
	counter, found, err := r.One(ctx, helixdb.LabelCounter, "name", helixdb.AuditCounter, "value")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(1), counter.Int64("value"))
	raw, _ := counter.Raw("value")
	assert.True(t, strings.HasSuffix(string(raw), ".0"), "an f64 from its first value: every seq one type (%s)", raw)

	entries, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, int64(1), entries[0].ID, "the row's id is its seq")
	assert.Equal(t, actorImport, entries[0].Actor)
	assert.Equal(t, "bundle.import", entries[0].Action)
	assert.Equal(t, pathAMD, entries[0].Path)
	assert.JSONEq(t, `{}`, string(entries[0].Detail))
	assert.WithinDuration(t, before, entries[0].CreatedAt, time.Second, "the server's clock")

	// With a bundle: the row carries its id and its slug, looked up.
	b := seedBundle(t, r, "kb")
	require.NoError(t, r.Audit(ctx, "tok-1", actorAnn, actionConceptPut, b.ID, pathNotesA, json.RawMessage(`{"changed":true,"version":2}`)))
	row, found, err := r.One(ctx, helixdb.LabelAudit, auditSeqProp, int64(2), "bundle", "bundle_id", "token_id", extraChanged, "path")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "kb", row.Str("bundle"))
	assert.Equal(t, b.ID, row.Str("bundle_id"))
	assert.Equal(t, "tok-1", row.Str("token_id"))
	assert.True(t, row.Bool(extraChanged))
	assert.Equal(t, pathNotesA, row.Str("path"))
	require.NoError(t, row.Err())

	// A bundle that is gone names itself in the detail.
	require.NoError(t, r.Audit(ctx, "", ScopeAdmin, "bundle.delete", "00000000-0000-0000-0000-00000000dead", "", json.RawMessage(`{"slug":"old"}`)))
	changes, _, err := r.Changes(ctx, 2, 10, nil)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, Change{Cursor: 3, At: changes[0].At, Kind: "bundle.delete", Actor: ScopeAdmin, Bundle: pathOld}, changes[0])
}

// A row inside a write: the counter is grown under the lane, the row is the
// last entry, and the first row makes the counter. A refused lane writes no
// row and makes no counter.
func TestARowInsideAWrite(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")

	// The first write: no counter yet — the row makes it, at 1.
	w := newWrite("put")
	w.Lookup("c", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/a"))
	w.Create("n", "c", helixdb.LabelConcept, helix.Props{helix.Prop(conceptKeyProp, helix.ExprVal("kb/a")), helix.Prop(extraVersion, helix.ExprVal(int64(1)))})
	w.CounterIf("n", helixdb.AuditCounter)
	w.AuditIf("n", AuditRow{Actor: actorAnn, Action: actionConceptPut}, b, "a", map[string]any{extraChanged: true, extraVersion: 1})
	ans := mustSend(t, r, w)
	assert.True(t, ans.Has("n"))
	assert.False(t, ans.Has("_row"), "the lane of the grown counter: there was none")
	assert.True(t, ans.Has("_first"), "the first row, from the counter it made")
	assert.Equal(t, []int64{1}, seqs(t, r))

	// The second write: the counter is grown, the row takes its new value.
	w = newWrite("put")
	w.Lookup("c", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/b"))
	w.Create("n", "c", helixdb.LabelConcept, helix.Props{helix.Prop(conceptKeyProp, helix.ExprVal("kb/b")), helix.Prop(extraVersion, helix.ExprVal(int64(1)))})
	w.CounterIf("n", helixdb.AuditCounter)
	w.AuditIf("n", AuditRow{Actor: actorAnn, Action: actionConceptPut}, b, "b", map[string]any{extraChanged: true, extraVersion: 1})
	ans = mustSend(t, r, w)
	assert.True(t, ans.Has("_row"))
	assert.False(t, ans.Has("_first"))
	assert.Equal(t, []int64{1, 2}, seqs(t, r))

	// Two rows in one request: consecutive. (The two actions are of a past
	// build — names the feed still reads — used here as any two names.)
	w = newWrite(textTwo)
	w.Lookup("c", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/c"))
	w.Create("n", "c", helixdb.LabelConcept, helix.Props{helix.Prop(conceptKeyProp, helix.ExprVal("kb/c")), helix.Prop(extraVersion, helix.ExprVal(int64(1)))})
	w.CounterIf("n", helixdb.AuditCounter)
	w.AuditIf("n", AuditRow{Actor: actorAnn, Action: actionSkillReplaceFiles}, b, "c", map[string]any{extraChanged: true})
	w.CounterIf("n", helixdb.AuditCounter)
	w.AuditIf("n", AuditRow{Actor: actorAnn, Action: actionSkillPut}, b, "c", map[string]any{extraChanged: true, extraVersion: 1})
	ans = mustSend(t, r, w)
	assert.True(t, ans.Has("_row"))
	assert.True(t, ans.Has("_row2"))
	assert.Equal(t, []int64{1, 2, 3, 4}, seqs(t, r), "the second row reads the counter the first grew, in one request")
	entries, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, actionSkillPut, entries[0].Action)
	assert.Equal(t, actionSkillReplaceFiles, entries[1].Action)

	// A refused lane: no row, and on a fresh graph no counter either.
	r2 := newRepo(t)
	w = newWrite("refused")
	w.Lookup("c", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/nowhere"))
	w.When("u", "c", Of("c"))
	w.CounterIf("u", helixdb.AuditCounter)
	w.AuditIf("u", AuditRow{Actor: actorAnn, Action: actionConceptPut}, b, pathNowhere, nil)
	ans = mustSend(t, r2, w)
	assert.False(t, ans.Has("u"))
	assert.False(t, ans.Has("_row"))
	assert.False(t, ans.Has("_first"))
	assert.Zero(t, countNodes(ctx, t, r2, helixdb.LabelAudit))
	assert.Zero(t, countNodes(ctx, t, r2, helixdb.LabelCounter), "not even the counter was made")
	head, err := r2.AuditHead(ctx)
	require.NoError(t, err)
	assert.Zero(t, head)
}

// WriteAudit is a concept write's row on its own: the detail carries what
// the concept write adds — created, changed, the version after the write
// and the content hash — beside the caller's own.
func TestWriteAuditCarriesTheConceptDetail(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := &Concept{ID: 7, BundleID: b.ID, Path: pathNotesA, ContentHash: "h1"}
	res := UpsertConceptResult{ID: 7, Changed: true, Created: true, Version: 1}
	require.NoError(t, r.WriteAudit(ctx, AuditRow{TokenID: tokenTok, Actor: actorAnn, Action: actionConceptPut, Extra: map[string]any{chunkHeadingProp: "N"}}, c, res))

	entries, err := r.RecentAudit(ctx, 1)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.JSONEq(t, `{"created":true,"changed":true,"version":1,"hash":"h1","heading":"N"}`, string(entries[0].Detail))
	changes, _, err := r.Changes(ctx, 0, 10, nil)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, Change{Cursor: 1, At: changes[0].At, Kind: actionConceptPut, Actor: actorAnn, TokenID: tokenTok, Bundle: "kb", Path: pathNotesA, Version: 1}, changes[0])
}

// Eight writers, twenty-five rows each, through the sender's retry: every
// write lands with its row, the numbers are distinct, and the set is
// gapless 1…200 — the counter is the order, whatever the interleaving.
func TestTheAuditSequenceSurvivesEightWriters(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	const writers, each = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	start := make(chan struct{})
	began := time.Now()
	for w := range writers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			<-start
			for i := range each {
				_, err := r.CreateToken(ctx, fmt.Sprintf("agent-%d-%d", w, i), fmt.Sprintf("hash-%d-%d", w, i), "mem_",
					[]string{ScopeRead}, nil, &AuditRow{Actor: actorAnn, Action: actionConceptPut, Extra: map[string]any{extraChanged: true}})
				if err != nil {
					errs <- err
				}
			}
		}(w)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	t.Logf("%d writes with their rows in %v", writers*each, time.Since(began))

	assert.Equal(t, int64(writers*each), countNodes(ctx, t, r, helixdb.LabelAudit))
	head, err := r.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(writers*each), head)
	got := seqs(t, r)
	require.Len(t, got, writers*each)
	for i, seq := range got {
		require.Equal(t, int64(i+1), seq, "distinct, and not one missing")
	}
}

// The change feed shows what changed the knowledge, oldest first, after an
// exclusive cursor; its head is the counter; a baseline at the head is
// empty; a row of a write that changed nothing is not a change, nor is a
// token's or a lint run's; a whole bundle's row has no path; the version
// comes from the detail; a token's restriction is a restriction.
func TestChangesIsTheFeed(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	alpha := seedBundle(t, r, "alpha")
	beta := seedBundle(t, r, "beta")

	// seq 1: a token's row is not a change.
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, "token.create", "", "agent", nil))
	// seq 2: a write that changed nothing is hidden.
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, pathNotesA, json.RawMessage(`{"changed":false,"version":1}`)))
	// seq 3.
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, pathNotesA, json.RawMessage(`{"changed":true,"version":2}`)))
	// seq 4: a whole bundle's row, its path a directory.
	require.NoError(t, r.Audit(ctx, "", actorImport, "bundle.import", beta.ID, "/dir", json.RawMessage(`{"concepts":3}`)))
	// seq 5: no `changed` at all — shown.
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, beta.ID, "notes/b", json.RawMessage(`{"version":1}`)))
	// seq 6: a lint run's summary is not a change.
	require.NoError(t, r.Audit(ctx, "", harnessCLI, "bundle.lint_fix", alpha.ID, "", json.RawMessage(`{"fixed":1}`)))
	// seq 7.
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptDelete, alpha.ID, "notes/old", json.RawMessage(`{"deleted":true,"version":4,"changed":true}`)))

	head, err := r.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(7), head)

	// The baseline at the head: nothing, and the head again.
	changes, at, err := r.Changes(ctx, head, 10, nil)
	require.NoError(t, err)
	assert.Empty(t, changes)
	assert.Equal(t, int64(7), at)
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, "notes/new", json.RawMessage(`{"changed":true,"version":1}`))) // seq 8: after the baseline
	changes, at, err = r.Changes(ctx, head, 10, nil)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, int64(8), changes[0].Cursor, "only what came after the baseline")
	assert.Equal(t, int64(8), at)

	// Pages, oldest first, with an exclusive cursor; limit+1 is the caller's.
	changes, at, err = r.Changes(ctx, 0, 3, nil)
	require.NoError(t, err)
	require.Len(t, changes, 3)
	assert.Equal(t, []int64{3, 4, 5}, cursors(changes))
	assert.Equal(t, []string{tokenTok, "", tokenTok}, []string{changes[0].TokenID, changes[1].TokenID, changes[2].TokenID},
		"a row names its token by the id beside the actor; a row that carries none answers none")
	assert.Equal(t, int64(8), at, "the head is read with the page, in one snapshot")
	assert.Equal(t, []string{tokenTok, "", tokenTok}, []string{changes[0].TokenID, changes[1].TokenID, changes[2].TokenID},
		"a row names its token by the id beside the actor; a row that carries none answers none")
	changes, _, err = r.Changes(ctx, 5, 10, nil)
	require.NoError(t, err)
	assert.Equal(t, []int64{7, 8}, cursors(changes))
	changes, _, err = r.Changes(ctx, 0, 1000, nil)
	require.NoError(t, err)
	require.Len(t, changes, 5)
	assert.Equal(t, []string{actionConceptPut, "bundle.import", actionConceptPut, actionConceptDelete, actionConceptPut}, kinds(changes))

	by := map[int64]Change{}
	for _, c := range changes {
		by[c.Cursor] = c
	}
	assert.Equal(t, pathNotesA, by[3].Path)
	assert.Equal(t, 2, by[3].Version, "the version after the change, from the detail")
	assert.Equal(t, "alpha", by[3].Bundle)
	assert.Equal(t, actorAnn, by[3].Actor)
	assert.Empty(t, by[4].Path, "a whole bundle's row shows no path")
	assert.Equal(t, "beta", by[4].Bundle)
	assert.Zero(t, by[4].Version, "a bundle-wide change has no version")
	assert.Equal(t, 1, by[5].Version, "a row without `changed` is a change, with its version")
	assert.Equal(t, 4, by[7].Version, "a delete's row carries the version it had")
	assert.Equal(t, actorImport, by[4].Actor)

	// The token's restriction: by the bundle's id, and a row of no bundle or
	// of another bundle never appears.
	for _, tc := range []struct {
		bundles []string
		want    []int64
	}{
		{[]string{alpha.ID}, []int64{3, 7, 8}},
		{[]string{beta.ID}, []int64{4, 5}},
		{[]string{alpha.ID, beta.ID}, []int64{3, 4, 5, 7, 8}},
		{[]string{"00000000-0000-0000-0000-000000000000"}, []int64{}},
	} {
		changes, _, err = r.Changes(ctx, 0, 1000, tc.bundles)
		require.NoError(t, err)
		require.Len(t, changes, len(tc.want), "restricted to %v", tc.bundles)
		assert.Equal(t, tc.want, cursors(changes), "restricted to %v", tc.bundles)
	}

	// The newest changes first — the console's first page: read backwards
	// under the filter itself, so beta's newest is shown although two rows
	// of alpha came after them in the log, and the head is still the whole
	// log's, where a poll resumes.
	recent, at, err := r.RecentChanges(ctx, 3, nil)
	require.NoError(t, err)
	assert.Equal(t, []int64{8, 7, 5}, cursors(recent), "newest first, cut to the limit on the engine")
	assert.Equal(t, int64(8), at, "the head is read with the page, in one snapshot")
	recent, at, err = r.RecentChanges(ctx, 3, []string{beta.ID})
	require.NoError(t, err)
	assert.Equal(t, []int64{5, 4}, cursors(recent), "the bundle's own newest, whatever came after them in the log")
	assert.Equal(t, int64(8), at, "and the head is the whole log's")
	recent, _, err = r.RecentChanges(ctx, 1, []string{alpha.ID})
	require.NoError(t, err)
	assert.Equal(t, []int64{8}, cursors(recent))
	recent, _, err = r.RecentChanges(ctx, 0, nil)
	require.NoError(t, err)
	assert.Empty(t, recent, "no limit asked: no rows")
	recent, _, err = r.RecentChanges(ctx, 3, []string{"00000000-0000-0000-0000-000000000000"})
	require.NoError(t, err)
	assert.Empty(t, recent)

	// The newest rows first, for the admin log.
	entries, err := r.RecentAudit(ctx, 2)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, int64(8), entries[0].ID)
	assert.Equal(t, int64(7), entries[1].ID)
	assert.Len(t, seqs(t, r), 8, "eight rows in all, the feed's five and the three it hides")
}

func cursors(changes []Change) []int64 {
	out := make([]int64, len(changes))
	for i, c := range changes {
		out[i] = c.Cursor
	}
	return out
}

func kinds(changes []Change) []string {
	out := make([]string, len(changes))
	for i, c := range changes {
		out[i] = c.Kind
	}
	return out
}

// The seventeen kinds the feed shows are one list, and two documents state
// the number in words (docs/mcp.md §6 and §6a): a kind added or removed
// fails this test, and moves the number in both.
func TestChangeActionsCount(t *testing.T) {
	require.Len(t, changeActions, 18)
	seen := make(map[string]bool, len(changeActions))
	for _, action := range changeActions {
		assert.False(t, seen[action], "%s is listed once", action)
		seen[action] = true
	}
	assert.Contains(t, seen, actionEpisodeConsolidate)
	for _, action := range bundleActions {
		assert.Contains(t, seen, action, "a whole bundle's action is a change too, with no path")
	}
}

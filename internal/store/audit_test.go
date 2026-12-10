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
// written together, the first row making the counter at 1 — read from the
// graph, the counter's node and the row's properties. What the store answers
// of a row is the suite's.
func TestAnAuditRowIsItsOwnTransaction(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	require.NoError(t, r.Audit(ctx, "", actorImport, "bundle.import", "", pathAMD, nil))

	counter, found, err := r.One(ctx, helixdb.LabelCounter, "name", helixdb.AuditCounter, "value")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(1), counter.Int64("value"))
	raw, _ := counter.Raw("value")
	assert.True(t, strings.HasSuffix(string(raw), ".0"), "an f64 from its first value: every seq one type (%s)", raw)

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
// write lands with its row — one node by the label — and the numbers read
// from the nodes are distinct, the set gapless 1…200. The counter is the
// order, whatever the interleaving. What the store answers is the suite's.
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
	got := seqs(t, r)
	require.Len(t, got, writers*each)
	for i, seq := range got {
		require.Equal(t, int64(i+1), seq, "distinct, and not one missing")
	}
}

// The log holds every row, the feed's and the three it hides: eight nodes
// by the label, for five changes. What the feed shows is the suite's.
func TestTheAuditLogHoldsTheRowsTheFeedHides(t *testing.T) {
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
	// seq 8.
	require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, "notes/new", json.RawMessage(`{"changed":true,"version":1}`)))

	assert.Len(t, seqs(t, r), 8, "eight rows in all, the feed's five and the three it hides")
}

// The seventeen kinds the feed shows are one list, and two documents state
// the number in words (docs/mcp.md §6 and §6a): a kind added or removed
// fails this test, and moves the number in both.
func TestChangeActionsCount(t *testing.T) {
	require.Len(t, changeActions, 17)
	seen := make(map[string]bool, len(changeActions))
	for _, action := range changeActions {
		assert.False(t, seen[action], "%s is listed once", action)
		seen[action] = true
	}
	for _, action := range bundleActions {
		assert.Contains(t, seen, action, "a whole bundle's action is a change too, with no path")
	}
}

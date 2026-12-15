package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The questions and the texts below are invented for this test: no logged search of any base was read.

// loggedSearch writes one search to the query log and answers its id.
func loggedSearch(t *testing.T, f serviceFixture, bundleID, tool, query, mode string) int64 {
	t.Helper()
	require.NoError(t, f.repo.QueryLog(t.Context(), "tok-agent", tool, query, bundleID, mode, 12*time.Millisecond, 0, nil, nil, nil))
	entries, err := f.svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	for i := range entries {
		if entries[i].Query == query {
			return entries[i].ID
		}
	}
	t.Fatalf("the search is not logged")
	return 0
}

// evalWorld is a base with one file of two sections, a second base with one, and three logged searches: one of
// the first base, one of every base, one of the second. The administrator's token reaches both bases.
type evalWorld struct {
	serviceFixture
	admin            *store.Token
	kb, other        *store.Bundle
	inKB, every, out int64
}

func newEvalWorld(t *testing.T) evalWorld {
	t.Helper()
	f := newServiceFixture(t)
	ctx := t.Context()
	admin := &store.Token{ID: "tok-admin", Name: "admin", Scopes: []string{store.ScopeAdmin}}
	_, _, err := f.svc.PutConcept(ctx, admin, f.slug, "kettle/care", "---\ntype: Note\n---\n# Care\n\nRinse it weekly.\n\n## Descaling\n\nVinegar, then a rinse.\n")
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(ctx, admin, "other", "hr/forms", "---\ntype: Note\n---\n# Forms\n\nAsk the office.\n")
	require.NoError(t, err)
	other, err := f.svc.bundle(ctx, "other")
	require.NoError(t, err)
	return evalWorld{serviceFixture: f, admin: admin, kb: f.base(t), other: other,
		inKB:  loggedSearch(t, f, f.base(t).ID, "memory_search", "where is the kettle descaled", "hybrid"),
		every: loggedSearch(t, f, "", "memory_search", "who signs the offboarding form", "hybrid"),
		out:   loggedSearch(t, f, other.ID, "memory_search", "when is the alarm tested", "fts")}
}

func TestKeepEvalCaseReadsTheQuestionFromTheLog(t *testing.T) {
	w := newEvalWorld(t)
	f, admin, kb := w.serviceFixture, w.admin, w.kb
	ctx := t.Context()
	const question = "where is the kettle descaled"

	view, created, err := f.svc.KeepEvalCase(ctx, admin, "admin:ada", w.inKB, "kettle/care.md", " descaling ")
	require.NoError(t, err)
	require.True(t, created)
	assert.Equal(t, EvalCaseView{ID: view.ID, Bundle: kb.Slug, Query: question, Tool: "memory_search", Mode: "hybrid", Path: "kettle/care", Section: "Descaling",
		FromEntry: w.inKB, KeptBy: "admin:ada", KeptAt: view.KeptAt, Result: store.EvalCaseUnrun}, *view, "the question, the tool and the mode are the entry's; the section is the file's, as it is written")
	assert.WithinDuration(t, time.Now(), view.KeptAt, time.Minute)

	// The same save again: the case that stands, and nothing written.
	again, created, err := f.svc.KeepEvalCase(ctx, admin, "user:bob", w.inKB, "kettle/care", "Descaling")
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, view, again)

	cases, err := f.svc.EvalCases(ctx, admin, kb.Slug)
	require.NoError(t, err)
	require.Len(t, cases, 1)
	assert.Equal(t, *view, cases[0])
	var kept int
	entries, err := f.repo.AuditAfter(ctx, 0, 20)
	require.NoError(t, err)
	for i := range entries {
		if entries[i].Action != store.ActionEvalCaseKeep {
			continue
		}
		kept++
		assert.Equal(t, "admin:ada", entries[i].Actor)
		assert.Equal(t, "kettle/care", entries[i].Path)
		assert.Equal(t, float64(w.inKB), entryDetail(t, entries[i].Detail)["entry"], "the detail names the logged search, never its text")
		assert.NotContains(t, string(entries[i].Detail), question)
	}
	assert.Equal(t, 1, kept, "a repeated save writes no audit row")

	// A search of every base names none: refused, and nothing is written.
	_, _, err = f.svc.KeepEvalCase(ctx, admin, "admin:ada", w.every, "kettle/care", "")
	assert.ErrorIs(t, err, ErrEvalCaseNoBase)
	assert.NotContains(t, err.Error(), "who signs the offboarding form", "a question never reaches an error")
	// To a token given some bases the same entry is as unknown as an id no row has: it learns that no
	// search of every base stands, as it learns it of no search of one base outside its reach.
	member := &store.Token{ID: "tok-member", Name: "member", Scopes: []string{store.ScopeAdmin}, BundleIDs: []string{kb.ID}}
	_, _, err = f.svc.KeepEvalCase(ctx, member, "api:member", w.every, "kettle/care", "")
	assert.ErrorIs(t, err, store.ErrNotFound, "an entry of every base is not found for a restricted token")
	_, _, err = f.svc.KeepEvalCase(ctx, member, "api:member", w.every+100, "kettle/care", "")
	assert.ErrorIs(t, err, store.ErrNotFound, "as an id no row has")

	// An entry no row has.
	_, _, err = f.svc.KeepEvalCase(ctx, admin, "admin:ada", w.every+100, "kettle/care", "")
	assert.ErrorIs(t, err, store.ErrNotFound)

	// A file the base does not hold, and a heading the file does not have.
	_, _, err = f.svc.KeepEvalCase(ctx, admin, "admin:ada", w.inKB, "kettle/repair", "")
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, _, err = f.svc.KeepEvalCase(ctx, admin, "admin:ada", w.inKB, "kettle/care", "Warranty")
	assert.ErrorIs(t, err, ErrSectionNotFound)
	cases, err = f.svc.EvalCases(ctx, admin, kb.Slug)
	require.NoError(t, err)
	assert.Len(t, cases, 1, "a refused keep writes nothing")

	// The whole file is the answer when no section is named.
	whole, created, err := f.svc.KeepEvalCase(ctx, admin, "admin:ada", w.inKB, "kettle/care", "")
	require.NoError(t, err)
	assert.True(t, created)
	assert.Empty(t, whole.Section)
	assert.Equal(t, question, whole.Query)
}

func TestEvalCasesAreScopedToTheirBase(t *testing.T) {
	w := newEvalWorld(t)
	f, admin, kb, other := w.serviceFixture, w.admin, w.kb, w.other
	ctx := t.Context()

	kept, _, err := f.svc.KeepEvalCase(ctx, admin, "admin:ada", w.out, "hr/forms", "")
	require.NoError(t, err)
	// A token given the first base alone: the second's entry, list and case are as unknown.
	member := &store.Token{ID: "tok-member", Name: "member", Scopes: []string{store.ScopeAdmin}, BundleIDs: []string{kb.ID}}
	_, _, err = f.svc.KeepEvalCase(ctx, member, "api:member", w.out, "hr/forms", "")
	assert.ErrorIs(t, err, ErrNoBundle, "an entry of another base is refused")
	assert.NotContains(t, err.Error(), other.Slug, "the token learns no slug it was not given")
	_, err = f.svc.EvalCases(ctx, member, other.Slug)
	assert.ErrorIs(t, err, ErrNoBundle)
	assert.ErrorIs(t, f.svc.DropEvalCase(ctx, member, "api:member", kept.ID), ErrNoBundle)
	assert.ErrorIs(t, f.svc.EvalTarget(ctx, member, other.Slug, "hr/forms", ""), ErrNoBundle)
	cases, err := f.svc.EvalCases(ctx, member, kb.Slug)
	require.NoError(t, err)
	assert.Empty(t, cases, "the first base holds no case yet")
	_, err = f.svc.EvalCases(ctx, admin, "no-such-base")
	assert.ErrorIs(t, err, ErrNoBundle, "an unknown base")

	// The administrator drops it; it is gone, with its audit row.
	require.NoError(t, f.svc.DropEvalCase(ctx, admin, "admin:ada", kept.ID))
	cases, err = f.svc.EvalCases(ctx, admin, other.Slug)
	require.NoError(t, err)
	assert.Empty(t, cases)
	assert.ErrorIs(t, f.svc.DropEvalCase(ctx, admin, "admin:ada", kept.ID), store.ErrNotFound, "not dropped twice")
	entries, err := f.repo.AuditAfter(ctx, 0, 20)
	require.NoError(t, err)
	var drops int
	for i := range entries {
		if entries[i].Action != store.ActionEvalCaseDrop {
			continue
		}
		drops++
		assert.Equal(t, float64(kept.ID), entryDetail(t, entries[i].Detail)["case"])
	}
	assert.Equal(t, 1, drops)
}

func TestRecordEvalCasesAnswersTheRegressed(t *testing.T) {
	w := newEvalWorld(t)
	f, admin, kb := w.serviceFixture, w.admin, w.kb
	ctx := t.Context()
	one, _, err := f.svc.KeepEvalCase(ctx, admin, "admin:ada", w.inKB, "kettle/care", "Descaling")
	require.NoError(t, err)
	two, _, err := f.svc.KeepEvalCase(ctx, admin, "admin:ada", w.inKB, "kettle/care", "")
	require.NoError(t, err)

	at := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	// A file gone from the base is a target missing, not a failure: the run says so, and the record takes it.
	require.NoError(t, f.svc.EvalTarget(ctx, admin, kb.Slug, "kettle/care", "Descaling"))
	assert.ErrorIs(t, f.svc.EvalTarget(ctx, admin, kb.Slug, "kettle/care", "Warranty"), ErrSectionNotFound)
	assert.ErrorIs(t, f.svc.EvalTarget(ctx, admin, kb.Slug, "kettle/gone", ""), store.ErrNotFound)

	regressed, err := f.svc.RecordEvalCases(ctx, admin, kb.Slug, []store.EvalCaseResultWrite{
		{ID: one.ID, Result: store.EvalCaseSolved}, {ID: two.ID, Result: store.EvalCaseSolved}}, at)
	require.NoError(t, err)
	assert.Empty(t, regressed, "solved now and never solved before: no regression")

	// The answer is the write's own ids — read in no second statement, so a case dropped before the report
	// is made is still a regression of the run — and a target gone is no regression.
	regressed, err = f.svc.RecordEvalCases(ctx, admin, kb.Slug, []store.EvalCaseResultWrite{
		{ID: one.ID, Result: store.EvalCaseTargetMissing}, {ID: two.ID, Result: store.EvalCaseNotSolved}}, at.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []int64{two.ID}, regressed)

	cases, err := f.svc.EvalCases(ctx, admin, kb.Slug)
	require.NoError(t, err)
	require.Len(t, cases, 2)
	assert.Equal(t, store.EvalCaseTargetMissing, cases[0].Result)
	assert.False(t, cases[0].Regressed)
	assert.Equal(t, store.EvalCaseNotSolved, cases[1].Result)
	assert.True(t, cases[1].Regressed)
	require.NotNil(t, cases[1].ResultAt)
	assert.True(t, at.Add(time.Hour).Equal(*cases[1].ResultAt))

	// A result of no kind is refused: nothing is written.
	_, err = f.svc.RecordEvalCases(ctx, admin, kb.Slug, []store.EvalCaseResultWrite{{ID: one.ID, Result: "fine"}}, at.Add(2*time.Hour))
	require.Error(t, err)
	_, err = f.svc.RecordEvalCases(ctx, admin, "no-such-base", nil, at)
	assert.ErrorIs(t, err, ErrNoBundle)
	regressed, err = f.svc.RecordEvalCases(ctx, admin, kb.Slug, nil, at)
	require.NoError(t, err)
	assert.NotNil(t, regressed, "the answer is never nil")
}

// entryDetail is an audit row's detail as a map.
func entryDetail(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal(raw, &out), "the detail is identifiers alone: %s", strings.TrimSpace(string(raw)))
	return out
}

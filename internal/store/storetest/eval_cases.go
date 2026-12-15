package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The questions of the cases below are invented for this suite: no logged search of any base was read.

// keepCase writes a case of a base through the store, as an editor's save does, and returns what stood.
func keepCase(t *testing.T, r store.Store, b *store.Bundle, query, tool, mode, path, section string, entry int64, by string, at time.Time) (*store.EvalCase, bool) {
	t.Helper()
	standing, created, err := r.KeepEvalCase(t.Context(), &store.EvalCase{BundleID: b.ID, Query: query, Tool: tool, Mode: mode, Path: path, Section: section, FromEntry: entry, KeptBy: by, KeptAt: at},
		store.AuditRow{Actor: by, Action: store.ActionEvalCaseKeep})
	require.NoError(t, err)
	return standing, created
}

// dropCase drops a case as it was read.
func dropCase(t *testing.T, r store.Store, c *store.EvalCase, by string) error {
	t.Helper()
	if err := r.DropEvalCase(t.Context(), c, store.AuditRow{Actor: by, Action: store.ActionEvalCaseDrop}); err != nil {
		return fmt.Errorf("drop the case: %w", err)
	}
	return nil
}

// EvalCases is the suite of the reviewed set through the store: a case is written with its audit row in one
// transaction, a repeated save is the same case, the list is by base under the restriction, a case is dropped
// with its audit row, and a run's results are written on the rows.
func EvalCases(t *testing.T, newStore Factory) {
	t.Helper()
	at := time.Date(2026, 12, 15, 2, 0, 0, 0, time.UTC)

	t.Run("a case stands as written, its audit row with it", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		cases, err := r.EvalCases(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, cases, "no case stands until a hand keeps one")

		c, created := keepCase(t, r, b, "where is the kettle descaled", "memory_search", "hybrid", "kettle/care", "Descaling", 7, "admin:ada", at)
		require.True(t, created)
		assert.Equal(t, &store.EvalCase{ID: c.ID, BundleID: b.ID, Query: "where is the kettle descaled", Tool: "memory_search", Mode: "hybrid", Path: "kettle/care", Section: "Descaling",
			FromEntry: 7, KeptBy: "admin:ada", KeptAt: at, Result: store.EvalCaseUnrun}, c, "no result until a run answers it")

		got, err := r.EvalCase(ctx, []string{b.ID}, c.ID)
		require.NoError(t, err)
		assert.Equal(t, c, got)
		cases, err = r.EvalCases(ctx, []string{b.ID})
		require.NoError(t, err)
		require.Len(t, cases, 1)
		assert.Equal(t, *c, cases[0])
		cases, err = r.EvalCases(ctx, nil)
		require.NoError(t, err)
		assert.Len(t, cases, 1, "no restriction: every base's cases")

		entries, err := r.AuditAfter(ctx, 0, 10)
		require.NoError(t, err)
		require.Len(t, entries, 1, "the keeping alone writes a row")
		assert.Equal(t, store.ActionEvalCaseKeep, entries[0].Action)
		assert.Equal(t, "admin:ada", entries[0].Actor)
		assert.Equal(t, "kettle/care", entries[0].Path, "the row's path is the intended file's")
		assert.JSONEq(t, fmt.Sprintf(`{"case":%d,"entry":7,"section":"Descaling"}`, c.ID), string(entries[0].Detail), "identifiers alone: never a question")
	})

	t.Run("a repeated save is the same case", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		first, created := keepCase(t, r, b, "who signs the offboarding form", "memory_search", "hybrid", "hr/offboarding", "Signatures", 11, "admin:ada", at)
		require.True(t, created)
		again, created := keepCase(t, r, b, "who signs the offboarding form", "memory_search", "hybrid", "hr/offboarding", "Signatures", 99, "user:bob", at.Add(time.Hour))
		assert.False(t, created, "the same base, question, tool, mode, file and section: the case that stands")
		assert.Equal(t, first.ID, again.ID)
		assert.Equal(t, int64(11), again.FromEntry, "nothing of the second save is written")
		assert.Equal(t, "admin:ada", again.KeptBy)

		// Another section, or another file, is another case.
		_, created = keepCase(t, r, b, "who signs the offboarding form", "memory_search", "hybrid", "hr/offboarding", "", 11, "admin:ada", at)
		assert.True(t, created)
		_, created = keepCase(t, r, b, "who signs the offboarding form", "memory_search", "hybrid", "hr/forms", "Signatures", 11, "admin:ada", at)
		assert.True(t, created)
		// Another mode, or another tool, is another case.
		_, created = keepCase(t, r, b, "who signs the offboarding form", "memory_search", "vector", "hr/offboarding", "Signatures", 11, "admin:ada", at)
		assert.True(t, created)
		_, created = keepCase(t, r, b, "who signs the offboarding form", "memory_grep", "hybrid", "hr/offboarding", "Signatures", 11, "admin:ada", at)
		assert.True(t, created)

		cases, err := r.EvalCases(ctx, []string{b.ID})
		require.NoError(t, err)
		assert.Len(t, cases, 5)
		entries, err := r.AuditAfter(ctx, 0, 10)
		require.NoError(t, err)
		assert.Len(t, entries, 5, "a repeated save writes no audit row")
	})

	t.Run("the list is by base, and the restriction holds", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb, other := seedBundle(t, r, "kb"), seedBundle(t, r, "other")
		inKB, _ := keepCase(t, r, kb, "who signs the offboarding form", "memory_search", "hybrid", "hr/offboarding", "", 11, "admin:ada", at)
		inOther, _ := keepCase(t, r, other, "who signs the offboarding form", "memory_search", "hybrid", "hr/forms", "", 11, "admin:ada", at)

		cases, err := r.EvalCases(ctx, []string{kb.ID})
		require.NoError(t, err)
		require.Len(t, cases, 1)
		assert.Equal(t, inKB.ID, cases[0].ID, "a case is scoped to its base")
		cases, err = r.EvalCases(ctx, []string{kb.ID, other.ID})
		require.NoError(t, err)
		assert.Len(t, cases, 2)
		cases, err = r.EvalCases(ctx, []string{"no-such-base"})
		require.NoError(t, err)
		assert.Empty(t, cases, "an empty answer is an empty list")

		_, err = r.EvalCase(ctx, []string{other.ID}, inKB.ID)
		assert.ErrorIs(t, err, store.ErrNotFound, "a case of another base is as unknown, under a restriction")
		got, err := r.EvalCase(ctx, []string{other.ID}, inOther.ID)
		require.NoError(t, err)
		assert.Equal(t, inOther.ID, got.ID)
		_, err = r.EvalCase(ctx, []string{kb.ID}, inOther.ID+100)
		assert.ErrorIs(t, err, store.ErrNotFound)
	})

	t.Run("a case is dropped, its audit row with it", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		c, _ := keepCase(t, r, b, "which form signs an offboarding", "memory_search", "hybrid", "hr/offboarding", "Signatures", 11, "admin:ada", at)

		require.NoError(t, dropCase(t, r, c, "user:bob"))
		_, err := r.EvalCase(ctx, []string{b.ID}, c.ID)
		assert.ErrorIs(t, err, store.ErrNotFound)
		assert.ErrorIs(t, dropCase(t, r, c, "user:bob"), store.ErrNotFound, "a case gone is not dropped twice")

		entries, err := r.AuditAfter(ctx, 0, 10)
		require.NoError(t, err)
		require.Len(t, entries, 2)
		assert.Equal(t, store.ActionEvalCaseDrop, entries[1].Action)
		assert.Equal(t, "user:bob", entries[1].Actor)
		assert.Equal(t, "hr/offboarding", entries[1].Path)
		assert.JSONEq(t, fmt.Sprintf(`{"case":%d,"entry":11,"section":"Signatures"}`, c.ID), string(entries[1].Detail))
	})

	t.Run("a write whose audit row cannot be written stores nothing", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		_, _, err := r.KeepEvalCase(ctx, &store.EvalCase{BundleID: b.ID, Query: "who signs the offboarding form", Tool: "memory_search", Mode: "hybrid", Path: "hr/forms", KeptBy: "admin:ada", KeptAt: at},
			store.AuditRow{Actor: "admin:ada", Action: store.ActionEvalCaseKeep, Extra: map[string]any{"broken": make(chan int)}})
		require.Error(t, err)

		cases, err := r.EvalCases(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, cases, "the row went back with its audit row")
		entries, err := r.AuditAfter(ctx, 0, 10)
		require.NoError(t, err)
		assert.Empty(t, entries)
	})

	t.Run("a run writes its results on the rows and answers the regressed", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b, other := seedBundle(t, r, "kb"), seedBundle(t, r, "other")
		one, _ := keepCase(t, r, b, "where is the kettle descaled", "memory_search", "hybrid", "kettle/care", "", 7, "admin:ada", at)
		two, _ := keepCase(t, r, b, "who signs the offboarding form", "memory_search", "hybrid", "hr/forms", "", 11, "admin:ada", at)
		three, _ := keepCase(t, r, b, "when is the alarm tested", "memory_search", "hybrid", "office/alarm", "", 15, "admin:ada", at)
		foreign, _ := keepCase(t, r, other, "when is the alarm tested", "memory_search", "hybrid", "office/alarm", "", 15, "admin:ada", at)

		// A result no kind names — unrun among them — is refused before anything is written.
		for _, kind := range []store.EvalCaseResult{"fine", store.EvalCaseUnrun} {
			_, err := r.SetEvalCaseResults(ctx, b.ID, []store.EvalCaseResultWrite{{ID: one.ID, Result: kind}}, at)
			require.Error(t, err, "a result of %q", kind)
		}
		got, err := r.EvalCase(ctx, []string{b.ID}, one.ID)
		require.NoError(t, err)
		assert.Equal(t, store.EvalCaseUnrun, got.Result)
		assert.Nil(t, got.ResultAt)

		// The first run solves every case: nothing regressed, for nothing was solved before.
		first := at.Add(time.Hour)
		regressed, err := r.SetEvalCaseResults(ctx, b.ID, []store.EvalCaseResultWrite{
			{ID: one.ID, Result: store.EvalCaseSolved}, {ID: two.ID, Result: store.EvalCaseSolved}, {ID: three.ID, Result: store.EvalCaseSolved},
			// A case of another base is left out, whatever its id.
			{ID: foreign.ID, Result: store.EvalCaseNotSolved},
		}, first)
		require.NoError(t, err)
		assert.Empty(t, regressed)
		got, err = r.EvalCase(ctx, []string{b.ID}, one.ID)
		require.NoError(t, err)
		require.NotNil(t, got.ResultAt)
		assert.Equal(t, store.EvalCaseSolved, got.Result)
		assert.True(t, first.Equal(*got.ResultAt))
		assert.False(t, got.Regressed)
		got, err = r.EvalCase(ctx, []string{other.ID}, foreign.ID)
		require.NoError(t, err)
		assert.Equal(t, store.EvalCaseUnrun, got.Result, "a run names one base")

		// The second run loses one case and loses a target: the first regressed, the second did not.
		second := first.Add(time.Hour)
		regressed, err = r.SetEvalCaseResults(ctx, b.ID, []store.EvalCaseResultWrite{
			{ID: one.ID, Result: store.EvalCaseNotSolved}, {ID: two.ID, Result: store.EvalCaseTargetMissing}, {ID: three.ID, Result: store.EvalCaseSolved},
		}, second)
		require.NoError(t, err)
		assert.Equal(t, []int64{one.ID}, regressed, "solved at the run before and not now; a target gone is no regression")
		cases, err := r.EvalCases(ctx, []string{b.ID})
		require.NoError(t, err)
		require.Len(t, cases, 3)
		assert.Equal(t, store.EvalCaseNotSolved, cases[0].Result)
		assert.True(t, cases[0].Regressed)
		assert.Equal(t, store.EvalCaseTargetMissing, cases[1].Result)
		assert.False(t, cases[1].Regressed)
		assert.Equal(t, store.EvalCaseSolved, cases[2].Result)
		assert.False(t, cases[2].Regressed)

		// The third run solves the lost case again — it is no longer regressed — and finds a target that is back
		// and not solved: the case was not solved at the run before, so it is no regression.
		regressed, err = r.SetEvalCaseResults(ctx, b.ID, []store.EvalCaseResultWrite{
			{ID: one.ID, Result: store.EvalCaseSolved}, {ID: two.ID, Result: store.EvalCaseNotSolved}, {ID: three.ID, Result: store.EvalCaseSolved},
		}, second.Add(time.Hour))
		require.NoError(t, err)
		assert.Empty(t, regressed, "regressed is solved at the run before and not now, whatever stood before that")
		cases, err = r.EvalCases(ctx, []string{b.ID})
		require.NoError(t, err)
		assert.False(t, cases[0].Regressed, "solved again")
		assert.False(t, cases[1].Regressed, "not solved at the run before: no regression")
		assert.Equal(t, store.EvalCaseNotSolved, cases[1].Result)

		// No results: nothing written.
		regressed, err = r.SetEvalCaseResults(ctx, b.ID, nil, second.Add(2*time.Hour))
		require.NoError(t, err)
		assert.Empty(t, regressed)
	})
	t.Run("a case is its base's, and a heading of any length is kept", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		// A heading longer than an index row takes stands in the key by its digest alone; the row keeps it as
		// it was written. The heading is a chain of digests: nothing in it repeats, so the index cannot make
		// it smaller.
		long := ""
		for h := sha256.Sum256([]byte("a heading")); len(long) < 4560; h = sha256.Sum256(h[:]) {
			long += hex.EncodeToString(h[:])
		}
		_, created := keepCase(t, r, b, "where is the kettle descaled", "memory_search", "hybrid", "kettle/care", long, 7, "admin:ada", at)
		assert.True(t, created)
		again, created := keepCase(t, r, b, "where is the kettle descaled", "memory_search", "hybrid", "kettle/care", long, 7, "admin:ada", at)
		assert.False(t, created, "the same case by its digests")
		assert.Equal(t, long, again.Section)
		other := seedBundle(t, r, "other")
		keepCase(t, r, other, "when is the alarm tested", "memory_search", "hybrid", "office/alarm", "", 15, "admin:ada", at)

		// A base deleted takes its cases with it.
		require.NoError(t, r.DeleteBundle(ctx, "kb", nil))
		cases, err := r.EvalCases(ctx, nil)
		require.NoError(t, err)
		require.Len(t, cases, 1)
		assert.Equal(t, other.ID, cases[0].BundleID)
	})
}

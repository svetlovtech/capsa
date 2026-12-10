package storetest

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The write creates the bundle it is written into, and a refused write leaves
// none behind.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func theWriteCreatesItsBundle(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	draft := store.DraftBundle("fresh", "Fresh", "", "0.3", nil)
	res, err := r.UpsertConceptIn(ctx, coreConcept(draft.ID, "a", typeOne), draft, actorAgent,
		store.WriteOptions{Audit: &store.AuditRow{Actor: actorAgent, Action: actionConceptPut}})
	require.NoError(t, err)
	assert.True(t, res.Created)
	stored, err := r.GetBundle(ctx, "fresh")
	require.NoError(t, err)
	assert.Equal(t, draft.ID, stored.ID, "the draft's uuid")
	assert.Equal(t, "Fresh", stored.Title)
	got, err := r.GetConcept(ctx, draft.ID, "a")
	require.NoError(t, err)
	assert.Equal(t, draft.ID, got.BundleID)
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)

	// A refused write — a version expected of a concept that is not there —
	// writes nothing, not even the bundle.
	other := store.DraftBundle("never", "", "", "0.3", nil)
	_, err = r.UpsertConceptIn(ctx, coreConcept(other.ID, "a", typeOne), other, actorAgent, store.WriteOptions{ExpectedVersion: 3})
	require.ErrorIs(t, err, store.ErrVersionConflict)
	_, err = r.GetBundle(ctx, "never")
	assert.ErrorIs(t, err, store.ErrNotFound, "no empty bundle is left behind by a refused write")
}

// An audit detail that does not marshal refuses the write before anything
// is written.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func anAuditDetailThatDoesNotMarshalRefusesTheWrite(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "z", "z"), b, actorAgent,
		store.WriteOptions{Audit: &store.AuditRow{Actor: actorAgent, Action: actionConceptPut, Extra: map[string]any{extraBad: make(chan int)}}})
	require.ErrorContains(t, err, "the audit detail")
	_, err = r.GetConcept(ctx, b.ID, "z")
	assert.ErrorIs(t, err, store.ErrNotFound, "nothing was written")
}

// Races: four creates of one key make one concept, at version 1, with one
// version — the others are no-ops or re-sends that find it; and of
// four writers at one expected version, one lands and the rest conflict.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func concurrentWritesOfOneKey(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")

	results, errs := make([]store.UpsertConceptResult, 4), make([]error, 4)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			results[i], errs[i] = r.UpsertConcept(ctx, coreConcept(b.ID, "a", typeOne), "creator")
		})
	}
	wg.Wait()
	created := 0
	for i := range 4 {
		require.NoError(t, errs[i])
		if results[i].Created {
			created++
		} else {
			assert.False(t, results[i].Changed, "nothing is written twice: %+v", results[i])
		}
		assert.Equal(t, 1, results[i].Version)
		assert.Equal(t, results[0].ID, results[i].ID)
	}
	assert.Equal(t, 1, created)
	versions, err := r.ListVersions(ctx, results[0].ID)
	require.NoError(t, err)
	assert.Len(t, versions, 1, "one concept, at version 1, with one version")

	errs = make([]error, 4)
	for i := range 4 {
		wg.Go(func() {
			_, errs[i] = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", fmt.Sprintf("body %d", i)), b, actorEditor,
				store.WriteOptions{ExpectedVersion: 1})
		})
	}
	wg.Wait()
	landed := 0
	for i := range 4 {
		if errs[i] == nil {
			landed++
			continue
		}
		require.ErrorIs(t, errs[i], store.ErrVersionConflict, "writer %d: %v", i, errs[i])
	}
	assert.Equal(t, 1, landed)
	got, err := r.GetConcept(ctx, b.ID, "a")
	require.NoError(t, err)
	assert.Equal(t, 2, got.Version, "exactly one write moved it to version 2")
	versions, err = r.ListVersions(ctx, got.ID)
	require.NoError(t, err)
	assert.Len(t, versions, 2)
}

// A write answers its conflicts: another version than the stored one, unchanged content below the expected
// version, a concept that is not there, a creation only over a concept that stands; and a retried write is a
// no-op with the stored version.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func conceptWriteAnswersItsConflicts(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	one := coreConcept(b.ID, "a", typeOne)
	_, err := r.UpsertConcept(ctx, one, "test")
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textTwo), b, actorAgent, store.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)

	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textThree), b, actorAgent, store.WriteOptions{ExpectedVersion: 1})
	require.ErrorIs(t, err, store.ErrVersionConflict)
	var conflict *store.VersionConflictError
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, store.VersionConflictError{Path: "a", Stored: 2, Expected: 1}, *conflict)
	require.EqualError(t, err, "capsa: version conflict: a is at version 2, not 1")

	// Unchanged content below the expected version is a conflict too.
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textTwo), b, actorAgent, store.WriteOptions{ExpectedVersion: 3})
	require.ErrorIs(t, err, store.ErrVersionConflict)
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, store.VersionConflictError{Path: "a", Stored: 2, Expected: 3}, *conflict)

	// A retried write — the same content, at a version past the one its
	// caller read — is a no-op with the stored version.
	retried, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textTwo), b, actorAgent, store.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)
	assert.Equal(t, store.UpsertConceptResult{ID: retried.ID, Changed: false, Version: 2}, retried)
	versions, err := r.ListVersions(ctx, retried.ID)
	require.NoError(t, err)
	assert.Len(t, versions, 2, "the retry wrote no version")

	// A concept that does not exist, with an expected version: a conflict
	// that is also not found; nothing was created.
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, modelNew, "n"), b, actorAgent, store.WriteOptions{ExpectedVersion: 3})
	require.ErrorIs(t, err, store.ErrVersionConflict)
	require.ErrorIs(t, err, store.ErrNotFound)
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, store.VersionConflictError{Path: modelNew, Expected: 3}, *conflict)

	// Creation only, on a concept that is there: refused whatever the content.
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, modelNew, "n"), b, actorAgent, store.WriteOptions{MustNotExist: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, modelNew, "n"), b, actorAgent, store.WriteOptions{MustNotExist: true})
	require.ErrorIs(t, err, store.ErrVersionConflict)
	require.NotErrorIs(t, err, store.ErrNotFound)
	require.EqualError(t, err, "capsa: version conflict: new exists, at version 1; it was to be created new")
}

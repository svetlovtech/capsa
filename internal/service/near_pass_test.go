package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// The near edges through the service: the pass runs after the vectors, a
// changed write makes a concept wait again, a model switch makes every concept
// wait, and a read answers a concept's edges or says they are not made yet.
func TestNearPassMakesTheEdgesAfterTheVectors(t *testing.T) {
	fake := embedtest.NewFake(1024)
	svc, _ := newService(t, fake)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	for i, p := range []string{"notes/a", "notes/b", "notes/c"} {
		_, _, err := svc.PutConcept(ctx, writer, "kb", p, "---\ntype: Note\n---\n# "+p+"\n\n"+p+" the note number "+string(rune('a'+i))+"\n")
		require.NoError(t, err)
	}
	waiting, err := svc.NearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 3, waiting, "a concept is created waiting")

	// Before the vectors: a read says the edges are not made yet.
	v, err := svc.GetConcept(ctx, writer, "kb", "notes/a")
	require.NoError(t, err)
	edges, pending, err := svc.NearEdges(ctx, v)
	require.NoError(t, err)
	assert.True(t, pending)
	assert.Empty(t, edges)

	_, err = svc.IndexPass(ctx, 256)
	require.NoError(t, err)
	made, err := svc.NearPassAll(ctx, 256)
	require.NoError(t, err)
	assert.Equal(t, 3, made)
	st, err := svc.Stats(ctx)
	require.NoError(t, err)
	assert.Zero(t, st.NearWaiting)

	v, err = svc.GetConcept(ctx, writer, "kb", "notes/a")
	require.NoError(t, err)
	edges, pending, err = svc.NearEdges(ctx, v)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2, "the two other concepts of the bundle")
	for _, e := range edges {
		assert.Contains(t, []string{"notes/b", "notes/c"}, e.Path)
		assert.NotEmpty(t, e.Title)
	}

	// A changed write makes the concept wait again, and the concepts whose
	// edges reached it.
	_, _, err = svc.PutConcept(ctx, writer, "kb", "notes/a", "---\ntype: Note\n---\n# notes/a\n\nwritten again, with other words\n")
	require.NoError(t, err)
	waiting, err = svc.NearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 3, waiting)
	v, err = svc.GetConcept(ctx, writer, "kb", "notes/a")
	require.NoError(t, err)
	_, pending, err = svc.NearEdges(ctx, v)
	require.NoError(t, err)
	assert.True(t, pending, "the concept's edges went with the write")

	// A model switch: the indexer adopts the new model, every concept waits,
	// and the pass makes the edges again under the new identity.
	svc.embed = &renamedProvider{Provider: fake, name: fixtureOtherModel}
	_, err = svc.IndexPass(ctx, 256)
	require.NoError(t, err)
	waiting, err = svc.NearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 3, waiting, "a model switch makes every concept wait")
	made, err = svc.NearPassAll(ctx, 256)
	require.NoError(t, err)
	assert.Equal(t, 3, made)
	v, err = svc.GetConcept(ctx, writer, "kb", "notes/a")
	require.NoError(t, err)
	edges, pending, err = svc.NearEdges(ctx, v)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2)
}

// Without a provider no vector is the configured identity's: the pass makes
// nothing and answers no error.
func TestNearPassWithoutAProviderMakesNothing(t *testing.T) {
	svc, _ := newService(t, nil)
	made, err := svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)
	assert.Zero(t, made)
}

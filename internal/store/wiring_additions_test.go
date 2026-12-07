package store

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// An import's writes: a concept a request, Unawaited; the next request reads
// what the one before wrote, and the bundle is created by the first.
func TestUpsertConceptInSeqUnawaitedIsReadByTheNextRequest(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	draft := DraftBundle(auditSeqProp, "Seq", "", "0.3", nil)
	var made int
	for i, path := range []string{"a", "b", "c"} {
		opts := []SendOption{Unawaited()}
		if i == 2 {
			opts = nil // the sequence's last request is awaited
		}
		res, err := r.UpsertConceptInSeq(ctx, concept(draft.ID, path, "body "+path), draft, "importer", WriteOptions{}, opts...)
		require.NoError(t, err)
		require.True(t, res.Created)
		require.Equal(t, 1, res.Version)
		made++
		// The read of the next request sees it: an unchanged write answers the stored version.
		again, err := r.UpsertConceptInSeq(ctx, concept(draft.ID, path, "body "+path), draft, "importer", WriteOptions{}, Unawaited())
		require.NoError(t, err)
		require.False(t, again.Changed, "the write before was not read back")
		require.Equal(t, 1, again.Version)
	}
	require.Equal(t, 3, made)
	b, err := r.GetBundle(ctx, auditSeqProp)
	require.NoError(t, err)
	for _, path := range []string{"a", "b", "c"} {
		c, err := r.GetConcept(ctx, b.ID, path)
		require.NoError(t, err)
		require.Equal(t, "body "+path, c.Body)
	}
}

// A write sent alone is awaited: UpsertConceptInSeq without an option is
// UpsertConceptIn, and its answer is the same.
func TestUpsertConceptInSeqWithoutAnOptionIsUpsertConceptIn(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "plain", "Plain", "", "0.3", nil)
	require.NoError(t, err)
	res, err := r.UpsertConceptInSeq(ctx, concept(b.ID, "one", "first"), b, "writer", WriteOptions{})
	require.NoError(t, err)
	require.True(t, res.Created)
	same, err := r.UpsertConceptIn(ctx, concept(b.ID, "one", "first"), b, "writer", WriteOptions{})
	require.NoError(t, err)
	require.Equal(t, res.ID, same.ID)
	require.False(t, same.Changed)
}

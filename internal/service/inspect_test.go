package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// An inspected open answers the concept with its reads as they stand and counts nothing: the reads
// before and after are equal, the stamp of the last opening unmoved — over a file, and after shows
// stand beside the openings. A default open counts one and moves last_opened_at. A bundle that is
// not there answers as on any read.
func TestInspectedOpenCountsNothing(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, _, err := f.svc.PutConcept(ctx, tok, f.slug, "notes/a", "---\ntype: Note\n---\nbody\n")
	require.NoError(t, err)

	opened, err := f.svc.OpenConcept(ctx, tok, f.slug, "notes/a")
	require.NoError(t, err)
	require.NotNil(t, opened.Reads)
	require.Equal(t, int64(1), opened.Reads.Opened)
	stamp := opened.Reads.LastOpenedAt
	require.NotNil(t, stamp)

	for range 3 {
		v, err := f.svc.InspectConcept(ctx, tok, f.slug, "notes/a")
		require.NoError(t, err)
		assert.Equal(t, "---\ntype: Note\n---\nbody\n", v.Content, "the file, as on any read")
		assert.Equal(t, opened.Reads, v.Reads, "an inspected read answers the reads as they stand")
	}

	v, err := f.svc.OpenConcept(ctx, tok, f.slug, "notes/a")
	require.NoError(t, err)
	require.NotNil(t, v.Reads)
	assert.Equal(t, int64(2), v.Reads.Opened, "a default open counts one")
	assert.True(t, v.Reads.LastOpenedAt.After(*stamp), "and moves the stamp of the last opening")

	_, err = f.svc.InspectConcept(ctx, tok, "another", "notes/a")
	assert.ErrorIs(t, err, ErrNoBundle, "a bundle that is not there answers as on any read")
	_, err = f.svc.InspectConcept(ctx, tok, f.slug, "notes/gone")
	assert.Error(t, err, "a concept that is not stored answers as on any read")
}

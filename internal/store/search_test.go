package store

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The query vector goes through the same gate as a stored one, before the
// scan: an unusable vector would fail the whole search with no clear cause.
func TestSearchVectorRefusesUnusableQueries(t *testing.T) {
	r := testRepo(t)
	for name, q := range map[string][]float32{
		"another width": {1, 2, 3},
		"all zero":      make([]float32, VectorDim),
		"one NaN":       secondComponent(float32(math.NaN())),
		"one Inf":       secondComponent(float32(math.Inf(-1))),
	} {
		t.Run(name, func(t *testing.T) {
			hits, err := r.SearchVector(t.Context(), q, &Filter{}, 10)
			require.Error(t, err)
			assert.Nil(t, hits)
		})
	}
	hits, err := r.SearchVector(t.Context(), unit(0), &Filter{}, 10)
	require.NoError(t, err, "a unit vector is fine, against an empty database")
	assert.Empty(t, hits)
}

// filterArgs is the one place the filter's parameters are laid out for the
// two searches' shared WHERE clause: nil for "no limit", an empty array for
// "no restriction", never a NULL array.
func TestFilterArgs(t *testing.T) {
	assert.Equal(t, []any{nil, nil, []string{}, false, []string{}}, filterArgs(&Filter{}), "an empty filter")
	assert.Equal(t, []any{"b", "Host", []string{"prod"}, true, []string{"x", "y"}},
		filterArgs(&Filter{BundleID: "b", Type: "Host", Tags: []string{"prod"}, IncludeNotCurrent: true, BundleIDs: []string{"x", "y"}}))
}

// A full-text hit whose text does not open — a row whose tsv was written in
// plaintext mode and whose text was sealed with another key afterwards — is
// an error, not a result with ciphertext in it.
func TestSearchFTSRefusesAHitThatDoesNotOpen(t *testing.T) {
	ctx := t.Context()
	r := testRepo(t) // plaintext: the tsv is written
	b := seedBundle(t, r, "kb")
	c := seedConcept(t, r, b.ID, "a", "body", []ChunkInput{{Ord: 0, Heading: "H", Text: "deploy with ansible"}})
	hits, err := r.SearchFTS(ctx, []string{"ansible"}, &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)

	other, err := NewBox(otherKey[:])
	require.NoError(t, err)
	sealed, err := other.Seal("deploy with ansible", chunkAAD(c.ID, 0)+"text")
	require.NoError(t, err)
	_, err = r.db.Exec(ctx, `UPDATE memory_chunks SET text = $2 WHERE concept_id = $1 AND ord = 0`, c.ID, sealed)
	require.NoError(t, err)

	hits, err = r.SearchFTS(ctx, []string{"ansible"}, &Filter{}, 10)
	require.Error(t, err, "the tsv still matches; the text it points at does not open")
	assert.Contains(t, err.Error(), "no content key is configured")
	assert.Nil(t, hits)
}

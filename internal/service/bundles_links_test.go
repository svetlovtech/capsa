package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A bundle's row carries its edges beside its other counts: the home's listing answers them in one request, and a
// base in a database of its own has the figure read there, as it has the others — the home's row of it counts
// nothing. The indexing's rows carry the same figure, and no total adds it up.
func TestABundlesRowCarriesItsLinks(t *testing.T) {
	home := store.DraftBundle("home", "Home", "", "0.3", nil)
	own := store.DraftBundle("own", "Own", "", "0.3", nil)
	own.Database = "db-own"
	f := everyBaseOf(t, *home, *own)
	f.home.rows[0].Concepts, f.home.rows[0].Links = 3, 2
	// The home's row of a base of its own counts nothing: the base's database answers its figures.
	f.home.rows[1].Concepts, f.home.rows[1].Chunks = 0, 0
	f.new = func(string) *baseStore {
		return &baseStore{rows: []store.BundleWithCount{{Bundle: *own, Concepts: 3, Links: 5}}}
	}

	rows, err := f.svc.ListBundles(t.Context())
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, []string{"home", "own"}, []string{rows[0].Slug, rows[1].Slug}, "by slug")
	assert.Equal(t, int64(2), rows[0].Links, "a base of the home: the home's listing counts its links")
	assert.Equal(t, int64(5), rows[1].Links, "a base in a database of its own: its links are read there")
	assert.Equal(t, int64(3), rows[1].Concepts)

	indexing, err := f.svc.IndexingRows(t.Context())
	require.NoError(t, err)
	require.Len(t, indexing, 2)
	assert.Equal(t, []int64{2, 5}, []int64{indexing[0].Links, indexing[1].Links}, "the indexing's rows carry the same figure")
}

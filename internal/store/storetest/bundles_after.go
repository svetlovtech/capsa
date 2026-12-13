package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// BundlesAfter is the suite of the registry read by slug, a page at a time: the read a run of the bases' move takes
// every base of the home by, in the registry's order, under no bound of the listing's.
func BundlesAfter(t *testing.T, newStore Factory) {
	t.Helper()

	r := newStore(t)
	bases := []store.Bundle{{Slug: "gamma"}, {Slug: "alpha"}, {Slug: "zeta", Database: "b_zeta"}}
	for i := range bases {
		bases[i].ID = "id-" + bases[i].Slug
		_, err := r.StoreBundle(t.Context(), &bases[i], nil)
		require.NoError(t, err)
	}
	slugs := func(rows []store.Bundle) []string {
		out := make([]string, 0, len(rows))
		for i := range rows {
			out = append(out, rows[i].Slug)
		}
		return out
	}

	// Every row once, in the registry's order — by slug — whatever page ends where: a page is cut at its limit and
	// the cursor is its last row, so no row is skipped at a page's end.
	t.Run("every row once, by slug, a page at a time", func(t *testing.T) {
		var all []string
		after := ""
		pages := 0
		for {
			page, next, err := r.BundlesAfter(t.Context(), after, 2)
			require.NoError(t, err)
			pages++
			all = append(all, slugs(page)...)
			if next == "" {
				break
			}
			after = next
		}
		assert.Equal(t, []string{"alpha", "gamma", "zeta"}, all, "every row once, in the registry's order")
		assert.Equal(t, 2, pages, "three rows in pages of two")

		page, next, err := r.BundlesAfter(t.Context(), "", 2)
		require.NoError(t, err)
		assert.Equal(t, []string{"alpha", "gamma"}, slugs(page))
		assert.Equal(t, "gamma", next, "the page's last row: the page that follows begins after it")
		assert.Equal(t, "id-zeta", bases[2].ID, "a row is the registry's: its id and the database it names are read with it")
		named, _, err := r.BundlesAfter(t.Context(), "gamma", 2)
		require.NoError(t, err)
		require.Len(t, named, 1)
		assert.Equal(t, "b_zeta", named[0].Database, "the row names its database as the registry does")
	})

	t.Run("an empty page", func(t *testing.T) {
		page, next, err := r.BundlesAfter(t.Context(), "zeta", 2)
		require.NoError(t, err)
		assert.Empty(t, page, "past the last slug no row stands")
		assert.Empty(t, next)
		page, next, err = r.BundlesAfter(t.Context(), "", 0)
		require.NoError(t, err)
		assert.Empty(t, page, "a limit of zero is no rows")
		assert.Empty(t, next)
	})
}

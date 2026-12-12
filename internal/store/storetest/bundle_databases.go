package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// BundleDatabases is the suite of the registry read by its databases: the read a search or a pulse that names no
// base discovers the databases by — one row a database, the caller's bases alone, a page at a time, and no bound
// of the listing's.
func BundleDatabases(t *testing.T, newStore Factory) {
	t.Helper()

	// A base in the home, two bases in one database of its own and one in another.
	const (
		one = "b_one_da1b528"
		two = "b_two_da1b528"
	)
	seed := func(t *testing.T, r store.Store) {
		t.Helper()
		bases := []store.Bundle{
			{Slug: "zeta-in-home"},
			{Slug: "beta", Database: one},
			{Slug: "alpha", Database: one},
			{Slug: "gamma", Database: two},
		}
		for i := range bases {
			bases[i].ID = "id-" + bases[i].Slug
			_, err := r.StoreBundle(t.Context(), &bases[i], nil)
			require.NoError(t, err)
		}
	}
	slugs := func(rows []store.BundleDatabase) []string {
		out := make([]string, 0, len(rows))
		for i := range rows {
			out = append(out, rows[i].Bundle.Slug)
		}
		return out
	}
	databases := func(rows []store.BundleDatabase) []string {
		out := make([]string, 0, len(rows))
		for i := range rows {
			out = append(out, rows[i].Database)
		}
		return out
	}
	every := []string{"zeta-in-home", "alpha", "gamma"}

	t.Run("a row a database, the first base by slug, the home's first", func(t *testing.T) {
		r := newStore(t)
		seed(t, r)
		rows, next, err := r.BundleDatabases(t.Context(), nil, "", 10)
		require.NoError(t, err)
		assert.Equal(t, every, slugs(rows), "one row a database: beta gives way to alpha, the first by slug")
		assert.Equal(t, []string{"", one, two}, databases(rows), "by name, the home's row the first")
		assert.Empty(t, next, "no row stands after the page")
		for i := range rows {
			assert.Equal(t, rows[i].Bundle.Database, rows[i].Database, "the row's base names the row's database")
			assert.Equal(t, "id-"+rows[i].Bundle.Slug, rows[i].Bundle.ID, "the base is the registry's row, read whole")
		}
	})

	t.Run("the caller's bases alone name the databases", func(t *testing.T) {
		r := newStore(t)
		seed(t, r)
		for _, tc := range []struct {
			name string
			ids  []string
			want []string
		}{
			{name: "nil is every base's", ids: nil, want: every},
			{name: "empty is every base's", ids: []string{}, want: every},
			{name: "a base outside the list is no row's: the first of the caller's names the database", ids: []string{"id-beta", "id-zeta-in-home"}, want: []string{"zeta-in-home", "beta"}},
			{name: "a database none of the caller's bases lives in is not a row", ids: []string{"id-gamma"}, want: []string{"gamma"}},
			{name: "an id that is no base's answers nothing", ids: []string{"id-nobody"}, want: []string{}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rows, next, err := r.BundleDatabases(t.Context(), tc.ids, "", 10)
				require.NoError(t, err)
				assert.Equal(t, tc.want, slugs(rows))
				assert.Empty(t, next)
			})
		}
		// The first base by slug is the first of the caller's: beta alone in the database names it.
		rows, _, err := r.BundleDatabases(t.Context(), []string{"id-beta"}, "", 10)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, one, rows[0].Database)
		assert.Equal(t, "beta", rows[0].Bundle.Slug)
	})

	t.Run("pages follow one another, and nothing is read twice or left out", func(t *testing.T) {
		r := newStore(t)
		seed(t, r)
		ctx := t.Context()
		for _, tc := range []struct {
			name  string
			limit int
		}{
			{name: "a page of one row: the home's row is a page, and its cursor is not the end", limit: 1},
			{name: "a page of two rows: the second begins at the third row", limit: 2},
			{name: "a page wider than the registry", limit: 10},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var all []store.BundleDatabase
				after := ""
				for range 4 { // one page more than the rows can make: the loop ends on the store's word, never on a count
					rows, next, err := r.BundleDatabases(ctx, nil, after, tc.limit)
					require.NoError(t, err)
					all = append(all, rows...)
					if next == "" {
						break
					}
					after = next
				}
				assert.Equal(t, every, slugs(all))
				assert.Equal(t, []string{"", one, two}, databases(all))
			})
		}

		// From a name no row has, the first row whose name is not before it; past the last, none.
		rows, next, err := r.BundleDatabases(ctx, nil, "b_t", 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"gamma"}, slugs(rows))
		assert.Empty(t, next)
		rows, next, err = r.BundleDatabases(ctx, nil, "b_zz", 10)
		require.NoError(t, err)
		assert.Empty(t, rows)
		assert.Empty(t, next)

		// A page of nothing asks for nothing.
		rows, next, err = r.BundleDatabases(ctx, nil, "", 0)
		require.NoError(t, err)
		assert.Empty(t, rows)
		assert.Empty(t, next)
	})
}

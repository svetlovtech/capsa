package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The registry read by its databases, over the PostgreSQL store.
func TestSuiteBundleDatabases(t *testing.T) {
	storetest.BundleDatabases(t, newEmptyStore)
}

// The registry read by slug, over the PostgreSQL store.
func TestSuiteBundlesAfter(t *testing.T) {
	storetest.BundlesAfter(t, newEmptyStore)
}

// The registry read by slug is not the listing: past the listing's bound — 10,001 bundles seeded by one statement —
// the listing refuses, and the read answers every row, a page at a time, each once and in the registry's order.
func TestBundlesAfterReadPastTheListingBound(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		SELECT 'seeded-' || g, 'seeded-' || g, '{}'::jsonb, to_timestamp(0), to_timestamp(0) FROM generate_series(1, 10001) AS g`)
	require.NoError(t, err)

	_, err = s.ListBundles(ctx, "")
	require.ErrorIs(t, err, store.ErrListingBounded, "the listing is bounded where the read is not")

	var all []store.Bundle
	after := ""
	for range 5 { // three pages answer the rows; the loop ends on the store's word, never on a count
		page, next, err := s.BundlesAfter(ctx, after, 3334)
		require.NoError(t, err)
		require.NotEmpty(t, page)
		all = append(all, page...)
		if next == "" {
			break
		}
		after = next
	}
	require.Len(t, all, 10001)
	assert.Equal(t, "seeded-1", all[0].Slug, "the first by slug, in the byte order")
	assert.Equal(t, "seeded-9999", all[len(all)-1].Slug, "the last by slug, in the byte order")
	for i := 1; i < len(all); i++ {
		if all[i-1].Slug >= all[i].Slug {
			t.Fatalf("the registry's order is by slug and each row once: %s then %s", all[i-1].Slug, all[i].Slug)
		}
	}
}

// The registry read by its databases is not the listing: past the listing's bound — 10,001 bundles seeded by one
// statement, a third of them in the home — the listing refuses, and the read answers every row, a page at a time:
// the home's row the first, no row twice, and a token's one base past the bound as well.
func TestBundleDatabasesReadPastTheListingBound(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `INSERT INTO bundles (database, id, slug, data, created_at, updated_at)
		SELECT CASE WHEN g % 3 = 0 THEN NULL ELSE 'b_' || g END, 'seeded-' || g, 'seeded-' || g, '{}'::jsonb, to_timestamp(0), to_timestamp(0)
		FROM generate_series(1, 10001) AS g`)
	require.NoError(t, err)

	_, err = s.ListBundles(ctx, "")
	require.ErrorIs(t, err, store.ErrListingBounded, "the listing is bounded where the read is not")

	var all []store.BundleDatabase
	after := ""
	for range 6 { // three pages answer the rows; the loop ends on the store's word, never on a count
		page, next, err := s.BundleDatabases(ctx, nil, after, 3334)
		require.NoError(t, err)
		require.NotEmpty(t, page)
		all = append(all, page...)
		if next == "" {
			break
		}
		after = next
	}
	// 3,333 bases in the home are one row; each other base is a database of its own.
	require.Len(t, all, 6669)
	assert.Empty(t, all[0].Database, "the home's row is the first, whatever page it ends")
	assert.Equal(t, "seeded-1002", all[0].Bundle.Slug, "the home's first base by slug, in the byte order: 1002 before 12 and before 3")
	seen := make(map[string]bool, len(all))
	for _, row := range all {
		assert.False(t, seen[row.Database], "a database read twice: %s", row.Database)
		seen[row.Database] = true
		assert.Equal(t, row.Bundle.Database, row.Database)
	}
	assert.Len(t, seen, len(all))

	rows, next, err := s.BundleDatabases(ctx, []string{"seeded-10001"}, "", 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, []string{"seeded-10001"}, []string{rows[0].Bundle.Slug}, "a token's one base is a row past the bound")
	assert.Empty(t, next)
}

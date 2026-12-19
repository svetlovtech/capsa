package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The recent documents over every base's database: with the setting on, each base is asked in the database it lives
// in, and the answers merge — the counts sum, the bundles stand by their count, the largest first, and the newest
// come from every database, the newest first. The token's restriction is each statement's filter: a token given one
// base is answered that base's alone.
func TestRecentReadsEveryBasesDatabase(t *testing.T) {
	svc, _, _, _, _ := ownBase(t, "ops")
	ctx := t.Context()
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	beta, err := svc.CreateBundle(ctx, "agent", "beta", "", "")
	require.NoError(t, err)
	for _, p := range []string{"notes/four", "notes/five"} {
		_, _, err := svc.PutConcept(ctx, writer, "beta", p, noteOf("beta", p))
		require.NoError(t, err, p)
	}
	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	got, err := svc.Recent(ctx, admin, 7)
	require.NoError(t, err)
	assert.Equal(t, 7, got.Days)
	assert.Equal(t, 5, got.Concepts, "the two databases' counts sum")
	assert.Equal(t, []RecentBundle{{Bundle: "ops", Concepts: 3}, {Bundle: "beta", Concepts: 2}}, got.ByBundle, "the largest first")
	require.Len(t, got.Newest, 5)
	assert.Equal(t, [][2]string{{"beta", "notes/five"}, {"beta", "notes/four"}, {"ops", "notes/three"}, {"ops", "notes/two"}, {"ops", "notes/one"}},
		[][2]string{{got.Newest[0].Bundle, got.Newest[0].Path}, {got.Newest[1].Bundle, got.Newest[1].Path}, {got.Newest[2].Bundle, got.Newest[2].Path},
			{got.Newest[3].Bundle, got.Newest[3].Path}, {got.Newest[4].Bundle, got.Newest[4].Path}}, "the newest first, from every database")

	restricted := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}, BundleIDs: []string{beta.ID}}

	got, err = svc.Recent(ctx, restricted, 7)
	require.NoError(t, err)
	assert.Equal(t, 2, got.Concepts, "one base's documents alone")
	assert.Equal(t, []RecentBundle{{Bundle: "beta", Concepts: 2}}, got.ByBundle)
	for _, n := range got.Newest {
		assert.Equal(t, "beta", n.Bundle)
	}

	_, err = svc.Recent(ctx, admin, 32)
	assert.ErrorIs(t, err, ErrInvalidMissesDays, "the window is bounded as the misses bound theirs")
}

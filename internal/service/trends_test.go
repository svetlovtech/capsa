package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The trends over every base's database: with the setting on, each base is asked in the database it lives in and
// the counts sum — the documents first written this week, the live concepts at each window's end. A number whose
// record carries no time is answered with a why, never a pair. The token's restriction is each statement's filter:
// a token given one base is answered that base's alone.
func TestTrendsReadsEveryBasesDatabase(t *testing.T) {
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
	got, err := svc.Trends(ctx, admin, 7)
	require.NoError(t, err)
	assert.Equal(t, 7, got.Days)
	assert.Equal(t, []int{got.Numbers.NewDocuments.ThisWeek, got.Numbers.NewDocuments.LastWeek}, []int{5, 0}, "the two databases' counts sum")
	assert.Equal(t, []int{got.Numbers.Concepts.ThisWeek, got.Numbers.Concepts.LastWeek}, []int{5, 0})
	assert.Equal(t, []int{got.Numbers.Bundles.ThisWeek, got.Numbers.Bundles.LastWeek}, []int{2, 0})
	assert.Equal(t, TrendEvents, got.Numbers.NewDocuments.Kind)
	assert.Equal(t, TrendState, got.Numbers.Concepts.Kind)
	assert.GreaterOrEqual(t, got.Numbers.Changes.ThisWeek, 5, "the writes are in the feed")
	assert.Equal(t, 0, got.Numbers.Changes.LastWeek)
	for name, unanswered := range map[string]*Unanswered{"edges": got.Numbers.Edges, "chunks": got.Numbers.ChunksIndexed, "tasks open": got.Numbers.TasksOpen,
		"tasks in progress": got.Numbers.TasksInProgress, "stale": got.Numbers.Stale, "leases": got.Numbers.ExpiredLeases} {
		assert.NotEmpty(t, unanswered.Why, "%s: a why names the record it would need", name)
	}

	// A search that found nothing is logged in the home's query log, whatever base it asked: the pair of the misses
	// counts it beside the bases' databases, which hold the concepts and none of the searches. The home's bundles
	// are the registry's: they are not added, or every bundle would stand twice.
	require.NoError(t, svc.repo.QueryLog(ctx, "", "memory_search", "a search with nothing", "", "hybrid", time.Millisecond, 0, nil, nil, nil))
	got, err = svc.Trends(ctx, admin, 7)
	require.NoError(t, err)
	assert.Equal(t, []int{got.Numbers.Misses.ThisWeek, got.Numbers.Misses.LastWeek}, []int{1, 0}, "the home's query log is the record of the misses")
	assert.Equal(t, []int{got.Numbers.Bundles.ThisWeek, got.Numbers.Bundles.LastWeek}, []int{2, 0}, "the home's registry adds no bundle")

	restricted := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}, BundleIDs: []string{beta.ID}}
	got, err = svc.Trends(ctx, restricted, 7)
	require.NoError(t, err)
	assert.Equal(t, 2, got.Numbers.NewDocuments.ThisWeek, "one base's documents alone")
	assert.Equal(t, 1, got.Numbers.Bundles.ThisWeek)

	_, err = svc.Trends(ctx, admin, 32)
	assert.ErrorIs(t, err, ErrInvalidMissesDays, "the window is bounded as the misses bound theirs")
}

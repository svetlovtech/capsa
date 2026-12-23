package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The trends over every base's database: with the setting on, a base in a database of its own and a base in the
// home are each asked where it lives — the documents first written this week, the live concepts at each window's
// end — and the counts sum. The home's store is asked once and is the one source of two things: the registry's
// bundles and the logs. A search that found nothing is logged in the home whatever base it asked, and its miss is
// counted once; the bundle of the database of its own stands in the registry and in its own database, and is
// counted once. A number whose record carries no time is answered with a why, never a pair. The token's
// restriction is each statement's filter: a token given one base is answered that base's alone.
func TestTrendsCountsEachBaseOnce(t *testing.T) {
	svc, home, _, _, _ := ownBase(t, "ops")
	ctx := t.Context()
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	beta, err := svc.CreateBundle(ctx, "agent", "beta", "", "")
	require.NoError(t, err)
	for _, p := range []string{"notes/four", "notes/five"} {
		_, _, err := svc.PutConcept(ctx, writer, "beta", p, noteOf("beta", p))
		require.NoError(t, err, p)
	}
	// A base made with the setting off lives in the home; the service with it on reads and writes it there.
	flat := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	inHome, err := flat.CreateBundle(ctx, "agent", "athome", "", "")
	require.NoError(t, err)
	for _, p := range []string{"notes/six", "notes/seven"} {
		_, _, err := svc.PutConcept(ctx, writer, "athome", p, noteOf("athome", p))
		require.NoError(t, err, p)
	}
	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	got, err := svc.Trends(ctx, admin, 7)
	require.NoError(t, err)
	assert.Equal(t, 7, got.Days)
	assert.Equal(t, [2]int{0, 7}, [2]int{got.Numbers.NewDocuments.LastWeek, got.Numbers.NewDocuments.ThisWeek}, "the home's and the two databases' counts sum")
	assert.Equal(t, [2]int{0, 7}, [2]int{got.Numbers.Concepts.LastWeek, got.Numbers.Concepts.ThisWeek})
	assert.Equal(t, [2]int{3, 0}, [2]int{got.Numbers.Bundles.ThisWeek, got.Numbers.Bundles.LastWeek}, "the registry's copy is the count: three bundles, each once — not five")
	assert.Equal(t, TrendEvents, got.Numbers.NewDocuments.Kind)
	assert.Equal(t, TrendState, got.Numbers.Concepts.Kind)
	for name, unanswered := range map[string]*Unanswered{"edges": got.Numbers.Edges, "chunks": got.Numbers.ChunksIndexed, "tasks open": got.Numbers.TasksOpen,
		"tasks in progress": got.Numbers.TasksInProgress, "stale": got.Numbers.Stale, "leases": got.Numbers.ExpiredLeases} {
		assert.NotEmpty(t, unanswered.Why, "%s: a why names the record it would need", name)
	}

	// The home's query log is the record of the misses, and is read once.
	require.NoError(t, svc.repo.QueryLog(ctx, "", "memory_search", "a search with nothing", "", "hybrid", time.Millisecond, 0, nil, nil, nil))
	got, err = svc.Trends(ctx, admin, 7)
	require.NoError(t, err)
	require.NotNil(t, got.Numbers.Misses.Trend)
	assert.Equal(t, [2]int{0, 1}, [2]int{got.Numbers.Misses.LastWeek, got.Numbers.Misses.ThisWeek}, "the home's miss is counted once")

	restricted := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}, BundleIDs: []string{beta.ID}}
	got, err = svc.Trends(ctx, restricted, 7)
	require.NoError(t, err)
	assert.Equal(t, [2]int{0, 2}, [2]int{got.Numbers.NewDocuments.LastWeek, got.Numbers.NewDocuments.ThisWeek}, "one base's documents alone")
	assert.Equal(t, [2]int{0, 1}, [2]int{got.Numbers.Bundles.LastWeek, got.Numbers.Bundles.ThisWeek})

	// A token given the base of the home alone: the home's store answers whole, and no other database is asked.
	restricted = &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}, BundleIDs: []string{inHome.ID}}
	got, err = svc.Trends(ctx, restricted, 7)
	require.NoError(t, err)
	assert.Equal(t, [2]int{0, 2}, [2]int{got.Numbers.NewDocuments.LastWeek, got.Numbers.NewDocuments.ThisWeek}, "the base of the home alone")
	assert.Equal(t, [2]int{0, 1}, [2]int{got.Numbers.Bundles.LastWeek, got.Numbers.Bundles.ThisWeek})

	_, err = svc.Trends(ctx, admin, 32)
	assert.ErrorIs(t, err, ErrInvalidMissesDays, "the window is bounded as the misses bound theirs")
}

// A base whose database cannot be opened ends the trends with ErrBaseDatabase naming it: a trend's sum without a
// base is a number nobody can tell, so the others' counts are never answered as the whole. The search goes on
// without such a base; the trends do not.
func TestTrendsEndWithTheErrorOfABaseWhoseDatabaseIsClosed(t *testing.T) {
	_, home, dsn, b, _ := ownBase(t, "closed")
	ctx := t.Context()
	open := teststore.BaseOpener(t, dsn)
	closed := func(ctx context.Context, database string) (store.Store, error) {
		if database == b.Database {
			return nil, errors.New("the database was dropped by hand")
		}
		return open(ctx, database)
	}
	dark := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: closed})
	t.Cleanup(func() { _ = dark.CloseBaseStores() })
	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	got, err := dark.Trends(ctx, admin, 7)
	require.ErrorIs(t, err, ErrBaseDatabase)
	assert.ErrorContains(t, err, "closed")
	assert.Nil(t, got, "a sum without a base is answered to nobody")
}

// The query log keeps CAPSA_QUERYLOG_RETENTION_DAYS days, and a window beginning before them would be counted in
// part as a whole: the misses' pair is answered only when both windows lie whole inside the retention, or when the
// log keeps every row (0). Else the number is absent with a why, as the route answers it — under its own key.
func TestTrendsMissesNeedBothWindowsInsideTheRetention(t *testing.T) {
	home, _, _ := teststore.StoreOnDB(t)
	ctx := t.Context()
	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	for _, c := range []struct {
		retention, days int
		pair            bool
	}{{30, 16, false}, {30, 14, true}, {30, 15, true}, {0, 31, true}} {
		svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{QueryLogRetentionDays: c.retention})
		got, err := svc.Trends(ctx, admin, c.days)
		require.NoError(t, err)
		raw, err := json.Marshal(got)
		require.NoError(t, err)
		if c.pair {
			require.NotNil(t, got.Numbers.Misses.Trend, "retention %d, days %d", c.retention, c.days)
			assert.Empty(t, got.Numbers.Misses.Why)
			assert.Contains(t, string(raw), `"misses":{"kind":"events","this_week":0,"last_week":0}`, "retention %d, days %d", c.retention, c.days)
		} else {
			assert.Nil(t, got.Numbers.Misses.Trend, "retention %d, days %d", c.retention, c.days)
			assert.Equal(t, whyMissesCut(c.retention), got.Numbers.Misses.Why)
			assert.Contains(t, string(raw), `"misses":{"why":"the query log keeps 30 days: a window beginning before them is not counted whole"}`)
		}
		assert.NotNil(t, got.Numbers.NewDocuments, "the other pairs do not read the retention")
	}
}

package store

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The funnel's two pages carry the properties the view counts and never an
// episode's text: what leaves the engine for the view is when an episode
// happened, and a mark's when and detail.
func TestFunnelPagesAskForNoText(t *testing.T) {
	for name, c := range map[string]struct {
		page *Page
		want []string
	}{
		"waiting": {waitingPage("b", 0, FunnelPage), []string{auditSeqProp, "happened_at"}},
		"marks":   {marksPage("b", 1, FunnelPage), []string{auditSeqProp, "at", "detail"}},
	} {
		req, err := c.page.request()
		require.NoError(t, err, name)
		b, err := json.Marshal(req)
		require.NoError(t, err, name)
		var v any
		require.NoError(t, json.Unmarshal(b, &v), name)
		var maps [][]string
		valueMaps(t, v, &maps)
		require.Len(t, maps, 1, name)
		assert.Equal(t, c.want, maps[0], name)
		for _, forbidden := range []string{"content", chunkTextProp, "path", "paths", "actor", "embedding"} {
			assert.False(t, slices.Contains(maps[0], forbidden), "%s asks for %s", name, forbidden)
		}
	}
}

// The funnel's walks read a bundle's waiting episodes oldest first and its
// marks newest first, each under its bound: a walk cut at atRows says so; the
// marks' walk ends at the first row older than its window; another bundle's
// rows are in neither.
func TestFunnelWalks(t *testing.T) {
	r := New(testdb.New(t))
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "", "", "0.3", nil)
	require.NoError(t, err)
	other, err := r.UpsertBundle(ctx, slugOther, "", "", "0.3", nil)
	require.NoError(t, err)
	ids := make([]int64, 0, 3)
	for _, text := range []string{textOne, textTwo, textThree} {
		id, err := r.InsertEpisode(ctx, b.ID, text, "test", nil)
		require.NoError(t, err)
		ids = append(ids, id)
	}
	// The id is the installation's counter, so another bundle's episode is
	// not 1: it is whatever the insert answered.
	otherID, err := r.InsertEpisode(ctx, other.ID, pathElsewhere, "test", nil)
	require.NoError(t, err)
	// What the two pages add to the engine's diagnostics is judged from here:
	// the diagnostics are the installation's, and what an earlier test asked
	// of a property no index covers is not theirs.
	const named = "the two pages filter on indexed properties alone"
	before := engineQueries(ctx, t, r.client, "Episode.happened_at", "Audit.detail", "every Episode node", "every Audit node")

	ticks, cut, err := r.WaitingTicks(ctx, b.ID, 100)
	require.NoError(t, err)
	assert.Len(t, ticks, 3, "the bundle's waiting episodes alone")
	assert.False(t, cut)
	assert.False(t, ticks[2].Before(ticks[0]), "the oldest first")
	ticks, cut, err = r.WaitingTicks(ctx, b.ID, 3)
	require.NoError(t, err)
	assert.Len(t, ticks, 3)
	assert.False(t, cut, "a queue of exactly the bound leaves nothing out")
	ticks, cut, err = r.WaitingTicks(ctx, b.ID, 2)
	require.NoError(t, err)
	assert.Len(t, ticks, 2)
	assert.True(t, cut, "more wait than the walk reads")
	ticks, cut, err = r.WaitingTicks(ctx, "no-such-bundle", 100)
	require.NoError(t, err)
	assert.Empty(t, ticks)
	assert.False(t, cut)

	audit := &AuditRow{Actor: "test", Action: FunnelAction, Extra: map[string]any{"outcome": "applied"}}
	_, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, ids[:2], "applied", nil, "", audit)
	require.NoError(t, err)
	_, _, err = r.MarkEpisodesConsolidated(ctx, other.ID, []int64{otherID}, "noop", nil, "", audit)
	require.NoError(t, err)

	since, until := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	marks, cut, err := r.MarkTicks(ctx, b.ID, since, until, 100)
	require.NoError(t, err)
	require.Len(t, marks, 1, "the bundle's mark alone")
	assert.Equal(t, "applied", marks[0].Outcome)
	assert.Equal(t, 2, marks[0].Episodes, "counted, never named")
	assert.False(t, cut)
	marks, cut, err = r.MarkTicks(ctx, b.ID, since, until, 1)
	require.NoError(t, err)
	assert.Len(t, marks, 1)
	assert.False(t, cut, "a log of exactly the bound leaves nothing out")
	marks, cut, err = r.MarkTicks(ctx, b.ID, since, marks[0].At, 100)
	require.NoError(t, err)
	assert.Empty(t, marks, "the window ended at the mark: the bound is exclusive")
	assert.False(t, cut)
	marks, cut, err = r.MarkTicks(ctx, b.ID, time.Now().Add(time.Minute), until, 100)
	require.NoError(t, err)
	assert.Empty(t, marks, "the window began after the mark")
	assert.False(t, cut)

	ticks, cut, err = r.WaitingTicks(ctx, b.ID, 100)
	require.NoError(t, err)
	assert.Len(t, ticks, 1, "two came out")
	assert.False(t, cut)

	// Both walks stand on indexes: the engine's diagnostics name neither of
	// their reads — not a filter on when an episode happened, not a whole
	// label.
	assert.Empty(t, engineAdded(before, engineQueries(ctx, t, r.client, "Episode.happened_at", "Audit.detail", "every Episode node", "every Audit node")), named)
}

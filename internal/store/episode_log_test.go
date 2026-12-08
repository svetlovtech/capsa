package store

import (
	"encoding/json"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The log's filter and its total are the server's: an actor, a text, the
// waiting flag and a window each cut the page, together too; the total is
// every match, not the page; the citations travel with the filtered page.
func TestListEpisodeStatesFilters(t *testing.T) {
	const actorA, actorB, needle = "agent-a", "agent-b", "deploy"
	ctx := t.Context()
	r := newRepo(t)
	b := seedBundle(t, r, slugOps)
	other := seedBundle(t, r, "other-log")
	as := func(bundleID, content, actor string) int64 {
		t.Helper()
		id, err := r.InsertEpisode(ctx, bundleID, content, actor, nil)
		require.NoError(t, err)
		return id
	}
	one := as(b.ID, "Deploy failed on Friday", actorA)
	two := as(b.ID, "the deploy went fine", actorB)
	three := as(b.ID, "DEPLOY again, said agent A", actorA)
	four := as(b.ID, "unrelated note", actorB)
	as(other.ID, "a deploy elsewhere", actorA)
	c := seedConceptNode(t, r, b, pathOpsDeploy)
	cite(t, r, one, c)
	_, _, err := r.MarkEpisodesConsolidated(ctx, b.ID, []int64{two}, "noop", nil, "", nil)
	require.NoError(t, err)

	cases := []struct {
		name  string
		f     EpisodeFilter
		want  []int64
		total int
	}{
		{"every note", EpisodeFilter{}, []int64{four, three, two, one}, 4},
		{"an actor", EpisodeFilter{Actor: actorA}, []int64{three, one}, 2},
		{"a text, case-insensitive, trimmed", EpisodeFilter{Text: " DEPLOY "}, []int64{three, two, one}, 3},
		{"the waiting alone", EpisodeFilter{Waiting: true}, []int64{four, three, one}, 3},
		{"a window nothing happened in", EpisodeFilter{Since: time.Now().Add(time.Hour)}, []int64{}, 0},
		{"a window everything happened in", EpisodeFilter{Since: time.Now().Add(-time.Hour)}, []int64{four, three, two, one}, 4},
		{"all together", EpisodeFilter{Actor: actorA, Text: needle, Waiting: true}, []int64{three, one}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			states, total, err := r.ListEpisodeStates(ctx, b.ID, tc.f, 10)
			require.NoError(t, err)
			assert.Equal(t, tc.total, total, "the total is every match")
			ids := make([]int64, 0, len(states))
			for i := range states {
				ids = append(ids, states[i].ID)
			}
			assert.Equal(t, tc.want, ids, "newest first")
		})
	}

	// The page is cut, the total is not.
	states, total, err := r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{}, 1)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, four, states[0].ID)
	assert.Equal(t, 4, total)
	states, total, err = r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{Text: needle}, 1)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, three, states[0].ID)
	assert.Equal(t, 3, total)

	// The citations are on the filtered page — behind a text too.
	for _, f := range []EpisodeFilter{{Actor: actorA}, {Text: "friday"}} {
		states, _, err := r.ListEpisodeStates(ctx, b.ID, f, 10)
		require.NoError(t, err)
		byID := map[int64]EpisodeState{}
		for _, s := range states {
			byID[s.ID] = s
		}
		assert.Equal(t, []string{pathOpsDeploy}, byID[one].CitedBy)
		if cited, ok := byID[three]; ok {
			assert.Equal(t, []string{}, cited.CitedBy, "an empty list, never nil")
		}
	}

	// Nothing and no limit: an empty page, not nil.
	states, total, err = r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{Text: "nowhere"}, 10)
	require.NoError(t, err)
	assert.Empty(t, states)
	assert.NotNil(t, states)
	assert.Zero(t, total)
	states, total, err = r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{}, 0)
	require.NoError(t, err)
	assert.Nil(t, states)
	assert.Zero(t, total)
}

// The text's walk reads the bundle's notes page by page behind one bound:
// a match behind the first page is found, counted once, and the page is
// still the newest of them.
func TestListEpisodeStatesTextWalksPages(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	b := seedBundle(t, r, slugOps)
	walk := episodeWalk
	episodeWalk = 2
	t.Cleanup(func() { episodeWalk = walk })
	for i := range 7 {
		_, err := r.InsertEpisode(ctx, b.ID, "note "+string(rune('a'+i))+" of the log", actorAgent, nil)
		require.NoError(t, err)
	}
	_, _, err := r.MarkEpisodesConsolidated(ctx, b.ID, []int64{1}, "noop", nil, "", nil)
	require.NoError(t, err)

	// The newest three, by a text every note holds; the total is the seven.
	states, total, err := r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{Text: "of the log"}, 3)
	require.NoError(t, err)
	require.Len(t, states, 3)
	assert.Equal(t, []int64{7, 6, 5}, []int64{states[0].ID, states[1].ID, states[2].ID})
	assert.Equal(t, 7, total)

	// Behind the waiting flag the walk reads six, and says so.
	states, total, err = r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{Text: "note", Waiting: true}, 10)
	require.NoError(t, err)
	require.Len(t, states, 6)
	assert.Equal(t, 6, total)
	assert.Equal(t, []int64{7, 6, 5, 4, 3, 2}, []int64{states[0].ID, states[1].ID, states[2].ID, states[3].ID, states[4].ID, states[5].ID},
		"the marked note is behind neither the text nor the flag")
}

// The mark's names are on the row: an applied mark's paths, a review's
// task; a noop's and an unmarked note's are empty — and nothing named is
// nothing said in the JSON.
func TestEpisodeStatesCarryTheMarksNames(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	b := seedBundle(t, r, slugOps)
	one := insertEpisode(t, r, b.ID, "one")
	two := insertEpisode(t, r, b.ID, "two")
	three := insertEpisode(t, r, b.ID, "three")
	four := insertEpisode(t, r, b.ID, "four")
	_, _, err := r.MarkEpisodesConsolidated(ctx, b.ID, []int64{one}, "applied", []string{"a/x", "a/y"}, "", nil)
	require.NoError(t, err)
	_, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{two}, "review", nil, "tasks/t1", nil)
	require.NoError(t, err)
	_, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{three}, "noop", nil, "", nil)
	require.NoError(t, err)

	states, _, err := r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{}, 10)
	require.NoError(t, err)
	byID := map[int64]EpisodeState{}
	for _, s := range states {
		byID[s.ID] = s
	}
	assert.Equal(t, []string{"a/x", "a/y"}, byID[one].Paths, "what the applied mark wrote")
	assert.Empty(t, byID[one].Task)
	assert.Equal(t, "tasks/t1", byID[two].Task, "what the review named")
	assert.Empty(t, byID[two].Paths)
	assert.Empty(t, byID[three].Paths, "a noop names nothing")
	assert.Empty(t, byID[three].Task)
	assert.Empty(t, byID[four].Paths, "an unmarked note")
	assert.Empty(t, byID[four].Task)
	raw, err := json.Marshal(byID[four])
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "paths")
	assert.NotContains(t, string(raw), `"task"`)
	raw, err = json.Marshal(byID[two])
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"task":"tasks/t1"`)
}

// A window has two bounds and both are inclusive — at or since, at or until
// — and each stands on its own: the page is the log's page, newest first,
// whatever bounds are given, cut at the limit, and the total is every
// match; a start after the end matches nothing, as a start in the future
// does. The rows are seeded across days on the test's own clock: a real
// write takes happened_at from the server.
func TestListEpisodeStatesWindow(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	b := seedBundle(t, r, slugOps)
	noon := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	at := func(days, hours int) time.Time {
		return noon.Add(time.Duration(days*24+hours) * time.Hour)
	}
	for seq, when := range []time.Time{noon, at(0, 1), at(2, 2), at(3, 0), at(5, 0)} {
		seedRow(ctx, t, r, helixdb.LabelEpisode, "happened_at", int64(seq+1), when.UnixMilli(), helix.Props{
			helix.Prop("bundle_id", helix.ExprVal(b.ID)), helix.Prop(propContent, helix.ExprVal("a note")),
			helix.Prop("actor", helix.ExprVal("ann")), helix.Prop("pending", helix.ExprVal(true)),
		})
	}
	cases := []struct {
		name  string
		f     EpisodeFilter
		want  []int64
		total int
	}{
		{"no bound: the log's page", EpisodeFilter{}, []int64{5, 4, 3, 2, 1}, 5},
		{"an end on the last row is inclusive", EpisodeFilter{Until: at(5, 0)}, []int64{5, 4, 3, 2, 1}, 5},
		{"an end cuts the rows after it", EpisodeFilter{Until: at(0, 1)}, []int64{2, 1}, 2},
		{"a start alone", EpisodeFilter{Since: at(2, 2)}, []int64{5, 4, 3}, 3},
		{"the two bounds: the end's page", EpisodeFilter{Since: noon, Until: at(0, 1)}, []int64{2, 1}, 2},
		{"a window across days", EpisodeFilter{Since: at(2, 2), Until: at(3, 0)}, []int64{4, 3}, 2},
		{"an end before the first row", EpisodeFilter{Until: noon.Add(-time.Millisecond)}, []int64{}, 0},
		{"a start after the end", EpisodeFilter{Since: at(4, 0), Until: at(1, 0)}, []int64{}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			states, total, err := r.ListEpisodeStates(ctx, b.ID, tc.f, 10)
			require.NoError(t, err)
			assert.Equal(t, tc.total, total, "the total is every match")
			ids := make([]int64, 0, len(states))
			for i := range states {
				ids = append(ids, states[i].ID)
			}
			assert.Equal(t, tc.want, ids, "newest first")
		})
	}
	states, total, err := r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{Until: at(0, 1)}, 1)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, int64(2), states[0].ID, "the page is cut at the limit")
	assert.Equal(t, 2, total, "the total is not")
}

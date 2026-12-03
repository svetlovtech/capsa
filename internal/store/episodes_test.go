package store

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/testdb"
)

func insertEpisode(t *testing.T, r *Repo, bundleID, content string) int64 {
	t.Helper()
	id, err := r.InsertEpisode(t.Context(), bundleID, content, "agent", nil)
	require.NoError(t, err)
	return id
}

func episodeState(t *testing.T, r *Repo, id int64) (outcome string, consolidated, vector bool) {
	t.Helper()
	require.NoError(t, r.db.QueryRow(t.Context(),
		`SELECT outcome, consolidated_at IS NOT NULL, embedding IS NOT NULL FROM memory_episodes WHERE id = $1`, id).
		Scan(&outcome, &consolidated, &vector))
	return outcome, consolidated, vector
}

// The queue from end to end at the repository: an episode waits without a
// vector, gets one, has neighbours, is cited, and leaves the queue with its
// outcome and no vector — once.
func TestEpisodeQueue(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	one := insertEpisode(t, r, b.ID, "Прямой SSH запрещён, всё через ansible")
	two := insertEpisode(t, r, b.ID, "Деплой идёт через ansible на contabo-main")
	three := insertEpisode(t, r, b.ID, "Аренда квартир, порт 8110")

	queue, err := r.ListEpisodeQueue(ctx, b.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, queue, 3)
	assert.Equal(t, []int64{one, two, three}, []int64{queue[0].ID, queue[1].ID, queue[2].ID}, "id order, the oldest first")
	assert.Equal(t, "Прямой SSH запрещён, всё через ansible", queue[0].Content, "opened")
	assert.Equal(t, "agent", queue[0].Actor)
	assert.Nil(t, queue[0].Vector, "no vector yet")
	n, oldest, err := r.CountEpisodeQueue(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	assert.Equal(t, queue[0].HappenedAt, oldest, "the oldest waiting episode is the first in the queue")
	waiting, err := r.CountWaitingEpisodes(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, waiting, "over every bundle: the console's figure")
	rest, err := r.ListEpisodeQueue(ctx, b.ID, queue[1].ID, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{three}, []int64{rest[0].ID}, "the cursor resumes after the last id")

	unembedded, err := r.ListUnembeddedEpisodes(ctx, b.ID, "fake-a", 10)
	require.NoError(t, err)
	assert.Len(t, unembedded, 3)
	unembedded, err = r.ListUnembeddedEpisodes(ctx, "", "fake-a", 10)
	require.NoError(t, err)
	assert.Len(t, unembedded, 3, "no bundle: every bundle's backlog, the worker's pass")

	// Every vector is checked before anything is written.
	err = r.SetEpisodeEmbeddings(ctx, []int64{one, two}, "fake-a", [][]float32{unit(0)})
	require.Error(t, err, "an id per vector")
	bad := unit(0)
	bad[5] = float32(math.NaN())
	err = r.SetEpisodeEmbeddings(ctx, []int64{one, two}, "fake-a", [][]float32{unit(0), bad})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unusable vector")
	_, _, hasVector := episodeState(t, r, one)
	assert.False(t, hasVector, "nothing was written")
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{one, two, three}, "fake-a", [][]float32{unit(0), unit(0), unit(1)}))
	queue, err = r.ListEpisodeQueue(ctx, b.ID, 0, 10)
	require.NoError(t, err)
	assert.Len(t, queue[0].Vector, VectorDim)
	assert.InDelta(t, 1, queue[0].Vector[0], 1e-6, "the vector reads back as numbers")
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "fake-a", 10)
	require.NoError(t, err)
	assert.Empty(t, unembedded, "nothing waits for this model")
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "fake-b", 10)
	require.NoError(t, err)
	assert.Len(t, unembedded, 3, "another model's vectors are pending again: the whole queue, after a switch")
	for _, e := range unembedded {
		assert.Equal(t, "fake-a", e.Model)
	}

	// A vector another model made is no direction to compare by: the rent
	// note, re-made by model B, has no sibling among model A's notes.
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{three}, "fake-b", [][]float32{unit(0)}))
	refs, err := r.EpisodeNeighbors(ctx, b.ID, []int64{three}, 2)
	require.NoError(t, err)
	assert.Empty(t, refs[three])
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{three}, "fake-a", [][]float32{unit(1)}))

	// Neighbours: the two ansible notes are each other's nearest; the rent
	// note is orthogonal to both, and ties break by id.
	refs, err = r.EpisodeNeighbors(ctx, b.ID, []int64{one, three}, 2)
	require.NoError(t, err)
	assert.Equal(t, []EpisodeRef{{ID: two, Score: 1}, {ID: three, Score: 0}}, refs[one])
	assert.Equal(t, []EpisodeRef{{ID: one, Score: 0}, {ID: two, Score: 0}}, refs[three])
	refs, err = r.EpisodeNeighbors(ctx, b.ID, nil, 2)
	require.NoError(t, err)
	assert.Empty(t, refs)

	// Citations: a concept cites two episodes; an id of another bundle, or
	// one that is not there, is not linked — a link never crosses a bundle.
	c := seedConcept(t, r, b.ID, "ops/deploy", "body", nil)
	other := seedBundle(t, r, "ops")
	foreign := insertEpisode(t, r, other.ID, "another bundle's episode")
	require.NoError(t, r.ReplaceEpisodeSources(ctx, c.ID, []int64{one, three, foreign, 1 << 40}))
	paths, err := r.CitedBy(ctx, b.ID, []int64{one, two, three, foreign})
	require.NoError(t, err)
	assert.Equal(t, map[int64][]string{one: {"ops/deploy"}, three: {"ops/deploy"}}, paths)
	states, err := r.ListEpisodeStates(ctx, b.ID, 10)
	require.NoError(t, err)
	require.Len(t, states, 3)
	assert.Equal(t, three, states[0].ID, "newest first")
	assert.Equal(t, []string{"ops/deploy"}, states[0].CitedBy)
	assert.Nil(t, states[0].ConsolidatedAt)
	assert.Empty(t, states[0].Outcome, "waiting")
	assert.Equal(t, "Аренда квартир, порт 8110", states[0].Content, "opened")

	// The mark: once, with the outcome and no vector; the row names the
	// episodes, the outcome and the paths the service hands in.
	marked, already, err := r.MarkEpisodesConsolidated(ctx, b.ID, []int64{two, one}, "applied",
		&AuditRow{Actor: "agent", Action: "episode.consolidate", Extra: map[string]any{"paths": []string{"ops/deploy"}}})
	require.NoError(t, err)
	assert.Equal(t, []int64{one, two}, marked, "in id order")
	assert.Empty(t, already)
	outcome, consolidated, hasVector := episodeState(t, r, one)
	assert.Equal(t, "applied", outcome)
	assert.True(t, consolidated)
	assert.False(t, hasVector, "the backlog vector was temporary")
	audit, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, audit, 1)
	assert.Equal(t, "episode.consolidate", audit[0].Action)
	assert.JSONEq(t, fmt.Sprintf(`{"episodes": [%d, %d], "outcome": "applied", "paths": ["ops/deploy"]}`, one, two), string(audit[0].Detail),
		"identifiers only")
	marked, already, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{one, two}, "applied", nil)
	require.NoError(t, err)
	assert.Empty(t, marked)
	assert.Equal(t, []int64{one, two}, already, "idempotent: a retried mark is safe")

	// A foreign id refuses the call and nothing is marked.
	marked, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{three, foreign}, "noop", nil)
	require.ErrorIs(t, err, ErrNotFound)
	assert.Empty(t, marked)
	_, consolidated, _ = episodeState(t, r, three)
	assert.False(t, consolidated, "the whole call went back")
	_, consolidated, _ = episodeState(t, r, foreign)
	assert.False(t, consolidated)

	// A row that cannot be written takes the mark back with it.
	_, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{three}, "noop", &AuditRow{TokenID: "not a uuid", Actor: "agent", Action: "episode.consolidate"})
	require.Error(t, err)
	_, consolidated, _ = episodeState(t, r, three)
	assert.False(t, consolidated)
	n, _, err = r.CountEpisodeQueue(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the rent note still waits")
	_, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, nil, "noop", nil)
	require.Error(t, err)

	// A concept deleted takes its citations; so does an episode.
	seedConcept(t, r, other.ID, "ops/x", "body", nil)
	require.NoError(t, r.ReplaceEpisodeSources(ctx, c.ID, nil))
	paths, err = r.CitedBy(ctx, b.ID, []int64{one, three})
	require.NoError(t, err)
	assert.Empty(t, paths, "the table follows the file: no key, no links")
}

func TestEpisodeStatementsAgainstAClosedDatabase(t *testing.T) {
	pool := testdb.New(t)
	pool.Close()
	r := New(pool)
	ctx := t.Context()
	tests := []struct {
		name string
		call func() error
	}{
		{"ListEpisodeQueue", func() error { _, err := r.ListEpisodeQueue(ctx, bundleIDZero, 0, 1); return err }},
		{"ListUnembeddedEpisodes", func() error { _, err := r.ListUnembeddedEpisodes(ctx, "", "m", 1); return err }},
		{"SetEpisodeEmbeddings", func() error { return r.SetEpisodeEmbeddings(ctx, []int64{1}, "m", [][]float32{unit(0)}) }},
		{"EpisodeNeighbors", func() error { _, err := r.EpisodeNeighbors(ctx, bundleIDZero, []int64{1}, 2); return err }},
		{"CountEpisodeQueue", func() error { _, _, err := r.CountEpisodeQueue(ctx, bundleIDZero); return err }},
		{"CountWaitingEpisodes", func() error { _, err := r.CountWaitingEpisodes(ctx); return err }},
		{"MarkEpisodesConsolidated", func() error {
			_, _, err := r.MarkEpisodesConsolidated(ctx, bundleIDZero, []int64{1}, "noop", nil)
			return err
		}},
		{"CitedBy", func() error { _, err := r.CitedBy(ctx, bundleIDZero, []int64{1}); return err }},
		{"EpisodeIDsOfBundle", func() error { _, err := r.EpisodeIDsOfBundle(ctx, bundleIDZero, []int64{1}); return err }},
		{"ReplaceEpisodeSources", func() error { return r.ReplaceEpisodeSources(ctx, 1, []int64{1}) }},
		{"ListEpisodeStates", func() error { _, err := r.ListEpisodeStates(ctx, bundleIDZero, 1); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			require.Error(t, err)
			assert.True(t, strings.Contains(err.Error(), "closed pool"), "the cause is named: %v", err)
		})
	}
	ids, err := r.EpisodeIDsOfBundle(ctx, bundleIDZero, nil)
	require.NoError(t, err)
	assert.Empty(t, ids)
}

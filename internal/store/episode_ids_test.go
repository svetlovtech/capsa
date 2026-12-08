package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The waiting episodes among the ids, in id order whatever order the ids
// came in: one marked is left out, with its vector, and another bundle's
// is never an answer.
func TestEpisodesByIDReturnsTheWaitingOnesInIdOrder(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb, other := seedBundle(t, r, "kb"), seedBundle(t, r, "other")
	ids := make([]int64, 0, 3)
	for _, text := range []string{"first", "second", "third"} {
		id, err := r.InsertEpisode(ctx, kb.ID, text, "seeder", nil)
		require.NoError(t, err)
		ids = append(ids, id)
	}
	foreign, err := r.InsertEpisode(ctx, other.ID, "elsewhere", "seeder", nil)
	require.NoError(t, err)
	_, _, err = r.MarkEpisodesConsolidated(ctx, kb.ID, ids[1:2], "noop", nil, "", nil)
	require.NoError(t, err)

	found, err := r.EpisodesByID(ctx, kb.ID, []int64{ids[2], foreign, ids[0], ids[1], 1 << 40})
	require.NoError(t, err)
	require.Len(t, found, 2)
	assert.Equal(t, []int64{ids[0], ids[2]}, []int64{found[0].ID, found[1].ID}, "in id order: the marked and the foreign left out")
	assert.Equal(t, "first", found[0].Content)

	none, err := r.EpisodesByID(ctx, kb.ID, nil)
	require.NoError(t, err)
	assert.Empty(t, none)
}

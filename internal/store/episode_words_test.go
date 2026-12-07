package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// SearchEpisodeWords finds a bundle's waiting episodes by their words, best
// first, over the engine's own BM25 index on the episode's content: an
// episode marked handled is in no answer, another bundle's are not found,
// nothing is embedded for it, and a text with no letter or digit names
// nothing.
func TestSearchEpisodeWordsFindsTheWaitingEpisodes(t *testing.T) {
	r := New(testdb.New(t))
	ctx := t.Context()
	b, other := seedBundle(t, r, "kb"), seedBundle(t, r, slugOther)
	harbor := insertEpisode(t, r, b.ID, "harbor lighthouse registry instance health")
	twice := insertEpisode(t, r, b.ID, "harbor harbor lighthouse registry") //nolint:dupword // said twice on purpose: the term frequency ranks it first
	rent := insertEpisode(t, r, b.ID, "rent apartments port eight thousand")
	insertEpisode(t, r, other.ID, "harbor lighthouse rent")
	marked := insertEpisode(t, r, b.ID, "harbor rent lighthouse")

	hits, err := r.SearchEpisodeWords(ctx, b.ID, "harbor", 10)
	require.NoError(t, err)
	ids := make([]int64, 0, len(hits))
	for i := range hits {
		ids = append(ids, hits[i].ID)
		assert.Greater(t, hits[i].Score, float32(0), "a hit carries its BM25 score")
		assert.Equal(t, b.ID, hits[i].BundleID)
		assert.Nil(t, hits[i].Vector, "the words embed nothing: no vector was made for the finding")
	}
	// Before the mark every waiting episode with the word is a hit: the one
	// that says it twice first, the other bundle's never.
	assert.Equal(t, []int64{twice, marked, harbor}, ids, "best first; another bundle's episode is not found")
	assert.Equal(t, "harbor harbor lighthouse registry", hits[0].Content) //nolint:dupword // the same text, read back

	_, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{marked}, "noop", nil, "", nil)
	require.NoError(t, err)
	hits, err = r.SearchEpisodeWords(ctx, b.ID, "harbor", 10)
	require.NoError(t, err)
	ids = ids[:0]
	for i := range hits {
		ids = append(ids, hits[i].ID)
	}
	assert.Equal(t, []int64{twice, harbor}, ids, "an episode marked handled is in no answer")

	hits, err = r.SearchEpisodeWords(ctx, b.ID, "harbor", 1)
	require.NoError(t, err)
	assert.Len(t, hits, 1, "at most limit")
	assert.Equal(t, twice, hits[0].ID)

	hits, err = r.SearchEpisodeWords(ctx, b.ID, "rent", 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{rent}, episodeWordIDs(hits), "the episode that alone says the word; the marked one is gone")

	for _, text := range []string{"??? !!!", ""} {
		hits, err = r.SearchEpisodeWords(ctx, b.ID, text, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "%q names no term", text)
	}
	hits, err = r.SearchEpisodeWords(ctx, b.ID, "ansible", 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "a word no waiting episode says")
	_, _, vector := episodeState(t, r, harbor)
	assert.False(t, vector, "a search embedded nothing")
}

// A bundle that is not there finds nothing: an empty answer, not an error.
func TestSearchEpisodeWordsOfAnUnknownBundleIsEmpty(t *testing.T) {
	r := New(testdb.New(t))
	hits, err := r.SearchEpisodeWords(t.Context(), "00000000-0000-0000-0000-000000000000", "harbor", 10)
	require.NoError(t, err)
	assert.Empty(t, hits)
}

func episodeWordIDs(hits []EpisodeWordHit) []int64 {
	out := make([]int64, 0, len(hits))
	for i := range hits {
		out = append(out, hits[i].ID)
	}
	return out
}

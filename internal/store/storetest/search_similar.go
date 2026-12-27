package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Similar is the suite of the similar-words fallback: when the word search answers no row, the chunks nearest to
// the query answer — over the normalised words, inside the same filter, and with nothing else asked.
func Similar(t *testing.T, newStore Factory) {
	t.Helper()

	// A query one letter off a word finds no row by the word search and the chunk by the fallback, the most
	// similar first. With the normalisation off nothing is answered: the fallback reads the normalised column.
	t.Run("a query one letter off a word", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		r.SetNormalisedWords(true)
		kb := seedBundle(t, r, "kb")
		seedConcept(t, r, kb, &concept{path: "backup/nightly", chunks: []store.ChunkInput{{Text: "nightly backup"}}})
		seedConcept(t, r, kb, &concept{path: "deploy/rollout", chunks: []store.ChunkInput{{Text: "rollout by region"}}})
		in := &store.Filter{BundleID: kb.ID}

		const off = "backp"
		hits, err := r.SearchFTS(ctx, off, in, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "the word search matches a word whole")

		hits, err = r.SearchSimilar(ctx, off, in)
		require.NoError(t, err)
		require.Len(t, hits, 1, "the fallback finds the chunk by the nearest words")
		assert.Equal(t, "backup/nightly", hits[0].Path)
		assert.Greater(t, hits[0].Score, float32(0))
		assert.LessOrEqual(t, hits[0].Score, float32(1))

		// The filter the two searches share: another bundle is not read, a bundle outside the restriction answers
		// nothing, and a text that names no term asks nothing.
		other := seedBundle(t, r, "other")
		seedConcept(t, r, other, &concept{path: "backup/nightly", chunks: []store.ChunkInput{{Text: "nightly backup"}}})
		hits, err = r.SearchSimilar(ctx, off, &store.Filter{BundleID: other.ID})
		require.NoError(t, err)
		require.Len(t, hits, 1, "the other bundle's chunk answers inside its own bundle")
		assert.Equal(t, other.Slug, hits[0].BundleSlug)
		hits, err = r.SearchSimilar(ctx, off, &store.Filter{BundleIDs: []string{kb.ID}})
		require.NoError(t, err)
		assert.Len(t, hits, 1, "a restriction holds the fallback as it holds the searches")
		hits, err = r.SearchSimilar(ctx, off, &store.Filter{BundleID: other.ID, BundleIDs: []string{kb.ID}})
		require.NoError(t, err)
		assert.Empty(t, hits, "a bundle outside the restriction answers nothing")
		hits, err = r.SearchSimilar(ctx, " . ", in)
		require.NoError(t, err)
		assert.Empty(t, hits, "no term, no answer")

		// Off: the column is not read.
		r.SetNormalisedWords(false)
		hits, err = r.SearchSimilar(ctx, off, in)
		require.NoError(t, err)
		assert.Empty(t, hits, "the normalisation off answers nothing")
	})

	// The current concepts alone answer, and a tag is a filter on the fallback as on the searches.
	t.Run("the filter of the searches holds", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		r.SetNormalisedWords(true)
		kb := seedBundle(t, r, "kb")
		seedConcept(t, r, kb, &concept{path: "stable/backup", tags: []string{"ops"}, chunks: []store.ChunkInput{{Text: "nightly backup"}}})
		seedConcept(t, r, kb, &concept{path: "old/backup", status: "deprecated", chunks: []store.ChunkInput{{Text: "nightly backup"}}})
		const off = "backp"
		hits, err := r.SearchSimilar(ctx, off, &store.Filter{BundleID: kb.ID})
		require.NoError(t, err)
		assert.Equal(t, []string{"stable/backup"}, hitPaths(hits), "a deprecated concept is not current knowledge")
		hits, err = r.SearchSimilar(ctx, off, &store.Filter{BundleID: kb.ID, Tags: []string{"none"}})
		require.NoError(t, err)
		assert.Empty(t, hits, "a tag no concept carries answers nothing")
	})

	// A chunk that waits for its normalised words is never a candidate: written with the setting off, its column
	// stands empty, and the fallback answers nothing to a word one letter off its own until the pass has made its
	// words — then the chunk, as a chunk of the store's rule.
	t.Run("a chunk that waits is never a candidate", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		r.SetNormalisedWords(false)
		seedConcept(t, r, kb, &concept{path: "backup/nightly", chunks: []store.ChunkInput{{Text: "nightly backup"}}})
		r.SetNormalisedWords(true)
		in := &store.Filter{BundleID: kb.ID}

		const off = "backp"
		hits, err := r.SearchSimilar(ctx, off, in)
		require.NoError(t, err)
		assert.Empty(t, hits, "the chunk waits for its words: nothing is answered")

		made, _, more, err := r.FillTextNorm(ctx, "", 100)
		require.NoError(t, err)
		assert.Equal(t, 1, made)
		assert.False(t, more)
		hits, err = r.SearchSimilar(ctx, off, in)
		require.NoError(t, err)
		assert.Equal(t, []string{"backup/nightly"}, hitPaths(hits), "its words made, the chunk is a candidate")
	})
}

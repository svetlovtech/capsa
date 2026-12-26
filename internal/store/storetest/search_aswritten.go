package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// AsWritten is the suite of the word search's standby, the words as written: when the normalised words answer no
// row, the plain index — the BM25 over a chunk's text as written — is asked with the text as written, over the
// same filter. It answers nothing where its answer would be the word search's own: the normalisation off, or a
// chunk waiting for its normalised words.
func AsWritten(t *testing.T, newStore Factory) {
	t.Helper()

	// The normaliser cuts an identifier where a capital stands: memoryList is `memory list` in the normalised words
	// and one term in the text. Asked glued and in lower case the normalised words find nothing and the plain index
	// answers the chunk; the filter of the searches holds on the standby as on them.
	t.Run("a word the normaliser cannot cut", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		seedConcept(t, r, kb, &concept{path: "api/list", chunks: []store.ChunkInput{{Text: "memoryList answers the concepts a token may read."}}})
		seedConcept(t, r, kb, &concept{path: "backup/nightly", chunks: []store.ChunkInput{{Text: "nightly backup"}}})
		in := &store.Filter{BundleID: kb.ID}
		const glued = "memorylist"

		// Off: the word search reads the text and finds the identifier itself — the standby would answer the same.
		hits, err := r.SearchFTS(ctx, glued, in, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"api/list"}, hitPaths(hits), "off: the word search reads the text as written")
		hits, err = r.SearchFTSAsWritten(ctx, glued, in, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "the normalisation off: no statement, no row")

		// On, and a chunk of the store waits for its normalised words: the word search reads the text still, and the
		// standby answers nothing — it would be asked what was asked already.
		r.SetNormalisedWords(true)
		hits, err = r.SearchFTS(ctx, glued, in, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"api/list"}, hitPaths(hits), "a chunk waiting: the word search reads the text")
		hits, err = r.SearchFTSAsWritten(ctx, glued, in, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "a chunk waiting for its words: no statement, no row")

		// The pass made the words: the word search reads the column and finds nothing — `memory list` is not one
		// term — and the standby answers the chunk, alone and at the first place.
		made, _, more, err := r.FillTextNorm(ctx, "", 100)
		require.NoError(t, err)
		assert.Equal(t, 2, made)
		assert.False(t, more)
		hits, err = r.SearchFTS(ctx, glued, in, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "the normalised words cannot match the identifier glued")
		hits, err = r.SearchFTSAsWritten(ctx, glued, in, 10)
		require.NoError(t, err)
		require.Len(t, hits, 1, "the plain index finds the identifier as it stands in the text")
		assert.Equal(t, "api/list", hits[0].Path)
		assert.Greater(t, hits[0].Score, float32(0), "a match's score stands over zero")

		// The filter the two searches share: another bundle inside its own, a bundle outside the restriction
		// nothing, a text that names no term nothing, and no width nothing.
		other := seedBundle(t, r, "other")
		seedConcept(t, r, other, &concept{path: "api/list", chunks: []store.ChunkInput{{Text: "memoryList answers."}}})
		hits, err = r.SearchFTSAsWritten(ctx, glued, &store.Filter{BundleID: other.ID}, 10)
		require.NoError(t, err)
		require.Len(t, hits, 1, "the other bundle's chunk answers inside its own bundle")
		assert.Equal(t, other.Slug, hits[0].BundleSlug)
		hits, err = r.SearchFTSAsWritten(ctx, glued, &store.Filter{BundleIDs: []string{kb.ID}}, 10)
		require.NoError(t, err)
		assert.Len(t, hits, 1, "a restriction holds the standby as it holds the searches")
		hits, err = r.SearchFTSAsWritten(ctx, glued, &store.Filter{BundleID: other.ID, BundleIDs: []string{kb.ID}}, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "a bundle outside the restriction answers nothing")
		hits, err = r.SearchFTSAsWritten(ctx, " . ", in, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "no term, no answer")
		hits, err = r.SearchFTSAsWritten(ctx, glued, in, 0)
		require.NoError(t, err)
		assert.Empty(t, hits, "no width, no answer")
	})
}

package storetest

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The word search's opt-in normalisation (CAPSA_FTS_NORM): what a write carries under it, what the search reads,
// and the pass that makes the normalised words of what was written before it was turned on.

// fillBatchOfStore is one more than the chunks a statement of the fill sets: a concept of so many is filled by two.
const fillBatchOfStore = 201

// NormalisedWords is the suite of the word search's opt-in normalisation, for a store whose switch builds the
// index the normalised search reads: turned on, the search finds what a write carries from then on.
func NormalisedWords(t *testing.T, newStore Factory) {
	t.Helper()

	// With the setting off nothing changes: a write leaves the normalised column alone and the word search reads a
	// chunk's text, whole words in the form they were written. With it on, a write carries the column — the heading
	// and the text, normalised — and a query in another case finds the chunk, the heading's words included; an
	// identifier splits as before. Off again, the search reads the text.
	t.Run("the normalised words are on and off", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		const text = "Резервная копия журнала настраивается файлом backend_runet_ip."
		in := &store.Filter{BundleID: kb.ID}

		// Off.
		seedConcept(t, r, kb, &concept{path: "off/one", chunks: []store.ChunkInput{{Heading: "H", Text: text}}})
		for query, want := range map[string]int{wordReserve: 1, queryBackend: 1, wordReservnoy: 0, "копией": 0, "H": 0} {
			hits, err := r.SearchFTS(ctx, query, in, 10)
			require.NoError(t, err, query)
			assert.Len(t, hits, want, "off: %q", query)
		}

		// On: the write carries the column, made from the heading and the text.
		r.SetNormalisedWords(true)
		seedConcept(t, r, kb, &concept{path: "on/one", chunks: []store.ChunkInput{{Heading: "Ошибки восстановления", Text: text}}})
		for query, want := range map[string]int{
			wordReservnoy: 1, "копией": 1, "журналом": 1, "настраиваются": 1, // another case, another form
			"восстановлении": 1, wordError: 1, // the heading, which the text alone never matched
			queryBackend: 1, termBackendRunetIP: 1, "runet-ip": 1, // an identifier as before
			wordReserve: 1, // the chunk written off is not seen: it has no normalised words
		} {
			hits, err := r.SearchFTS(ctx, query, in, 10)
			require.NoError(t, err, query)
			assert.Len(t, hits, want, "on: %q", query)
			if want == 1 {
				assert.Equal(t, []string{"on/one"}, hitPaths(hits), "on: %q", query)
			}
		}

		// Off again: the search reads the text, and sees the chunk written on by its words as they are.
		r.SetNormalisedWords(false)
		for query, want := range map[string]int{wordReservnoy: 0, wordReserve: 2, "восстановлении": 0} {
			hits, err := r.SearchFTS(ctx, query, in, 10)
			require.NoError(t, err, query)
			assert.Len(t, hits, want, "off again: %q", query)
		}
	})

	// A mixed store: with the setting on, a chunk written before it has no normalised words and the normalised
	// search does not see it; FillTextNorm makes them, and the search finds it. The pass walks the concepts on
	// their keys, behind a cursor, and answers where it stopped. No audit row is written.
	t.Run("the fill makes the words of what was written before", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		in := &store.Filter{BundleID: kb.ID}
		seedConcept(t, r, kb, &concept{path: pathOldOne, chunks: []store.ChunkInput{{Heading: "Нормализация", Text: "Нормализация текста настроена"}}})
		seedConcept(t, r, kb, &concept{path: "old/two", chunks: []store.ChunkInput{{Heading: "Zagolovok", Text: "Архив журналов обновляется"}}})
		assert.Equal(t, []string{pathOldOne}, hitPaths(mustFTS(t, r, "нормализация", in)), "off: the word as written")

		// On: neither chunk is seen by the normalised search — both were written before the setting.
		r.SetNormalisedWords(true)
		assert.Empty(t, mustFTS(t, r, "нормализация", in), "no normalised words yet")
		assert.Empty(t, mustFTS(t, r, "архив", in), "no normalised words yet")
		// The pass, a page of one concept: one chunk a call, the cursor the key of the last concept of the page —
		// and a full page may have more after it.
		made, last, more, err := r.FillTextNorm(ctx, "", 1)
		require.NoError(t, err)
		assert.Equal(t, 1, made)
		assert.True(t, more, "a full page")
		made, last2, _, err := r.FillTextNorm(ctx, last, 1)
		require.NoError(t, err)
		assert.Equal(t, 1, made)
		assert.Greater(t, last2, last)
		made, _, more, err = r.FillTextNorm(ctx, last2, 1)
		require.NoError(t, err)
		assert.Zero(t, made, "nothing left")
		assert.False(t, more, "an empty page is the end")
		assert.Equal(t, []string{pathOldOne}, hitPaths(mustFTS(t, r, "нормализации", in)), "another case, after the pass")
		assert.Equal(t, []string{"old/two"}, hitPaths(mustFTS(t, r, "архивом журналов", in)))

		// Off again: the search reads the text.
		r.SetNormalisedWords(false)
		assert.Empty(t, mustFTS(t, r, "нормализации", in))
		assert.Equal(t, []string{pathOldOne}, hitPaths(mustFTS(t, r, "нормализация", in)))
		// A page of nothing is nothing.
		made, last, more, err = r.FillTextNorm(ctx, "kb", 0)
		require.NoError(t, err)
		assert.Zero(t, made)
		assert.Equal(t, "kb", last)
		assert.False(t, more)
	})

	// A page of the fill holds a concept whole, however many of its chunks lack the words: one concept of more
	// chunks than one statement sets is filled by two statements, and answers them all.
	t.Run("a page of the fill holds a concept whole", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		chunks := make([]store.ChunkInput, fillBatchOfStore)
		for i := range chunks {
			chunks[i] = store.ChunkInput{Ord: i, Text: fmt.Sprintf("строка номер %d", i)}
		}
		seedConcept(t, r, kb, &concept{path: "notes/big", chunks: chunks})
		r.SetNormalisedWords(true)
		made, last, more, err := r.FillTextNorm(ctx, "", 1)
		require.NoError(t, err)
		assert.Equal(t, fillBatchOfStore, made, "%d chunks, in statements of one less at most", fillBatchOfStore)
		assert.Equal(t, "kb/notes/big", last)
		assert.True(t, more, "a full page: only the next one can say it was the last")
		made, _, more, err = r.FillTextNorm(ctx, last, 1)
		require.NoError(t, err)
		assert.Zero(t, made)
		assert.False(t, more, "nothing stands after it")
		// The last chunk of the concept is the one a page cut at a statement would have left: its own number
		// finds it, and no other.
		hits, err := r.SearchFTS(ctx, strconv.Itoa(fillBatchOfStore-1), &store.Filter{BundleID: kb.ID}, 10)
		require.NoError(t, err)
		require.Len(t, hits, 1, "the last chunk has its normalised words")
		assert.Equal(t, chunks[fillBatchOfStore-1].Text, hits[0].Text)
	})
}

// mustFTS is a word search that must stand.
func mustFTS(t *testing.T, r store.Store, query string, f *store.Filter) []store.Hit {
	t.Helper()
	hits, err := r.SearchFTS(t.Context(), query, f, 10)
	require.NoError(t, err, query)
	return hits
}

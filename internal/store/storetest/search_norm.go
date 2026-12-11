package storetest

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The word search's normalisation (CAPSA_FTS_NORM): what a write carries under it, what the search reads, and the
// pass that makes the normalised words of what was written before it was turned on — a chunk that waits for its
// column is found through its text until then, so the search never finds less than it did with the setting off.

// fillBatchOfStore is one more than the chunks a statement of the fill sets: a concept of so many is filled by two.
const fillBatchOfStore = 201

// NormalisedWords is the suite of the word search's normalisation, for a store whose switch builds the index the
// normalised search reads: turned on, the search finds what a write carries from then on.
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

		// On, and the write carries the column, made from the heading and the text. A chunk of the store waits — the
		// one written off — so the search reads the text and finds every chunk as it did off.
		r.SetNormalisedWords(true)
		seedConcept(t, r, kb, &concept{path: "on/one", chunks: []store.ChunkInput{{Heading: "Ошибки восстановления", Text: text}}})
		for query, want := range map[string]int{wordReserve: 2, queryBackend: 2, wordReservnoy: 0, "копией": 0, wordError: 0} {
			hits, err := r.SearchFTS(ctx, query, in, 10)
			require.NoError(t, err, query)
			assert.Len(t, hits, want, "on, a chunk waiting: %q", query)
		}
		// The pass made its words: the search reads the column, and a query in another case finds both chunks.
		made, _, more, err := r.FillTextNorm(ctx, "", 100)
		require.NoError(t, err)
		assert.Equal(t, 1, made)
		assert.False(t, more)
		for query, want := range map[string]int{
			wordReservnoy: 2, "копией": 2, "журналом": 2, "настраиваются": 2, // another case, another form
			"восстановлении": 1, wordError: 1, // the heading, which the text alone never matched
			queryBackend: 2, termBackendRunetIP: 2, "runet-ip": 2, // an identifier as before
			wordReserve: 2,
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

	// A mixed store: with the setting on, a chunk written before it has no normalised words — the count says how
	// many wait — and the search finds it through its text, as before the switch; FillTextNorm makes them, and the
	// search finds it through the column, in another case too. The pass walks the concepts on their keys, behind a
	// cursor, and answers where it stopped.
	t.Run("the fill makes the words of what was written before", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		in := &store.Filter{BundleID: kb.ID}
		seedConcept(t, r, kb, &concept{path: pathOldOne, chunks: []store.ChunkInput{{Heading: "Нормализация", Text: "Нормализация текста настроена"}}})
		seedConcept(t, r, kb, &concept{path: "old/two", chunks: []store.ChunkInput{{Heading: "Zagolovok", Text: "Архив журналов обновляется"}}})
		assert.Equal(t, []string{pathOldOne}, hitPaths(mustFTS(t, r, "нормализация", in)), "off: the word as written")

		// On: both chunks were written before the setting, and the search reads the text — each is found as it was
		// written, and the other case is not found yet: that is what the pass brings.
		r.SetNormalisedWords(true)
		waiting, err := r.CountChunksWithoutNorm(ctx)
		require.NoError(t, err)
		assert.Equal(t, 2, waiting)
		assert.Equal(t, []string{pathOldOne}, hitPaths(mustFTS(t, r, "нормализация", in)), "on, before the pass")
		assert.Empty(t, mustFTS(t, r, "нормализации", in), "another case waits for the pass")
		assert.Equal(t, []string{"old/two"}, hitPaths(mustFTS(t, r, "архив", in)), "on, before the pass")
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
		waiting, err = r.CountChunksWithoutNorm(ctx)
		require.NoError(t, err)
		assert.Zero(t, waiting)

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

	// After a pass the column is read. A chunk another process writes with the setting off has none, and is found
	// again through its text: the count says one waits from its write, and a store turned on once more asks with one
	// statement. The next pass makes its words, and the column is read again.
	t.Run("a chunk written with the setting off waits for the next pass", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		in := &store.Filter{BundleID: kb.ID}
		r.SetNormalisedWords(true)
		seedConcept(t, r, kb, &concept{path: "on/one", chunks: []store.ChunkInput{{Heading: "Ошибки восстановления", Text: "Резервная копия"}}})
		waiting, err := r.CountChunksWithoutNorm(ctx)
		require.NoError(t, err)
		assert.Zero(t, waiting, "a write under the setting carries the column")
		assert.Equal(t, []string{"on/one"}, hitPaths(mustFTS(t, r, wordReservnoy, in)), "nothing waits: the column is read")

		// The other process has the setting off: its write leaves the column empty.
		r.SetNormalisedWords(false)
		seedConcept(t, r, kb, &concept{path: "off/two", chunks: []store.ChunkInput{{Heading: "H", Text: "Резервная копия"}}})
		r.SetNormalisedWords(true)
		waiting, err = r.CountChunksWithoutNorm(ctx)
		require.NoError(t, err)
		assert.Equal(t, 1, waiting)
		assert.Empty(t, mustFTS(t, r, wordReservnoy, in), "a chunk waits: the text is read")
		assert.Len(t, mustFTS(t, r, wordReserve, in), 2, "both, as written")
		made, _, more, err := r.FillTextNorm(ctx, "", 100)
		require.NoError(t, err)
		assert.Equal(t, 1, made)
		assert.False(t, more)
		assert.Len(t, mustFTS(t, r, wordReservnoy, in), 2, "the column is read again")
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

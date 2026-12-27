package postgres

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The word search, the normalisation on, reads the text while a chunk of the database waits for its column and the
// column once none does — and asks again at a search once the answer has stood: a chunk another process wrote with
// the setting off is found again through its text, until a pass has made its words. Two stores on one database
// stand for the two processes; here every search asks again.
func TestASearchAsksAgainWhetherAChunkWaits(t *testing.T) {
	const (
		asWritten = "резервная"
		otherCase = "резервной"
	)
	s, db := wordsStore(t)
	ctx := t.Context()
	other, err := New(ctx, db)
	require.NoError(t, err)
	s.normRefresh = 0
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	in := &store.Filter{BundleID: b.ID}
	hits := func(query string) []store.Hit {
		t.Helper()
		h, err := s.SearchFTS(ctx, query, in, 10)
		require.NoError(t, err)
		return h
	}

	s.SetNormalisedWords(true)
	require.False(t, s.normWaiting.Load(), "turned on over a database where no chunk waits")
	writeNorm(t, s, b, "on/one", "H", "Резервная копия")
	made, _, more, err := s.FillTextNorm(ctx, "", 100)
	require.NoError(t, err)
	assert.Zero(t, made)
	assert.False(t, more)
	assert.False(t, s.normWaiting.Load(), "the pass's end asked, and no chunk waits")
	assert.Len(t, hits(otherCase), 1, "the column is read")

	// The other process has the setting off: its write leaves the column empty, and the search reads the text again.
	other.SetNormalisedWords(false)
	writeNorm(t, other, b, "off/two", "H", "Резервная копия")
	assert.Empty(t, hits(otherCase), "a chunk waits: the text is read, and the other case is not in it")
	assert.True(t, s.normWaiting.Load())
	assert.Len(t, hits(asWritten), 2, "both chunks, as written")

	// The count keeps the same answer, and the pass makes the chunk's words: the column is read again.
	n, err := s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	made, _, _, err = s.FillTextNorm(ctx, "", 100)
	require.NoError(t, err)
	assert.Equal(t, 1, made)
	assert.Len(t, hits(otherCase), 2, "the column again")
}

// The window. A process with the setting on keeps its answer «no chunk waits» for normRefreshEvery, thirty
// seconds, and no search of it asks again before that. A chunk a process with the setting off writes meanwhile
// has no text_norm, is in no normalised index, and the word search of the first does not find it — not even in
// the form it was written. The window closes when the store asks again, at a search once the answer has stood:
// the chunk is found through its text until a pass has made its words. The writer finds its own write from the
// write. This is the behaviour as it stands, named so that a change is seen, and not a promise to keep: the day
// the window closes for good, this test goes with it. The clock is moved by hand: no search waits the thirty
// seconds out, and no timing is measured.
func TestAChunkWrittenOffIsNotSeenWhileNoChunkWaits(t *testing.T) {
	const (
		onWords  = "Резервная копия"
		offWords = "Резервная ведомость"
		// offWord is in the chunk written off alone, as it was written; onCase is a word of the chunk written on
		// alone, in another form — found through the column alone; shared is in both, as written.
		offWord = "ведомость"
		onCase  = "копией"
		shared  = "резервная"
	)
	s, db := wordsStore(t)
	ctx := t.Context()
	other, err := New(ctx, db)
	require.NoError(t, err)
	s.normRefresh = time.Hour
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	in := &store.Filter{BundleID: b.ID}
	paths := func(st *Store, query string) []string {
		t.Helper()
		hits, err := st.SearchFTS(ctx, query, in, 10)
		require.NoError(t, err)
		out := make([]string, len(hits))
		for i, h := range hits {
			out[i] = h.Path
		}
		return out
	}
	// The answer has stood since the setting was turned on over a database where no chunk waits.
	s.SetNormalisedWords(true)
	require.False(t, s.normWaiting.Load())
	writeNorm(t, s, b, "on/one", "H", onWords)
	other.SetNormalisedWords(false)
	writeNorm(t, other, b, "off/two", "H", offWords)

	// The window: the column is read, and the chunk written off is not in it.
	assert.False(t, s.normWaiting.Load(), "no search has asked again")
	assert.Empty(t, paths(s, offWord), "the window: not found, even as it was written")
	assert.Equal(t, []string{"on/one"}, paths(s, onCase), "what this process wrote itself is found from the write")
	assert.Equal(t, []string{"off/two"}, paths(other, offWord), "the writer finds its own write from the write")

	// Thirty seconds have passed since the store last asked: its next search asks again, and reads the text.
	s.normChecked.Store(time.Now().Add(-s.normRefresh).UnixNano())
	assert.Equal(t, []string{"off/two"}, paths(s, offWord), "asked again: found through its text")
	assert.True(t, s.normWaiting.Load())
	assert.Empty(t, paths(s, onCase), "a chunk waits: the other form is not in the text")
	assert.Len(t, paths(s, shared), 2, "both chunks, as written")

	// An answer that a chunk waits stands: no search asks again, and the text is read, until a pass of this
	// process ends — a process that runs none reads the text until it restarts, and loses no hit.
	s.normChecked.Store(time.Now().Add(-s.normRefresh).UnixNano())
	assert.Len(t, paths(s, shared), 2, "the time has passed and no search asked: the text is still read")
	made, _, _, err := s.FillTextNorm(ctx, "", 100)
	require.NoError(t, err)
	assert.Equal(t, 1, made)
	assert.False(t, s.normWaiting.Load(), "the pass's end asked, and no chunk waits")
	assert.Equal(t, []string{"on/one"}, paths(s, onCase), "the column again")
	assert.Equal(t, []string{"off/two"}, paths(s, offWord))
}

// A concept in the trash is not counted among the chunks that wait for their normalised words, and the search keeps
// the answer that none does. Brought back by a write of what it holds, alone or in a list, its chunks wait again from
// the next search: the commit expires the answer, and the chunk is found through its text until the pass has made its
// words. The import's write of what it holds brings nothing back — the concept stays in the trash, nothing is written
// and the answer stands. The restore makes their words in its own transaction: the answer expires alike, and the next
// search asks and reads the column. Here the answer would stand for an hour, as thirty seconds do in a serve.
func TestABroughtBackConceptWaitsAgain(t *testing.T) {
	const (
		otherCase = "резервной"
		// ledgerWord is in the second concept's text alone, as it was written: found through the text, and through the
		// column.
		ledgerWord = "ведомость"
	)
	s, db := wordsStore(t)
	s.normRefresh = time.Hour
	ctx := t.Context()
	other, err := New(ctx, db)
	require.NoError(t, err)
	s.SetNormalisedWords(true)
	other.SetNormalisedWords(false)
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	in := &store.Filter{BundleID: b.ID}
	hits := func(query string) []store.Hit {
		t.Helper()
		h, err := s.SearchFTS(ctx, query, in, 10)
		require.NoError(t, err)
		return h
	}
	// written is a concept the other process wrote — the setting off: its column empty —, and the options it was
	// written with.
	written := func(path, text string) (*store.Concept, store.WriteOptions) {
		t.Helper()
		c := &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable", Content: path, ContentHash: path}
		o := store.WriteOptions{Imported: true, Chunks: []store.ChunkInput{{Ord: 0, Heading: "H", Text: text}}}
		_, err := other.UpsertConceptIn(ctx, c, b, "cli", o)
		require.NoError(t, err)
		return c, o
	}
	away := func(path string) {
		// The trash, then the answer that no chunk waits — kept while the concept is away.
		t.Helper()
		_, err := s.TrashConcept(ctx, b.ID, path, store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
		require.NoError(t, err)
		n, err := s.CountChunksWithoutNorm(ctx)
		require.NoError(t, err)
		assert.Zero(t, n)
		assert.False(t, s.normWaiting.Load())
		assert.Positive(t, s.normChecked.Load(), "the answer has stood since a statement made it")
	}
	// waits is the search after a write brought a concept back as its chunks stood: the answer expired, the text read,
	// the chunk waiting.
	waits := func() {
		t.Helper()
		assert.Zero(t, s.normChecked.Load(), "the commit that brings the concept back expires the answer")
		assert.Len(t, hits(ledgerWord), 1, "found through its text while its words wait")
		assert.True(t, s.normWaiting.Load())
	}

	c, _ := written("off/one", "Резервная копия")
	assert.Empty(t, hits(otherCase), "the window: the answer stands, and the column is read")
	away(c.Path)

	// The restore makes the chunk's words in its transaction: the answer expires alike, and the search reads the column.
	_, err = s.RestoreConcept(ctx, b.ID, c.Path, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptRestore})
	require.NoError(t, err)
	assert.Zero(t, s.normChecked.Load(), "the commit that brings the concept back expires the answer")
	assert.Len(t, hits(otherCase), 1, "through the column alone: the chunk's words are the store's")
	assert.False(t, s.normWaiting.Load(), "the search asked, and no chunk waits")

	// The import's write of what the concept holds leaves it in the trash: nothing is written, and the answer that
	// no chunk waits stands — no commit expires it.
	c, off := written("off/two", "Резервная ведомость")
	away(c.Path)
	left, err := s.UpsertConceptIn(ctx, c, b, "cli", off)
	require.NoError(t, err)
	assert.False(t, left.Changed, "an import's write of what the concept holds leaves it in the trash")
	assert.True(t, left.LeftTrashed)
	_, err = s.GetConcept(ctx, b.ID, c.Path)
	assert.ErrorIs(t, err, store.ErrNotFound, "still in the trash")
	n, err := s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Zero(t, n, "the waiting mark is untouched: a concept in the trash waits for nothing")
	assert.False(t, s.normWaiting.Load())
	assert.Positive(t, s.normChecked.Load(), "the answer has stood: nothing was written")

	// Every other write of what the concept holds — memory_store's, alone or in a list — brings it back.
	live := off
	live.Imported = false
	res, err := s.UpsertConceptIn(ctx, c, b, "cli", live)
	require.NoError(t, err)
	assert.True(t, res.Changed, "a write of what the concept holds brings it back")
	waits()
	away(c.Path)

	_, refused, err := s.UpsertConceptsIn(ctx, []store.ConceptWrite{{Concept: c, Options: live}}, b, "cli")
	require.NoError(t, err)
	assert.Equal(t, -1, refused)
	waits()
}

package postgres

import (
	"encoding/json"
	"testing"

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

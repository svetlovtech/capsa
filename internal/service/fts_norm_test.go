package service

import (
	"database/sql"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The pass over the chunks a write left without `text_norm` — the word search's normalisation
// (CAPSA_FTS_NORM) turned on after them. Off, it does nothing and writes nothing; on, it makes the
// column page by page behind a cursor and answers how many it made; a second pass finds nothing left.
// The statistics count the chunks that wait, under the setting alone.
func TestNormalisedWordsPass(t *testing.T) {
	svc, repo, db := faultService(t)
	seedMany(t, svc, 5)
	n, err := svc.NormalisedWordsPass(t.Context(), 2)
	require.NoError(t, err)
	assert.Zero(t, n, "off: the setting is not on this service")
	assert.Equal(t, 5, chunksWithoutNorm(t, db), "off: nothing was written")
	st, err := svc.Stats(t.Context())
	require.NoError(t, err)
	assert.Zero(t, st.WordsWaiting, "off: no search reads the column, so no chunk waits")

	on := New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{NormalisedWords: true})
	st, err = on.Stats(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 5, st.WordsWaiting, "on: five chunks wait for the pass")
	n, err = on.NormalisedWordsPass(t.Context(), 2)
	require.NoError(t, err)
	assert.Equal(t, 5, n, "pages of two concepts: two, two and one")
	assert.Zero(t, chunksWithoutNorm(t, db))
	st, err = on.Stats(t.Context())
	require.NoError(t, err)
	assert.Zero(t, st.WordsWaiting, "the pass's end: no chunk waits")
	n, err = on.NormalisedWordsPass(t.Context(), 2)
	require.NoError(t, err)
	assert.Zero(t, n, "nothing left")
	// A page of nothing is the default's.
	n, err = on.NormalisedWordsPass(t.Context(), 0)
	require.NoError(t, err)
	assert.Zero(t, n)
}

// chunksWithoutNorm counts the database's chunks that carry no `text_norm`: the column the store
// answers by SQL, as the pass itself reads and writes it.
func chunksWithoutNorm(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM chunks WHERE text_norm IS NULL`).Scan(&n))
	return n
}

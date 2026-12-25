package postgres

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// wordsStore is the store on an empty database of the test's, with the database beside it: what a statement
// reads back.
func wordsStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	s, err := New(t.Context(), db)
	require.NoError(t, err)
	return s, db
}

// writeNorm writes a concept whose chunks carry the texts under one heading.
func writeNorm(t *testing.T, s *Store, b *store.Bundle, path, heading string, texts ...string) {
	t.Helper()
	c := &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable", Content: path, ContentHash: path}
	chunks := make([]store.ChunkInput, len(texts))
	for i, text := range texts {
		chunks[i] = store.ChunkInput{Ord: i, Heading: heading, Text: text}
	}
	_, err := s.UpsertConceptIn(t.Context(), c, b, "cli", store.WriteOptions{Imported: true, Chunks: chunks})
	require.NoError(t, err)
}

// The fill makes the normalised words of the chunks that have none, in the order of the concepts' keys behind a
// cursor: a page of one concept holds that concept whole, however many of its chunks lack the column — more than
// one statement sets — and a chunk done is not made again. Each chunk takes its own heading and text, normalised.
// No audit row is written.
func TestTheFillOfNormalisedWordsWalksTheConceptsInKeyOrder(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	const heading = "Ошибки восстановления"
	writeNorm(t, s, b, "notes/one", heading, "Нормализация текста настроена")
	big := make([]string, fillBatch+1)
	for i := range big {
		big[i] = "Архив журналов обновляется"
	}
	writeNorm(t, s, b, "notes/two", heading, big...)
	writeNorm(t, s, b, "zeta/last", heading, "Резервная копия")
	var before, bare int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM audit_log), (SELECT count(*) FROM chunks WHERE text_norm IS NULL)`).
		Scan(&before, &bare))
	require.Equal(t, fillBatch+3, bare, "every chunk waits for its normalised words")

	made, last, more, err := s.FillTextNorm(ctx, "", 1)
	require.NoError(t, err)
	assert.Equal(t, 1, made)
	assert.Equal(t, "kb/notes/one", last)
	assert.True(t, more, "a full page may have more after it")

	made, last, more, err = s.FillTextNorm(ctx, last, 1)
	require.NoError(t, err)
	assert.Equal(t, fillBatch+1, made, "%d chunks, in statements of %d at most", fillBatch+1, fillBatch)
	assert.Equal(t, "kb/notes/two", last)
	assert.True(t, more)

	made, last, more, err = s.FillTextNorm(ctx, last, 1)
	require.NoError(t, err)
	assert.Equal(t, 1, made)
	assert.Equal(t, "kb/zeta/last", last)
	assert.True(t, more, "a full page: only the next one can say it was the last")

	made, last, more, err = s.FillTextNorm(ctx, last, 1)
	require.NoError(t, err)
	assert.Zero(t, made, "nothing stands after it")
	assert.False(t, more)
	assert.Equal(t, "kb/zeta/last", last, "an empty page answers the cursor it was given")

	made, _, more, err = s.FillTextNorm(ctx, "", 100)
	require.NoError(t, err)
	assert.Zero(t, made, "a chunk done is not made again")
	assert.False(t, more)

	// A page of nothing is nothing.
	made, last, more, err = s.FillTextNorm(ctx, "kb", 0)
	require.NoError(t, err)
	assert.Zero(t, made)
	assert.Equal(t, "kb", last)
	assert.False(t, more)

	rows, err := db.QueryContext(ctx, `SELECT COALESCE(k.data->>'heading', ''), k.text, k.text_norm FROM chunks k`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	seen := 0
	for rows.Next() {
		var h, text string
		var norm sql.NullString
		require.NoError(t, rows.Scan(&h, &text, &norm))
		require.True(t, norm.Valid, "a chunk was left without its normalised words")
		assert.Equal(t, normChunkText(h, text, s.normRule), norm.String)
		seen++
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, fillBatch+3, seen)

	var after int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`).Scan(&after))
	assert.Equal(t, before, after, "the fill writes no audit row")
}

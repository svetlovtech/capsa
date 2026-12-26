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
	return wordsStoreOn(t, db), db
}

// wordsStoreOn is wordsStore over a pool given: two pools to one database are two connections.
func wordsStoreOn(t *testing.T, db *sql.DB) *Store {
	t.Helper()
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	s, err := New(t.Context(), db)
	require.NoError(t, err)
	return s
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
		assert.Equal(t, normChunkText("", h, text, 0, s.normRule), norm.String)
		seen++
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, fillBatch+3, seen)

	var after int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`).Scan(&after))
	assert.Equal(t, before, after, "the fill writes no audit row")
}

// The fill writes a chunk's words only on the heading and the text it read. Between the read of a page's chunks and
// their write a second connection rewrites the concept, and at an ordinal another text stands — or the same text
// under another heading — as that write leaves it: with no words, under the normalisation off, or by another rule.
// The statement then writes the chunk nobody touched alone and counts it alone; the others stay as the write left
// them, still waiting, and the next pass reads them again and gives each the words of its own heading and text.
func TestTheFillWritesAChunkWordsOnlyOnTheTextItRead(t *testing.T) {
	const (
		heading = "Ошибки восстановления"
		other   = "Настройка индекса"
	)
	const (
		textA = "Архив журналов обновляется"
		textB = "Резервная копия"
		textC = "Нормализация текста настроена"
		textD = "Индекс слов перестроен"
	)
	// under is a concept's chunks under one heading, each at its ordinal.
	under := func(h string, texts ...string) []store.ChunkInput {
		chunks := make([]store.ChunkInput, len(texts))
		for i, text := range texts {
			chunks[i] = store.ChunkInput{Ord: i, Heading: h, Text: text}
		}
		return chunks
	}
	// reshuffled is the rewrite of the first two cases: the first chunk stays, a new text stands at the second
	// ordinal, the second moves to the third's, and the third is gone.
	reshuffled := under(heading, textA, textD, textB)
	for _, tc := range []struct {
		name string
		// rule is the rule the second connection makes its words by: the zero value, the normalisation off, none.
		rule NormRule
		// again is the concept as the second connection rewrites it meanwhile: a chunk at an ordinal, under its heading.
		again []store.ChunkInput
	}{
		{name: "words empty", rule: 0, again: reshuffled},
		{name: "words of another rule", rule: NormRuleCase, again: reshuffled},
		{
			// The first chunk stays, the second keeps its ordinal and its text under another heading, and the third
			// is gone: the second write carries no words, as the first case's does.
			name: "the heading alone changes", rule: 0,
			again: []store.ChunkInput{{Ord: 0, Heading: heading, Text: textA}, {Ord: 1, Heading: other, Text: textB}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			pg := testdb.NewPG(t)
			db := pg.DB(t)
			s := wordsStoreOn(t, db)
			s.SetNormalisedWords(true)
			w := wordsStoreOn(t, pg.DB(t))
			leftRule := int16(NormRuleWhole) // the column's default, written with the setting off
			if tc.rule != 0 {
				underRule(w, tc.rule)
				w.SetNormalisedWords(true)
				leftRule = int16(tc.rule)
			}
			b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
			require.NoError(t, err)
			first := under(heading, textA, textB, textC)
			// put is a write of the concept by the store given: a new content each time, so the chunks are replaced.
			put := func(by *Store, hash string, chunks []store.ChunkInput) {
				t.Helper()
				c := &store.Concept{BundleID: b.ID, Path: "notes/one", Type: "Note", Status: "stable", Content: hash, ContentHash: hash}
				_, err := by.UpsertConceptIn(ctx, c, b, "cli", store.WriteOptions{Imported: true, Chunks: chunks})
				require.NoError(t, err)
			}
			// chunk is the row at an ordinal: its text, the rule its words were made by and its words.
			chunk := func(ord int) (text string, rule int16, words sql.NullString) {
				t.Helper()
				require.NoError(t, db.QueryRowContext(ctx, `SELECT k.text, k.norm_rule, k.text_norm FROM chunks k
					JOIN concepts c ON c.id = k.concept_id WHERE c.key = $1 AND k.ord = $2`, "kb/notes/one", ord).
					Scan(&text, &rule, &words))
				return text, rule, words
			}
			// changed reports whether the rewrite changed the chunk at a chunk's ordinal: another text or another
			// heading where the first write put one, or none there. The statement leaves such a chunk as the write did.
			changed := func(c store.ChunkInput) bool { return c.Ord >= len(first) || c != first[c.Ord] }
			// asLeft is what the second connection's write leaves a chunk with: no words under the zero rule, else
			// the words of its heading and its text by the rule.
			asLeft := func(c store.ChunkInput) sql.NullString {
				if tc.rule == 0 {
					return sql.NullString{}
				}
				return sql.NullString{String: normChunkText("", c.Heading, c.Text, 0, tc.rule), Valid: true}
			}

			put(w, "one", first)
			page, _, err := s.fillPage(ctx, "", 100)
			require.NoError(t, err)
			rows, err := s.chunksWithoutNorm(ctx, page)
			require.NoError(t, err)
			require.Len(t, rows, 3, "the concept's chunks wait for the store's rule")

			// Meanwhile the second connection rewrites the concept, as the case says.
			put(w, "two", tc.again)

			n, err := s.setTextNorm(ctx, rows)
			require.NoError(t, err)
			assert.Equal(t, 1, n, "the chunk nobody touched alone is written on, and counted")

			rewritten := 0
			for _, c := range tc.again {
				text, rule, words := chunk(c.Ord)
				assert.Equal(t, c.Text, text, "ordinal %d", c.Ord)
				if !changed(c) {
					assert.Equal(t, int16(s.normRule), rule, "ordinal %d: written as before", c.Ord)
					require.True(t, words.Valid, "ordinal %d", c.Ord)
					assert.Equal(t, normChunkText("", c.Heading, c.Text, 0, s.normRule), words.String, "ordinal %d", c.Ord)
					continue
				}
				rewritten++
				assert.Equal(t, leftRule, rule, "ordinal %d: as the second write left it", c.Ord)
				assert.Equal(t, asLeft(c), words, "ordinal %d: as the second write left it", c.Ord)
			}
			assert.Equal(t, len(tc.again)-1, rewritten, "one chunk alone nobody touched")

			waiting, err := s.CountChunksWithoutNorm(ctx)
			require.NoError(t, err)
			assert.Equal(t, rewritten, waiting, "every chunk the rewrite changed waits for the next pass")

			made, _, more, err := s.FillTextNorm(ctx, "", 100)
			require.NoError(t, err)
			assert.Equal(t, rewritten, made, "the next pass gives each the words of its own heading and text")
			assert.False(t, more)
			for _, c := range tc.again {
				_, rule, words := chunk(c.Ord)
				assert.Equal(t, int16(s.normRule), rule, "ordinal %d", c.Ord)
				require.True(t, words.Valid, "ordinal %d", c.Ord)
				assert.Equal(t, normChunkText("", c.Heading, c.Text, 0, s.normRule), words.String, "ordinal %d", c.Ord)
			}
		})
	}
}

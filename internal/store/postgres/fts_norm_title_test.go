package postgres

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The words of the first chunk carry the title, the heading and the text; another chunk's the last two alone. A
// title of one word and an empty one are cut and folded as every word is.
func TestNormChunkTextHoldsTheTitleInTheFirstChunkAlone(t *testing.T) {
	for _, tc := range []struct{ name, title, heading, text string }{
		{"three", "Хранение запасных частей", "Руководство", "Текст документа"},
		{"a title of one word", "Склад", "Руководство", "Текст"},
		{"an empty title", "", "Руководство", "Текст"},
	} {
		first := normChunkText(tc.title, tc.heading, tc.text, firstChunkOrd, NormRuleFirstTitle)
		assert.Equal(t, normWordsBy(tc.title+"\n"+tc.heading+"\n"+tc.text, NormRuleFirstTitle), first, tc.name)
		second := normChunkText(tc.title, tc.heading, tc.text, 1, NormRuleFirstTitle)
		assert.Equal(t, normWordsBy(tc.heading+"\n"+tc.text, NormRuleFirstTitle), second, tc.name)
		for w := range strings.FieldsSeq(normWordsBy(tc.title, NormRuleFirstTitle)) {
			assert.Contains(t, first, w, "%s: the first chunk", tc.name)
			assert.NotContains(t, second, w, "%s: the second chunk", tc.name)
		}
	}
	assert.Equal(t, normChunkText("", "", "текст", 1, NormRuleWhole), normChunkText("", "", "текст", firstChunkOrd, NormRuleWhole),
		"no title and no heading: the text alone, at any ordinal")
}

// titledWrite writes a concept with its title and its chunks, each under the heading given beside its text.
func titledWrite(t *testing.T, s *Store, b *store.Bundle, path, title, heading string, texts ...string) {
	t.Helper()
	// The title is of the frontmatter, a part of the content: a write that changes it is a changed write by its hash.
	c := &store.Concept{BundleID: b.ID, Path: path, Title: title, Type: "Note", Status: "stable", Content: title + "\n" + path, ContentHash: title + "\n" + path}
	chunks := make([]store.ChunkInput, len(texts))
	for i, text := range texts {
		chunks[i] = store.ChunkInput{Ord: i, Heading: heading, Text: text}
	}
	_, err := s.UpsertConceptIn(t.Context(), c, b, "cli", store.WriteOptions{Imported: true, Chunks: chunks})
	require.NoError(t, err)
}

// wordsOf is the text_norm of a concept's chunks, in ordinal order.
func wordsOf(t *testing.T, db *sql.DB, key string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
		WHERE c.key = $1 ORDER BY k.ord`, key)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var w sql.NullString
		require.NoError(t, rows.Scan(&w))
		out = append(out, w.String)
	}
	require.NoError(t, rows.Err())
	return out
}

// With the normalisation on, a title that stands in the frontmatter alone — in no chunk's heading and in no
// chunk's text — is found by the word search at the first place by one term of it, and each concept's first
// chunk carries its own title's words, the other chunks none. A changed write makes the first chunk's words
// follow the title: a first chunk that stays is made again, and is left as it stands when nothing changed (the
// column is read for it: what the index serves of a row changed is the engine's own delay).
func TestATitleInTheFrontmatterAloneIsFoundByTheWordSearch(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	b, err := s.UpsertBundle(ctx, "kb", "Titled", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	titledWrite(t, s, b, "notes/parts", "Хранение запасных частей на складе", "Руководство", "Текст документа не повторяет название.", "Вторая секция.")
	titledWrite(t, s, b, "notes/earth", "Проверка контуров заземления", "Руководство", "Текст документа не повторяет название.", "Вторая секция.")

	parts := wordsOf(t, db, "kb/notes/parts")
	earth := wordsOf(t, db, "kb/notes/earth")
	require.Len(t, parts, 2)
	require.Len(t, earth, 2)
	title := normWordsBy("Хранение запасных частей на складе", NormRuleFirstTitle)
	assert.True(t, strings.HasPrefix(parts[0], title), "%q", parts[0])
	assert.True(t, strings.HasPrefix(earth[0], normWordsBy("Проверка контуров заземления", NormRuleFirstTitle)), "%q", earth[0])
	second, other := strings.Fields(parts[1]), strings.Fields(earth[0])
	for w := range strings.FieldsSeq(title) {
		assert.Contains(t, parts[0], w)
		assert.NotContains(t, second, w, "the second chunk carries no word of the title")
		assert.NotContains(t, other, w, "a chunk is never given another concept's title")
	}
	assert.Equal(t, parts[1], earth[1], "the second chunks are the same words: the same heading and text")

	in := &store.Filter{BundleID: b.ID}
	hits, err := s.SearchFTS(ctx, "запасных", in, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "notes/parts", hits[0].Path, "found by a term of the title, at the first place")
	hits, err = s.SearchFTS(ctx, "заземления", in, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "notes/earth", hits[0].Path)

	// A write that changes the title and keeps the chunks: the first chunk stays, and its words follow the title.
	titledWrite(t, s, b, "notes/parts", "Учёт комплектующих изделий", "Руководство", "Текст документа не повторяет название.", "Вторая секция.")
	after := wordsOf(t, db, "kb/notes/parts")
	assert.True(t, strings.HasPrefix(after[0], normWordsBy("Учёт комплектующих изделий", NormRuleFirstTitle)), "%q", after[0])
	assert.NotContains(t, after[0], "запасн")
	assert.Equal(t, parts[1], after[1], "the second chunk is not made again")
	// The column is what the write answers; what the BM25 index serves of a row changed is the engine's own delay.
	assert.Equal(t, normChunkText("Учёт комплектующих изделий", "Руководство", "Текст документа не повторяет название.", 0, NormRuleFirstTitle), after[0])

	// A write that changes nothing of the title and the chunks leaves the first chunk as it stands.
	titledWrite(t, s, b, "notes/parts", "Учёт комплектующих изделий", "Руководство", "Текст документа не повторяет название.", "Вторая секция.")
	assert.Equal(t, after, wordsOf(t, db, "kb/notes/parts"))
}

// A base made under the rule before — the eighth, without the title — is made again by the pass under the ninth
// with the title in the first chunk alone; a chunk of the ninth is left as it stands. The pass reads the title of
// the concept, as the write does, so the two give one text_norm.
func TestTheFillMakesABaseOfTheEighthRuleAgainWithTheTitle(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	b, err := s.UpsertBundle(ctx, "kb", "Titled", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	titledWrite(t, s, b, "notes/one", "Единственная секция", "Заголовок", "Текст единственной секции.")
	titledWrite(t, s, b, "notes/three", "Три секции документа", "Заголовок", "Текст первой секции.", "Текст второй секции.", "Текст третьей секции.")
	// The base as the eighth rule made it: the words of the heading and the text alone, under that rule.
	rows, err := db.QueryContext(ctx, `SELECT c.id, k.ord, COALESCE(k.data->>'heading', ''), k.text FROM chunks k JOIN concepts c ON c.id = k.concept_id`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var old [][]any
	for rows.Next() {
		var id, ord int
		var heading, text string
		require.NoError(t, rows.Scan(&id, &ord, &heading, &text))
		old = append(old, []any{id, ord, normWordsBy(heading+"\n"+text, NormRuleArArticle), int16(NormRuleArArticle)})
	}
	require.NoError(t, rows.Err())
	require.Len(t, old, 4)
	for _, r := range old {
		_, err := db.ExecContext(ctx, `UPDATE chunks SET text_norm = $3, norm_rule = $4 WHERE concept_id = $1 AND ord = $2`, r...)
		require.NoError(t, err)
	}
	waiting, err := s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Equal(t, 4, waiting)

	made, _, more, err := s.FillTextNorm(ctx, "", 10)
	require.NoError(t, err)
	assert.Equal(t, 4, made)
	assert.False(t, more)

	one, three := wordsOf(t, db, "kb/notes/one"), wordsOf(t, db, "kb/notes/three")
	assert.Equal(t, []string{normWordsBy("Единственная секция\nЗаголовок\nТекст единственной секции.", NormRuleFirstTitle)}, one)
	assert.True(t, strings.HasPrefix(three[0], normWordsBy("Три секции документа", NormRuleFirstTitle)), "%q", three[0])
	assert.Equal(t, []string{normWordsBy("Заголовок\nТекст второй секции.", NormRuleFirstTitle), normWordsBy("Заголовок\nТекст третьей секции.", NormRuleFirstTitle)}, three[1:])
	assert.Equal(t, []string{normChunkText("Три секции документа", "Заголовок", "Текст первой секции.", 0, NormRuleFirstTitle)}, three[:1],
		"the pass and the write give one text_norm")
	var rule int16
	require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule FROM chunks k JOIN concepts c ON c.id = k.concept_id WHERE c.key = 'kb/notes/one'`).Scan(&rule))
	assert.Equal(t, int16(NormRuleFirstTitle), rule)
	waiting, err = s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Zero(t, waiting)
	made, _, _, err = s.FillTextNorm(ctx, "", 10)
	require.NoError(t, err)
	assert.Zero(t, made, "a chunk of the ninth is left as it stands")

	in := &store.Filter{BundleID: b.ID}
	hits, err := s.SearchFTS(ctx, "документа", in, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "notes/three", hits[0].Path, "found by a term of the title alone")
}

// A first chunk whose words the rule before made — the eighth, of a heading and a text alone — and whose concept takes a
// title without a word keeps its words byte for byte under the write's rule: the write records the rule that made them,
// and the row waits for the pass no longer. Compared by the words alone the row kept the rule before, and the word search
// read its text until a pass set the rule.
func TestAFirstChunkWhoseWordsAreTheSameTakesTheWritesRule(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	b, err := s.UpsertBundle(ctx, "kb", "Titled", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	const heading, text = "Заголовок", "Текст единственной секции."
	titledWrite(t, s, b, "notes/one", "Старое название", heading, text)
	// The base as the eighth rule made it: the words of the heading and the text alone, under that rule.
	_, err = db.ExecContext(ctx, `UPDATE chunks k SET text_norm = $1, norm_rule = $2
		FROM concepts c WHERE c.id = k.concept_id AND c.key = 'kb/notes/one'`, normWordsBy(heading+"\n"+text, NormRuleArArticle), int16(NormRuleArArticle))
	require.NoError(t, err)
	before := wordsOf(t, db, "kb/notes/one")
	waiting, err := s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, waiting, "the chunk waits under the rule before")

	// A title-only edit, to a title without a word: the first chunk stays, and its words are the same bytes.
	titledWrite(t, s, b, "notes/one", "", heading, text)
	assert.Equal(t, before, wordsOf(t, db, "kb/notes/one"), "the words are the same")
	var rule int16
	require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule FROM chunks k JOIN concepts c ON c.id = k.concept_id WHERE c.key = 'kb/notes/one'`).Scan(&rule))
	assert.Equal(t, int16(NormRuleFirstTitle), rule, "the write records the rule that made the words")
	waiting, err = s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Zero(t, waiting, "the row waits no longer")
}

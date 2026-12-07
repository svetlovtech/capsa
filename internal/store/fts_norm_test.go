package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// One lexeme, whatever its ending: its forms share one stem — cut or, for
// a word that is its own stem ("сервер", "файл"), kept.
func TestStemRUInflectionsShareAStem(t *testing.T) {
	for _, family := range [][]string{
		{"нормализация", "нормализации", "нормализацию", "нормализацией", "нормализаций"},
		{"настройка", "настройки", "настройку", "настройкой"},
		{"сервер", "сервера", "серверу", "сервером", "сервере", "серверы", "серверов", "серверами"},
		{"база", "базы", "базе", "базу", "базой", "базах"},
		{wordReserve, "резервное", "резервные", wordReservnoy, "резервных", "резервным"},
		{"установить", "установил", "установила", "установили", "установим"},
		{wordError, "ошибки", "ошибке", "ошибку", "ошибкой", "ошибкам"},
		{"человек", "человека", "человеку", "человеком"},
		{"специальность", "специальности", "специальностью"},
		{"проверить", "проверил", "проверит", "проверь"},
		{"проверяют", "проверять"}, // another stem of one verb: a fleeting vowel
		{"сделать", "сделал", "сделал", "сделан", "сделанный", "сделайте"},
		{"делать", "делает", "делают", "делал", "делали", "делаю"},
		{"говорить", "говорит", "говорил"},
		{"журнал", "журнала", "журналы"},
		{"новость", "новости"},
		{"обновление", "обновления", "обновлению", "обновлением"},
		{wordFile, "файла", "файлы", "файлов"},
		{"архив", "архива", "архиве", "архивов"},
	} {
		stem := stemRU(family[0])
		for _, w := range family[1:] {
			assert.Equal(t, stem, stemRU(w), "%q and %q", family[0], w)
		}
	}
}

// A stem is not a lemma: these words differ, and their stems do.
func TestStemRUKeepsWordsApart(t *testing.T) {
	words := []string{"сервер", "сервис", "база", "данные", "порт", "хост", wordError, "лог"}
	stems := map[string]string{}
	for _, w := range words {
		s := stemRU(w)
		if other, seen := stems[s]; seen {
			t.Errorf("%q and %q share the stem %q", other, w, s)
		}
		stems[s] = w
	}
	// What the tables pin, each beside the rule that makes it: a genitive
	// plural is not a gerund, a past tense meets its present, a short
	// participle its verb, and `ин` is left to its noun.
	for w, want := range map[string]string{
		"в":      "в",  // nothing after the first vowel
		"из":     "из", // no vowel
		"ум":     "ум",
		"год":    "год",
		"план":   "пла",
		wordFile: wordFile,
		"домен":  "доме",
		"логин":  "логин",
		"данные": "данн",
		"мост":   "мост",
		"просто": "прост",
	} {
		assert.Equal(t, want, stemRU(w), "%q", w)
	}
}

// The normaliser does to a term what the index would not: lower case, `ё`,
// a Russian stem — and nothing to an identifier or a digit.
func TestNormWords(t *testing.T) {
	for text, want := range map[string]string{
		"ПЕРЕД Оновленням":                            "перед оновле", // Ukrainian: Cyrillic, stemmed by the Russian tables alike
		"Настройкой Сервера":                          "настройк сервер",
		termBackendRunetIP:                            "backend runet ip",
		"deployWithAnsible, всё деплоится ansible'ом": "deploywithansible все депло ansible ом",
		"ЁЖ, Порт-8115":                               "еж порт 8115",
		"":                                            "",
		"  —— !!! ":                                   "",
		wordStopBackup:                                wordStopBackup,
	} {
		assert.Equal(t, want, normWords(text), "%q", text)
	}
	assert.Equal(t, "заголовок текст", normChunkText("Заголовок", "текст"))
	assert.Equal(t, "текст", normChunkText("", "текст"), "no heading: the text alone")
}

// With a server: the opt-in index is created on a graph where no node
// carries the property yet — an installation turns the setting on after its
// chunks are written — and the engine takes it (measured 2026-12-05 on
// v0.0.21: created, nothing refused; `capsa doctor` with CAPSA_FTS_NORM=1 on
// an empty graph answers ready, "31 of the graph's 31 indexes built").
// The index is dropped first: the harness empties the graph of nodes at
// every test, an index is not a node, and an earlier test of this binary
// may have built it — under -shuffle the order is theirs to decide.
func TestNormalisedIndexOnAnEmptyGraph(t *testing.T) {
	c := testdb.New(t)
	require.NoError(t, c.Drop(t.Context(), helixdb.NormalisedIndex()))
	built, err := c.EnsureWith(t.Context(), testdb.DefaultDim, helixdb.NormalisedIndex())
	require.NoError(t, err)
	assert.Equal(t, []string{helixdb.IdxChunkTextNorm}, built)
	// Again: it is there, and one that exists is not built twice.
	built, err = c.EnsureWith(t.Context(), testdb.DefaultDim, helixdb.NormalisedIndex())
	require.NoError(t, err)
	assert.Empty(t, built)
}

// With the setting off (the default) nothing changes: a write leaves the
// property absent and the word search reads a chunk's `text`, whole words in
// the form they were written. With it on, a write carries `text_norm` — the
// heading and the text, normalised — and a query in another case finds the
// chunk, the heading's words included; an identifier splits as before.
func TestNormalisedWordsOnAndOff(t *testing.T) {
	r := newRepo(t)
	_, err := r.client.EnsureWith(t.Context(), testdb.DefaultDim, helixdb.NormalisedIndex())
	require.NoError(t, err)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	const text = "Резервная копия журнала настраивается файлом backend_runet_ip."
	in := &Filter{BundleID: kb.ID}

	// Off.
	off := concept(kb.ID, "off/one", text)
	_, err = r.UpsertConceptIn(ctx, off, kb, actorAgent, WriteOptions{Chunks: chunks(text)})
	require.NoError(t, err)
	assert.False(t, chunkRows(t, r)[0].Has(PropTextNorm), "the property is absent")
	for query, want := range map[string]int{wordReserve: 1, queryBackend: 1, wordReservnoy: 0, "копией": 0, "H": 0} {
		hits, err := r.SearchFTS(ctx, query, in, 10)
		require.NoError(t, err, query)
		assert.Len(t, hits, want, "off: %q", query)
	}

	// On: the write carries the property, made from the heading and the text.
	r.SetNormalisedWords(true)
	on := concept(kb.ID, "on/one", text)
	_, err = r.UpsertConceptIn(ctx, on, kb, actorAgent, WriteOptions{Chunks: []ChunkInput{{Ord: 0, Heading: "Ошибки восстановления", Text: text}}})
	require.NoError(t, err)
	rows := chunkRows(t, r)
	require.Len(t, rows, 2, "a chunk for each write")
	for _, row := range rows {
		switch row.Str(chunkHeadingProp) {
		case "H":
			assert.False(t, row.Has(PropTextNorm), "the chunk written off keeps no property")
		case "Ошибки восстановления":
			assert.Equal(t, normChunkText("Ошибки восстановления", text), row.Str(PropTextNorm))
		default:
			t.Fatalf("a chunk of a heading no write made")
		}
	}
	for query, want := range map[string]int{
		wordReservnoy: 1, "копией": 1, "журналом": 1, "настраиваются": 1, // another case, another form
		"восстановлении": 1, wordError: 1, // the heading, which `text` never matched
		queryBackend: 1, termBackendRunetIP: 1, "runet-ip": 1, // an identifier as before
		wordReserve: 1, // the chunk written off is not seen: it has no property
	} {
		hits, err := r.SearchFTS(ctx, query, in, 10)
		require.NoError(t, err, query)
		assert.Len(t, hits, want, "on: %q", query)
		if want == 1 {
			assert.Equal(t, []string{"on/one"}, hitPaths(hits), "on: %q", query)
		}
	}

	// Off again: the search reads `text`, and sees the chunk written on by
	// its words as they are.
	r.SetNormalisedWords(false)
	for query, want := range map[string]int{wordReservnoy: 0, wordReserve: 2, "восстановлении": 0} {
		hits, err := r.SearchFTS(ctx, query, in, 10)
		require.NoError(t, err, query)
		assert.Len(t, hits, want, "off again: %q", query)
	}
}

// A mixed bundle: with the setting on, a chunk written before it has no
// `text_norm` and the normalised search does not see it; FillTextNorm makes
// the property, and the search finds it. The pass walks the concepts on
// their keys, behind a cursor, and answers where it stopped.
func TestFillTextNormOverAMixedBundle(t *testing.T) {
	r := newRepo(t)
	_, err := r.client.EnsureWith(t.Context(), testdb.DefaultDim, helixdb.NormalisedIndex())
	require.NoError(t, err)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	in := &Filter{BundleID: kb.ID}
	const text = "Нормализация текста настроена"
	seedChunk(t, r, seedFull(t, r, kb, &conceptSpec{path: pathOldOne}), &chunkSpec{heading: "Нормализация", text: text})
	seedChunk(t, r, seedFull(t, r, kb, &conceptSpec{path: "old/two"}), &chunkSpec{heading: "Zagolovok", text: "Архив журналов обновляется"})
	assert.Equal(t, []string{pathOldOne}, hitPaths(mustFTS(t, r, "нормализация", in)), "off: the word as written")

	// On: neither chunk is seen by the normalised search — both were written
	// before the setting.
	r.SetNormalisedWords(true)
	assert.Empty(t, mustFTS(t, r, "нормализация", in), "no property yet")
	assert.Empty(t, mustFTS(t, r, "архив", in), "no property yet")
	// The pass, a page of one concept: one chunk a call, the cursor the key
	// of the last concept of the page — and a full page may have more after it.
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
	for _, row := range chunkRows(t, r) {
		assert.Equal(t, normChunkText(row.Str(chunkHeadingProp), row.Str(chunkTextProp)), row.Str(PropTextNorm))
	}
	assert.Equal(t, []string{pathOldOne}, hitPaths(mustFTS(t, r, "нормализации", in)), "another case, after the pass")
	assert.Equal(t, []string{"old/two"}, hitPaths(mustFTS(t, r, "архивом журналов", in)))

	// Off again: the search reads `text`.
	r.SetNormalisedWords(false)
	assert.Empty(t, mustFTS(t, r, "нормализации", in))
	assert.Equal(t, []string{pathOldOne}, hitPaths(mustFTS(t, r, "нормализация", in)))
	// A page of nothing is nothing.
	made, last, more, err = r.FillTextNorm(ctx, "kb", 0)
	require.NoError(t, err)
	assert.Zero(t, made)
	assert.Equal(t, "kb", last)
	assert.False(t, more)
}

// A page of the fill holds a concept whole, however many of its chunks lack
// the property: one concept of more chunks than one request sets (fillBatch)
// is filled by two requests, and answers them all.
func TestFillTextNormSplitsALargeConceptAcrossRequests(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	const each = fillBatch + 1
	if _, err := h1WriteChunks(ctx, r, kb.ID, "notes/big", each, 0); err != nil {
		t.Fatal(err)
	}
	r.SetNormalisedWords(true)
	made, last, more, err := r.FillTextNorm(ctx, "", 1)
	require.NoError(t, err)
	assert.Equal(t, each, made, "%d chunks, in requests of %d at most", each, fillBatch)
	assert.Equal(t, "kb/notes/big", last)
	assert.True(t, more, "a full page: only the next one can say it was the last")
	made, _, more, err = r.FillTextNorm(ctx, last, 1)
	require.NoError(t, err)
	assert.Zero(t, made)
	assert.False(t, more, "nothing stands after it")
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelChunk).Limit(0).Props(chunkOrdProp, PropTextNorm))
	require.NoError(t, err)
	require.Len(t, rows, each)
	for i := range rows {
		assert.True(t, rows[i].Has(PropTextNorm), "chunk %d", rows[i].Int(chunkOrdProp))
	}
}

// chunkRows are the graph's chunks with the properties the normalisation
// names.
func chunkRows(t *testing.T, r *Repo) []Row {
	t.Helper()
	rows, err := r.Rows(t.Context(), NewPage(helixdb.LabelChunk).Asc("$id").Limit(50).Props("$id", chunkHeadingProp, chunkTextProp, PropTextNorm))
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	for i := range rows {
		require.NoError(t, rows[i].Err())
	}
	return rows
}

func mustFTS(t *testing.T, r *Repo, query string, f *Filter) []Hit {
	t.Helper()
	hits, err := r.SearchFTS(t.Context(), query, f, 10)
	require.NoError(t, err, query)
	return hits
}

package store

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/migrations"
)

// The full-text vector names no language: a word in a Latin-script language,
// in a Cyrillic-script one, inside a run written without spaces and in a
// right-to-left script is found the same way — whole, as it is written — and
// each query returns exactly its own concept.
func TestSearchFTSMatchesEveryScriptTheSameWay(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	seedConcept(t, r, b.ID, "notes/latin", "latin", []ChunkInput{{Ord: 0, Heading: "Before the upgrade", Text: "Take a backup of the database first."}})
	seedConcept(t, r, b.ID, "notes/cyrillic", "cyrillic", []ChunkInput{{Ord: 0, Heading: "Оновлення", Text: "Перед оновленням зробіть резервну копію бази даних."}})
	seedConcept(t, r, b.ID, "notes/unspaced", "unspaced", []ChunkInput{{Ord: 0, Heading: "升级", Text: "创建备份之前先停止服务"}})
	seedConcept(t, r, b.ID, "notes/rtl", "rtl", []ChunkInput{{Ord: 0, Heading: "الترقية", Text: "أنشئ نسخة احتياطية قبل الترقية"}})

	for query, path := range map[string]string{
		"backup":   "notes/latin",
		"копію":    "notes/cyrillic",
		"备份":       "notes/unspaced", // a two-character word inside a run
		"创建备份":     "notes/unspaced", // the phrase, contiguous in the run
		"احتياطية": "notes/rtl",
		"upgraded": "notes/latin",
	} {
		hits, err := r.SearchFTS(ctx, terms(query), &Filter{}, 10)
		require.NoError(t, err, query)
		require.Len(t, hits, 1, "%q finds exactly its concept", query)
		assert.Equal(t, path, hits[0].Path, query)
		assert.Greater(t, hits[0].Score, float32(0), query)
	}
	// An absent word shares no five-character prefix with a present one: a
	// long word is asked for by its first five.
	for _, absent := range []string{"trmlpqx", "методика", "份计", "مرحبا"} {
		hits, err := r.SearchFTS(ctx, terms(absent), &Filter{}, 10)
		require.NoError(t, err, absent)
		assert.Empty(t, hits, "%q is in no concept", absent)
	}
	// A word of the unspaced script that is not in the run matches nothing
	// even when its first character is: the bigrams are all required.
	hits, err := r.SearchFTS(ctx, terms("份计"), &Filter{}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits)
}

// terms is the service's term split for a query of plain space-separated
// words, as the store gets it.
func terms(query string) []string { return strings.Fields(strings.ToLower(query)) }

// The five-character cut: under simple a term of six characters or more is
// asked for by its first five, so an inflected document is found where the
// whole word would miss it. A term of five is asked whole.
func TestSearchFTSCutsALongWordToItsFirstFiveCharacters(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	seedConcept(t, r, b.ID, "notes/latin", "latin", []ChunkInput{{Ord: 0, Heading: "Recovery", Text: "Restoring the service from the snapshot took an hour."}})
	seedConcept(t, r, b.ID, "notes/cyrillic", "cyrillic", []ChunkInput{{Ord: 0, Heading: "Восстановление", Text: "Восстановление сервиса заняло час."}})
	for query, path := range map[string]string{
		"restore":      "notes/latin",    // 7 characters: asked as resto, which restoring starts with
		"restored":     "notes/latin",    // 8: resto
		"восстановить": "notes/cyrillic", // 14: asked as its first five, which восстановление starts with
		"hour":         "notes/latin",    // 4: whole
		"сервис":       "notes/cyrillic", // 5: whole, and a prefix of сервиса
	} {
		hits, err := r.SearchFTS(ctx, terms(query), &Filter{}, 10)
		require.NoError(t, err, query)
		require.Len(t, hits, 1, query)
		assert.Equal(t, path, hits[0].Path, query)
	}
	// Under another configuration the whole word is given to its dictionary.
	other := otherConfig(t, r)
	require.NoError(t, r.SetFTSConfig(ctx, other))
	words, _ := ftsQuery([]string{"restore"}, r.configName() == noDictionary)
	assert.Equal(t, []string{"restore"}, words, "not cut under a configuration with a dictionary")
	require.NoError(t, r.SetFTSConfig(ctx, DefaultFTSConfig))
}

// otherConfig is a text-search configuration of the database that is not
// simple — whichever the database has.
func otherConfig(t *testing.T, r *Repo) string {
	t.Helper()
	var name string
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT cfgname FROM pg_ts_config WHERE cfgname <> 'simple' ORDER BY 1 LIMIT 1`).Scan(&name))
	return name
}

// The bigram leg and the query split, as pure text.
func TestBigramVectorAndFTSQuery(t *testing.T) {
	assert.Empty(t, bigramVector("plain words, 123 and identifiers_like_this"), "no unspaced run: the empty literal")
	assert.Equal(t, "'创建':1 '建备':2 '备份':3 '份计':4 '计划':5", bigramVector("创建备份计划"), "a run's bigrams, each at its place")
	assert.Equal(t, "'备份':1 '创建':4 '建备':5", bigramVector("备份 创建备份"), "a place is the character's in the text, and a bigram is written once")
	assert.Equal(t, "'备份':1", bigramVector("备份v2"), "a letter of another script ends the run")
	assert.Empty(t, bigramVector("第1章"), "a digit splits a run: a single character on either side has no bigram")
	assert.Equal(t, "'デー':1 'ータ':2 'ター':3 'ーベ':4 'ベー':5 'ース':6", bigramVector("データーベース"), "a prolonged sound mark writes inside the word")
	assert.Equal(t, "'한국':1 '국어':2 '어를':3", bigramVector("한국어를"))
	assert.Equal(t, "'创建':1 '建备':2 '备份':3 '计划':5 '划検':6 '検索':7", bigramVector("创建备份", "计划検索"), "the first text's places come first")
	assert.Empty(t, bigramVector("", " ", "a b"))
	assert.Equal(t, `'a\'b\\c'`, tsLiteral(`a'b\c`), "a quote and a backslash are escaped, though no unspaced script has either")
	words, fragments := ftsQuery([]string{"restore", "备份", "的", "备份v2"}, true)
	assert.Equal(t, []string{"resto", "备份v2"}, words, "a long word cut, a mixed term a word, a lone unspaced character dropped")
	assert.Equal(t, []string{"'备份'"}, fragments)
	words, fragments = ftsQuery([]string{"创建备份", "restore"}, false)
	assert.Equal(t, []string{"restore"}, words, "not cut when told not to")
	assert.Equal(t, []string{"'创建' & '建备' & '备份'"}, fragments, "a phrase: its bigrams, all of them")
}

// BackfillFTS completes what migration 000006 leaves — three legs under the
// configured configuration, no bigram leg, no record of a shape — by
// appending the leg, and rebuilds a row built under another configuration
// whole. A sealed row has no vector and is not touched.
func TestBackfillFTSBringsOldRowsToTheCurrentShape(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	plain := seedConcept(t, r, b.ID, "notes/plain", "plain", []ChunkInput{{Ord: 0, Heading: "Backup", Text: "Take a backup before the upgrade."}})
	han := seedConcept(t, r, b.ID, "notes/han", "han", []ChunkInput{{Ord: 0, Heading: "升级", Text: "创建备份之前先停止服务"}})
	sealed := seedConcept(t, r, b.ID, "notes/sealed", "sealed", []ChunkInput{{Ord: 0, Heading: "enc1: k: AA", Text: "enc1: k: BB"}})
	// What the migration leaves: the three legs under simple, version 0, the
	// configuration recorded; and a sealed row it never touched.
	_, err := r.db.Exec(ctx, `UPDATE memory_chunks SET
		tsv = setweight(to_tsvector('simple', coalesce(heading, '')), 'A') || setweight(to_tsvector('simple', text), 'B') || setweight(to_tsvector('simple', regexp_replace(text, '[_.\-/]+', ' ', 'g')), 'C'),
		tsv_version = 0, tsv_config = 'simple'
		WHERE concept_id IN ($1, $2)`, plain.ID, han.ID)
	require.NoError(t, err)
	_, err = r.db.Exec(ctx, `UPDATE memory_chunks SET tsv = NULL, tsv_version = 0, tsv_config = NULL WHERE concept_id = $1`, sealed.ID)
	require.NoError(t, err)
	hits, err := r.SearchFTS(ctx, terms("备份"), &Filter{}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "without the bigram leg the run is one token, and the word inside it is not found")

	n, err := r.BackfillFTS(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assertShape(t, r, plain.ID, 1, "simple")
	assertShape(t, r, han.ID, 1, "simple")
	assertShape(t, r, sealed.ID, 0, "")
	hits, err = r.SearchFTS(ctx, terms("备份"), &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "notes/han", hits[0].Path, "the word inside the run is found once its leg is there")
	var plainLegs string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT tsv::text FROM memory_chunks WHERE concept_id = $1`, plain.ID).Scan(&plainLegs))
	assert.NotContains(t, plainLegs, ":D", "a row without an unspaced run gets no leg, only its record")
	n, err = r.BackfillFTS(ctx, 10)
	require.NoError(t, err)
	assert.Zero(t, n, "nothing is due twice")

	// The configuration changed: every row is due again, and rebuilt whole.
	other := otherConfig(t, r)
	require.NoError(t, r.SetFTSConfig(ctx, other))
	n, err = r.BackfillFTS(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assertShape(t, r, plain.ID, 1, other)
	assertShape(t, r, han.ID, 1, other)
	assertShape(t, r, sealed.ID, 0, "")
	hits, err = r.SearchFTS(ctx, terms("备份"), &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1, "the bigram leg is part of a rebuild, whatever the configuration")
	n, err = r.BackfillFTS(ctx, 10)
	require.NoError(t, err)
	assert.Zero(t, n)
}

// assertShape reads a row's record back.
func assertShape(t *testing.T, r *Repo, conceptID int64, version int, config string) {
	t.Helper()
	var v int
	var c *string
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT tsv_version, tsv_config FROM memory_chunks WHERE concept_id = $1`, conceptID).Scan(&v, &c))
	assert.Equal(t, version, v)
	if config == "" {
		assert.Nil(t, c)
		return
	}
	require.NotNil(t, c)
	assert.Equal(t, config, *c)
}

// SetFTSConfig takes a name the database has and refuses one it has not, or
// one that is not a name at all — each with the setting's name in the error.
func TestSetFTSConfig(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	err := r.SetFTSConfig(ctx, "no_such_configuration")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CAPSA_FTS_CONFIG")
	assert.Contains(t, err.Error(), "no_such_configuration")
	for _, bad := range []string{"", "Simple", "a b", "x'; DROP TABLE memory_chunks; --", "pg_catalog.simple"} {
		err := r.SetFTSConfig(ctx, bad)
		require.Error(t, err, "%q", bad)
		assert.Contains(t, err.Error(), "CAPSA_FTS_CONFIG")
	}
	assert.Equal(t, DefaultFTSConfig, r.configName(), "a refused name changes nothing")
	require.NoError(t, r.SetFTSConfig(ctx, otherConfig(t, r)))
	assert.NoError(t, r.SetFTSConfig(ctx, DefaultFTSConfig))
}

// Migration 000006 alone, both ways, over rows as an upgrade finds them: a
// plaintext row whose vector was built as 000002 built it, and a sealed row.
func TestMigration006Alone(t *testing.T) {
	r := testRepo(t)
	forward, err := migrations.FS.ReadFile("000006_chunk_tsv_simple.up.sql")
	require.NoError(t, err)
	back, err := migrations.FS.ReadFile("000006_chunk_tsv_simple.down.sql")
	require.NoError(t, err)
	b := seedBundle(t, r, "kb")
	plain := seedConcept(t, r, b.ID, "notes/plain", "plain", []ChunkInput{{Ord: 0, Heading: "Backup", Text: "创建备份 before the upgrade."}})
	sealed := seedConcept(t, r, b.ID, "notes/sealed", "sealed", []ChunkInput{{Ord: 0, Heading: "enc1: k: AA", Text: "enc1: k: BB"}})
	_, err = r.db.Exec(context.Background(), string(back))
	require.NoError(t, err)
	var cols int
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT count(*) FROM pg_attribute WHERE attrelid = 'memory_chunks'::regclass AND attname IN ('tsv_version', 'tsv_config')`).Scan(&cols))
	assert.Zero(t, cols, "the down drops the record")
	var legless bool
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT NOT tsv @@ to_tsquery('simple', '''备份''') FROM memory_chunks WHERE concept_id = $1`, plain.ID).Scan(&legless))
	assert.True(t, legless, "the down rebuilds the three legs 000002 built, without the bigram leg")

	// The sealed row, as an upgrade finds it: no vector, no record.
	_, err = r.db.Exec(context.Background(), `UPDATE memory_chunks SET tsv = NULL WHERE concept_id = $1`, sealed.ID)
	require.NoError(t, err)
	_, err = r.db.Exec(context.Background(), string(forward))
	require.NoError(t, err)
	assertShape(t, r, plain.ID, 0, "simple")
	assertShape(t, r, sealed.ID, 0, "")
	var nulltsv bool
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT tsv IS NULL FROM memory_chunks WHERE concept_id = $1`, sealed.ID).Scan(&nulltsv))
	assert.True(t, nulltsv, "a sealed row keeps no vector: nothing sealed is indexed in any leg")
	var whole bool
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT tsv @@ to_tsquery('simple', '''backup''') FROM memory_chunks WHERE concept_id = $1`, plain.ID).Scan(&whole))
	assert.True(t, whole, "the three legs are rebuilt with simple")
	var legless2 bool
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT NOT tsv @@ to_tsquery('simple', '''备份''') FROM memory_chunks WHERE concept_id = $1`, plain.ID).Scan(&legless2))
	assert.True(t, legless2, "and without the bigram leg, which is the store's to append")
	// Which the store does.
	n, err := r.BackfillFTS(t.Context(), 10)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the plaintext row alone")
	assertShape(t, r, plain.ID, 1, "simple")
	assertShape(t, r, sealed.ID, 0, "")
	hits, err := r.SearchFTS(t.Context(), terms("备份"), &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
}

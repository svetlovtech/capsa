package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/migrations"
)

// scripts is the fixture of the word search: four concepts in one bundle,
// each holding one distinctive word — in a Latin-script language, in a
// Cyrillic-script one, inside a run written without spaces, and in a
// right-to-left script — and, for a query, the path of the concept that
// holds its word.
func scripts(t *testing.T, r *Repo) map[string]string {
	t.Helper()
	b := seedBundle(t, r, "kb")
	seedConcept(t, r, b.ID, "notes/latin", "latin", []ChunkInput{{Ord: 0, Heading: "Before the upgrade", Text: "Take a backup of the database first."}})
	seedConcept(t, r, b.ID, "notes/cyrillic", "cyrillic", []ChunkInput{{Ord: 0, Heading: "Оновлення", Text: "Перед оновленням зробіть резервну копію бази даних."}})
	seedConcept(t, r, b.ID, "notes/unspaced", "unspaced", []ChunkInput{{Ord: 0, Heading: "升级", Text: "创建备份之前先停止服务"}})
	seedConcept(t, r, b.ID, "notes/rtl", "rtl", []ChunkInput{{Ord: 0, Heading: "الترقية", Text: "أنشئ نسخة احتياطية قبل الترقية"}})
	return map[string]string{
		"backup":   "notes/latin",
		"BACKUP":   "notes/latin", // lowercased, as the tokeniser lowercases the text
		"копію":    "notes/cyrillic",
		"备份":       "notes/unspaced", // two characters of the run: two terms, both there
		"创建备份":     "notes/unspaced",
		"احتياطية": "notes/rtl",
		"database": "notes/latin", // a word of the text: "upgrade" is in the heading alone, which is not matched
	}
}

// The word search names no language: a word in a Latin-script language, in a
// Cyrillic-script one, inside a run written without spaces and in a
// right-to-left script is found the same way — as the index's tokeniser
// splits it — and each query returns exactly its own concept.
//
// The tokeniser is pg_search's default (unicode_words: word boundaries by
// UAX #29, lowercased), and what it makes of a script is the fixture's
// expectation, read on the server (paradedb.tokenize, pg_search 0.27.1,
// 2026-12-04): text without spaces — Han, kana, Thai — is one token a
// character, so a two-character word of such a run is a query of two terms;
// Devanagari, Hangul and Arabic stay one token a run; an underscore keeps an
// identifier whole and a hyphen splits.
func TestSearchFTSMatchesEveryScriptTheSameWay(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	for query, path := range scripts(t, r) {
		hits, err := r.SearchFTS(ctx, query, &Filter{}, 10)
		require.NoError(t, err, query)
		require.Len(t, hits, 1, "%q finds exactly its concept", query)
		assert.Equal(t, path, hits[0].Path, query)
		assert.Greater(t, hits[0].Score, float32(0), query)
	}
	// An absent word is in no concept, whole or in part.
	for _, absent := range []string{"trmlpqx", "методика", "مرحبا", "xyz"} {
		hits, err := r.SearchFTS(ctx, absent, &Filter{}, 10)
		require.NoError(t, err, absent)
		assert.Empty(t, hits, "%q is in no concept", absent)
	}
	// Two characters of the unspaced script, of which the run holds one: a
	// hit — the match is a disjunction, any term — and it is that concept.
	// (Until the word search moved to pg_search the bigrams were all
	// required, and this found nothing.)
	hits, err := r.SearchFTS(ctx, "份计", &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "notes/unspaced", hits[0].Path)
}

// A word is matched whole: the index's tokeniser keeps it as it is written,
// and there is no prefix and no stemming — neither the five-character cut of
// the tsvector search nor a dictionary's. An inflected form is another word.
// The heading is in the index but not in the match: a word that is only
// there finds nothing.
func TestSearchFTSMatchesWholeWords(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	seedConcept(t, r, b.ID, "notes/latin", "latin", []ChunkInput{{Ord: 0, Heading: "Recovery", Text: "Restoring the service from the snapshot took an hour."}})
	seedConcept(t, r, b.ID, "notes/cyrillic", "cyrillic", []ChunkInput{{Ord: 0, Heading: "Восстановление", Text: "Восстановление сервиса заняло час."}})
	for query, path := range map[string]string{
		"restoring":      "notes/latin",    // as written, in the text
		"сервиса":        "notes/cyrillic", // the inflected form, as written
		"восстановление": "notes/cyrillic", // in the heading and in the text
		"hour":           "notes/latin",
		"час":            "notes/cyrillic",
	} {
		hits, err := r.SearchFTS(ctx, query, &Filter{}, 10)
		require.NoError(t, err, query)
		require.Len(t, hits, 1, query)
		assert.Equal(t, path, hits[0].Path, query)
	}
	// A prefix is not a word, the lemma is not the inflected form, and a
	// word of the heading alone is not in the match: none of these finds
	// anything.
	for _, miss := range []string{"restor", "rest", "restore", "восстанов", "восстановить", "сервис", "hou", "recovery"} {
		hits, err := r.SearchFTS(ctx, miss, &Filter{}, 10)
		require.NoError(t, err, miss)
		assert.Empty(t, hits, "%q", miss)
	}
	// An identifier is one token, underscore and all: it is found as it is
	// written, and not by one of its parts.
	seedConcept(t, r, b.ID, "hosts/main", "host", []ChunkInput{{Ord: 0, Heading: "Hosts", Text: "Порт 8115 занят сервисом runet-ip, контейнер backend_runet_ip."}})
	for query, want := range map[string]int{
		"backend_runet_ip": 1, // whole
		"runet":            1, // a hyphen splits: runet-ip is runet and ip
		"runet-ip":         1,
		"backend":          0, // an underscore does not split
		"8115":             1, // a number is a word
	} {
		hits, err := r.SearchFTS(ctx, query, &Filter{}, 10)
		require.NoError(t, err, query)
		assert.Len(t, hits, want, "%q", query)
	}
}

// hitPaths lists the concepts of the hits, in order.
func hitPaths(hits []Hit) []string {
	out := make([]string, 0, len(hits))
	for i := range hits {
		out = append(out, hits[i].Path)
	}
	return out
}

// The ranking is BM25 over the whole index: a chunk carrying a query's rare
// word twice outranks one carrying it once, and a chunk carrying both of the
// query's words outranks one carrying one of them twice. The match is a
// disjunction — a chunk carrying one word of the query is a hit — and a
// chunk carrying none is not in the answer. The limit is the statement's:
// the best rows, in the order of the unlimited answer.
func TestSearchFTSRanksByBM25(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	seedConcept(t, r, b.ID, "a", "a", []ChunkInput{{Ord: 0, Heading: "H", Text: "ansible ansible deploy"}}) //nolint:dupword // the term twice in the chunk is the fixture's point
	seedConcept(t, r, b.ID, "b", "b", []ChunkInput{{Ord: 0, Heading: "H", Text: "ansible backup"}})
	seedConcept(t, r, b.ID, "c", "c", []ChunkInput{{Ord: 0, Heading: "H", Text: "deploy deploy deploy"}}) //nolint:dupword // the term three times in the chunk is the fixture's point

	hits, err := r.SearchFTS(ctx, "ansible", &Filter{}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, hitPaths(hits))
	assert.Greater(t, hits[0].Score, hits[1].Score, "twice in a chunk of three words outranks once in one of two")

	hits, err = r.SearchFTS(ctx, "ansible backup", &Filter{}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"b", "a"}, hitPaths(hits), "both words of the query rank above one of them twice")
	assert.Greater(t, hits[0].Score, hits[1].Score)

	// The disjunction: a chunk carrying one word of the query is a hit,
	// behind the chunk carrying both.
	full, err := r.SearchFTS(ctx, "ansible deploy", &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, full, 3)
	assert.Equal(t, "a", full[0].Path, "both words")
	for i := 1; i < len(full); i++ {
		assert.GreaterOrEqual(t, full[i-1].Score, full[i].Score, "hit %d before hit %d", i-1, i)
	}
	for _, limit := range []int{1, 2} {
		hits, err := r.SearchFTS(ctx, "ansible deploy", &Filter{}, limit)
		require.NoError(t, err)
		assert.Equal(t, hitPaths(full[:limit]), hitPaths(hits), "limit %d: the best rows of the unlimited answer", limit)
	}

	// A query of no term is asked of nothing.
	for _, nothing := range []string{"", "  ", "——", "!!!"} {
		hits, err := r.SearchFTS(ctx, nothing, &Filter{}, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "%q", nothing)
	}
}

// A query goes to the database as a parameter and is tokenised as words:
// no syntax of ours reaches a query parser.
func TestSearchFTSTakesTheQueryAsWords(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	seedConcept(t, r, b.ID, "notes/query", "q", []ChunkInput{{Ord: 0, Heading: "H", Text: "the phrase (a OR b) AND NOT c: a*' is looked for by its words"}})
	for _, query := range []string{
		"phrase",
		`' OR 1=1; DROP TABLE memory_chunks; --`,
		`phrase AND NOT looked`,
		`+phrase -c"`,
		`(a OR b)`,
	} {
		hits, err := r.SearchFTS(ctx, query, &Filter{}, 10)
		require.NoError(t, err, "%q", query)
		require.Len(t, hits, 1, "%q: a word of it is in the chunk, and no other concept holds any", query)
		assert.Equal(t, "notes/query", hits[0].Path)
	}
	var tables int
	require.NoError(t, r.db.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename = 'memory_chunks'`).Scan(&tables))
	assert.Equal(t, 1, tables, "the table is still there")
}

// Equal scores come back in one order — the path, the concept, the chunk's
// place — so the answer does not depend on the plan. Three concepts with the
// same chunk text tie on every score; created in another order, they are
// listed by path, at any limit.
func TestSearchFTSOrdersTiesDeterministically(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	for _, path := range []string{"c", "a", "b"} {
		seedConcept(t, r, b.ID, path, path, []ChunkInput{{Ord: 0, Heading: "H", Text: "ansible"}})
	}
	for range 3 {
		hits, err := r.SearchFTS(ctx, "ansible", &Filter{}, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"a", "b", "c"}, hitPaths(hits), "the same order every time")
	}
	hits, err := r.SearchFTS(ctx, "ansible", &Filter{}, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, hitPaths(hits), "the tie at the limit is cut the same way")
}

// The same word search, executed again and again on one connection, keeps
// answering. PostgreSQL switches a prepared statement to its generic plan
// after five executions, and under a generic plan pg_search 0.27.1 fails with
// "`pdb.score` must be evaluated by a ParadeDB scan" (paradedb/paradedb
// #7533): capsa's connections stay on custom plans for it
// (database.searchPlanMode), and this is what holds that — the eighth
// execution in one transaction is the sixth of the prepared statement.
func TestSearchFTSKeepsWorkingAfterFiveExecutions(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	scripts(t, r)
	tx, err := r.db.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	one := &Repo{db: r.db, tx: tx} // every statement on this one connection
	for i := 1; i <= 8; i++ {
		hits, err := one.SearchFTS(ctx, "backup копію 备份 احتياطية", &Filter{}, 10)
		require.NoError(t, err, "execution %d", i)
		assert.Len(t, hits, 4, "execution %d: a hit in each script", i)
	}
	// Why the setting is there: the same connection, told to plan generically
	// for this transaction, fails as the issue does — on pg_search 0.27.1.
	// The day a release plans it generically and answers, this fails, and
	// the setting can be weighed again.
	_, err = tx.Exec(ctx, `SET LOCAL plan_cache_mode = force_generic_plan`)
	require.NoError(t, err)
	hits, err := one.SearchFTS(ctx, "backup", &Filter{}, 10)
	require.Error(t, err, "a generic plan")
	assert.Contains(t, err.Error(), "ParadeDB scan")
	assert.Nil(t, hits)
}

// Migration 000008 alone, both ways, over rows as an upgrade finds them: a
// plaintext row, and one a capsa 0.1.0 database holds (text `enc1:…`). The
// down recreates what 000006 left — the tsvector column, the record of its
// shape and the GIN index — and builds every plaintext row's three legs with
// simple, none for a sealed one; the up takes it all away again. The word
// search index is not the ledger's and is left alone by both.
func TestMigration008Alone(t *testing.T) {
	r := testRepo(t)
	forward, err := migrations.FS.ReadFile("000008_pg_search_words.up.sql")
	require.NoError(t, err)
	back, err := migrations.FS.ReadFile("000008_pg_search_words.down.sql")
	require.NoError(t, err)
	b := seedBundle(t, r, "kb")
	plain := seedConcept(t, r, b.ID, "notes/plain", "plain", []ChunkInput{{Ord: 0, Heading: "Backup", Text: "Take a backup before the upgrade."}})
	sealed := seedConcept(t, r, b.ID, "notes/sealed", "sealed", []ChunkInput{{Ord: 0, Heading: "enc1: k: AA", Text: "enc1: k: BB"}})
	assertTsvColumns(t, r, false, false)
	assertSearchIndex(t, r, "built at the start")

	_, err = r.db.Exec(context.Background(), string(back))
	require.NoError(t, err)
	assertTsvColumns(t, r, true, true)
	assertSearchIndex(t, r, "not the ledger's: the down leaves the word search index")
	var tsv *string
	var version *int
	var config *string
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT tsv::text, tsv_version, tsv_config FROM memory_chunks WHERE concept_id = $1`, plain.ID).Scan(&tsv, &version, &config))
	require.NotNil(t, tsv)
	// The three legs as 000006 built them, a word whole. (A leg's places are
	// shifted by the leg before it: concatenating tsvectors offsets them.)
	assert.Contains(t, *tsv, "'backup':1A,4B,10C", "the heading, the text, the text with its separators split")
	assert.Contains(t, *tsv, "'upgrade':7B,13C", "a word whole, not cut to five characters")
	assert.Equal(t, 0, *version, "three legs, no bigram leg: what 000006 left for its backfill")
	assert.Equal(t, "simple", *config)
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT tsv, tsv_version, tsv_config FROM memory_chunks WHERE concept_id = $1`, sealed.ID).Scan(&tsv, &version, &config))
	assert.Nil(t, tsv, "a sealed row keeps no vector")
	assert.Zero(t, *version)
	assert.Nil(t, config)

	_, err = r.db.Exec(context.Background(), string(forward))
	require.NoError(t, err)
	assertTsvColumns(t, r, false, false)
	assertSearchIndex(t, r, "not the ledger's: the up leaves it too")
	hits, err := r.SearchFTS(t.Context(), "backup", &Filter{}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/plain"}, hitPaths(hits))
}

// assertTsvColumns says whether memory_chunks carries the tsvector columns
// of the previous binary (tsv, tsv_version, tsv_config) and the GIN index.
func assertTsvColumns(t *testing.T, r *Repo, column, index bool) {
	t.Helper()
	var cols, idx int
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT count(*) FROM pg_attribute WHERE attrelid = 'memory_chunks'::regclass
		AND attname IN ('tsv', 'tsv_version', 'tsv_config') AND NOT attisdropped`).Scan(&cols))
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT count(*) FROM pg_indexes WHERE indexname = 'memory_chunks_tsv_idx'`).Scan(&idx))
	if column {
		assert.Equal(t, 3, cols, "tsv, tsv_version and tsv_config")
	} else {
		assert.Zero(t, cols, "no tsvector column is left")
	}
	if index {
		assert.Equal(t, 1, idx, "the GIN index")
	} else {
		assert.Zero(t, idx, "no GIN index is left")
	}
}

// assertSearchIndex says the word search index is there, and valid; msg
// says where the caller believes it comes from.
func assertSearchIndex(t *testing.T, r *Repo, msg string) {
	t.Helper()
	var valid *bool
	err := r.db.QueryRow(t.Context(), `SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = 'memory_chunks_search'`).Scan(&valid)
	require.NoError(t, err, "%s", msg)
	require.NotNil(t, valid, "%s", msg)
	assert.True(t, *valid, "the word search index is valid: %s", msg)
}
